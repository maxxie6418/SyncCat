package webadmin

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"synccat/agent/internal/observe"
	"synccat/agent/internal/syncthing"

	_ "modernc.org/sqlite"
)

const activityDays = 30
const activityRows = 25000

type Activity struct {
	db        *sql.DB
	retention observe.RetentionLimit
	desktop   bool
	recent    atomic.Pointer[recentResult]
	grouped   atomic.Pointer[groupResult]
}

type activityEntry struct {
	ID         int64  `json:"id"`
	At         int64  `json:"at"`
	Space      string `json:"space"`
	Path       string `json:"path"`
	Action     string `json:"action"`
	Device     string `json:"device,omitempty"`
	BatchTotal int    `json:"batchTotal,omitempty"`
}

// The Web service always uses OpenActivity. Only the local desktop agent
// may store dot paths for diagnostics, without making them browsable.
func OpenDesktopActivity(state string) (*Activity, error) {
	a, err := OpenActivity(state)
	if err == nil {
		a.desktop = true
	}
	return a, err
}

func OpenActivity(state string) (*Activity, error) {
	path := filepath.Join(state, "web-activity.db")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA auto_vacuum = INCREMENTAL;
PRAGMA max_page_count = 12000;
CREATE TABLE IF NOT EXISTS activity (
  id INTEGER PRIMARY KEY, engine INTEGER, event INTEGER, at INTEGER NOT NULL,
  space TEXT NOT NULL, path TEXT NOT NULL, action TEXT NOT NULL, device TEXT NOT NULL DEFAULT '',
  UNIQUE(engine,event)
);
CREATE INDEX IF NOT EXISTS activity_by_time ON activity(at DESC);
CREATE INDEX IF NOT EXISTS activity_path ON activity(space,path,id DESC);
CREATE TABLE IF NOT EXISTS sync_batches (
 id INTEGER PRIMARY KEY, space TEXT NOT NULL, device TEXT NOT NULL,
 started INTEGER NOT NULL, at INTEGER NOT NULL, state TEXT NOT NULL,
 initial INTEGER NOT NULL, bytes INTEGER, remaining INTEGER NOT NULL, deletes INTEGER NOT NULL,
 base_seq INTEGER, gap INTEGER NOT NULL DEFAULT 0, checked INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS open_batch ON sync_batches(space,device) WHERE state <> 'complete';
CREATE INDEX IF NOT EXISTS batch_peer ON sync_batches(space,device,at DESC);
CREATE INDEX IF NOT EXISTS batch_time ON sync_batches(at DESC);
CREATE TABLE IF NOT EXISTS space_access (space TEXT PRIMARY KEY, mode TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS device_details (
  device TEXT PRIMARY KEY, connected_at INTEGER NOT NULL,
  engine_version TEXT NOT NULL, version_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS signin_history (
  id INTEGER PRIMARY KEY, at INTEGER NOT NULL, method TEXT NOT NULL, entry TEXT NOT NULL, result TEXT NOT NULL,
  locked_until INTEGER, UNIQUE(method,locked_until)
);
CREATE INDEX IF NOT EXISTS signin_by_time ON signin_history(at DESC);
CREATE TEMP VIEW activity_revision AS SELECT total_changes() AS writes, data_version FROM pragma_data_version;`)
	if err == nil {
		var hasDevice bool
		err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('activity') WHERE name = 'device')`).Scan(&hasDevice)
		if err == nil && !hasDevice {
			_, err = db.Exec(`ALTER TABLE activity ADD COLUMN device TEXT NOT NULL DEFAULT ''`)
		}
	}
	// Keep raw engine observations intact, including pre-upgrade history.
	// Resolve the preceding event before applying search, date or action filters.
	if err == nil {
		_, err = db.Exec(`CREATE TEMP VIEW file_events AS
 SELECT id,at,space,path,device,action AS raw_action,
 CASE WHEN action IN ('modified','recent-create') THEN
   COALESCE((SELECT CASE WHEN p.action='deleted' OR (p.action='upload' AND a.at-p.at<=60000)
                         THEN 'added' ELSE 'modified' END FROM activity p WHERE p.space=a.space AND p.path=a.path AND p.id<a.id
         AND p.at<=a.at AND p.action IN ('added','modified','recent-create','change','deleted','edit','upload','restore')
         ORDER BY p.id DESC LIMIT 1)
     ,CASE WHEN action='recent-create' THEN 'added' ELSE 'change' END)
 ELSE action END AS action
 FROM activity a`)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	var pageSize, maxPages int64
	_ = db.QueryRow(`PRAGMA page_size`).Scan(&pageSize)
	_ = db.QueryRow(`PRAGMA max_page_count`).Scan(&maxPages)
	return &Activity{db: db, retention: observe.RetentionLimit{Days: activityDays, Bytes: pageSize * maxPages}}, nil
}

func (a *Activity) Close() error { return a.db.Close() }

func (a *Activity) Retention() *observe.RetentionLimit {
	if a == nil {
		return nil
	}
	result := a.retention
	return &result
}

const recentWindowMillis = 7 * 24 * 60 * 60 * 1000

// One immutable snapshot per view. On our single SQLite connection,
// total_changes covers local writes (including permissions), data_version
// covers other writers. If the connection is replaced the temporary view
// disappears, so snapshots cannot match a reset counter. Future events also
// invalidate on entering the window.
type activityStamp struct {
	changes, version, future, oldest int64
	desktop                          bool
}

type recentResult struct {
	stamp         activityStamp
	ids           []string
	from, through int64
	items         []syncthing.TrayTransfer
}

type groupResult struct {
	stamp activityStamp
	query ActivityQuery
	at    int64
	page  ActivityPage
}

func (a *Activity) stamp(ctx context.Context, now int64) (activityStamp, bool) {
	s := activityStamp{desktop: a.desktop}
	err := a.db.QueryRowContext(ctx, `SELECT writes,data_version,
 COALESCE((SELECT MIN(at) FROM activity WHERE at>?),0),
 COALESCE((SELECT MIN(at) FROM activity WHERE at>=?),0)
 FROM temp.activity_revision`, now, now-recentWindowMillis).Scan(&s.changes, &s.version, &s.future, &s.oldest)
	return s, err == nil
}

func (a *Activity) RecentTransfers(ctx context.Context, spaces []syncthing.Space) []syncthing.TrayTransfer {
	recent := []syncthing.TrayTransfer{}
	if len(spaces) == 0 {
		return recent
	}
	if a == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	end := time.Now().UnixMilli()
	start := end - recentWindowMillis
	ids := make([]string, len(spaces))
	for i := range spaces {
		ids[i] = spaces[i].ID
	}
	stamp, ok := a.stamp(ctx, end)
	if hit := a.recent.Load(); ok && hit != nil && hit.stamp == stamp && end >= hit.from && end <= hit.through && slices.Equal(ids, hit.ids) {
		return slices.Clone(hit.items)
	}
	args := []any{start, end, a.desktop}
	for _, space := range spaces {
		args = append(args, space.ID)
	}
	placeholders := strings.Repeat("?,", len(spaces)-1) + "?"
	rows, err := a.db.QueryContext(ctx, `SELECT space, path, MAX(at) FROM activity
 WHERE action = 'applied' AND at BETWEEN ? AND ? AND (? OR instr('/' || path, '/.') = 0)
 AND NOT EXISTS (SELECT 1 FROM space_access WHERE space_access.space = activity.space AND mode = 'hidden')
 AND space IN (`+placeholders+`)
 GROUP BY space, path ORDER BY MAX(at) DESC, MAX(id) DESC LIMIT 12`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	through := end + 30000
	for rows.Next() {
		var item syncthing.TrayTransfer
		var at int64
		if err := rows.Scan(&item.Space, &item.Path, &at); err != nil {
			return nil
		}
		item.At = time.UnixMilli(at)
		recent = append(recent, item)
	}
	if rows.Err() != nil {
		return nil
	}
	if ok {
		a.recent.Store(&recentResult{stamp, ids, end, through, slices.Clone(recent)})
	}
	return recent
}

func (c *Console) RecordActivity(ctx context.Context) {
	if c.Activity == nil {
		return
	}
	c.Activity.Record(ctx, func(poll context.Context, engine int64, cursor int) (int64, int, syncthing.ActivityBatch, error) {
		select {
		case c.Gate <- struct{}{}:
			read := c.Manager.CaptureActivity()
			<-c.Gate
			generation, next, batch, err := read(poll, engine, cursor)
			if err == nil {
				c.markRecentCreates(poll, batch.Files)
			}
			return generation, next, batch, err
		case <-poll.Done():
			return engine, cursor, syncthing.ActivityBatch{}, poll.Err()
		}
	})
}

func (a *Activity) Record(ctx context.Context, read syncthing.ActivityReader) {
	// Subscribe as soon as the engine is ready to catch short reconnects.
	timer := time.NewTimer(0)
	defer timer.Stop()
	var engine int64
	var cursor int
	var gap bool
	for {
		select {
		case now := <-timer.C:
			timer.Reset(3 * time.Second)
			_, _ = a.db.ExecContext(ctx, `DELETE FROM signin_history WHERE at < ?`, now.Add(-activityDays*24*time.Hour).UnixMilli())
			func() {
				poll, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				generation, next, batch, err := read(poll, engine, cursor)
				if err != nil {
					gap = true
					return
				}
				batch.Gap = batch.Gap || gap
				tx, err := a.db.BeginTx(ctx, nil)
				if err != nil {
					return
				}
				defer tx.Rollback()
				if err := a.insertFiles(ctx, tx, generation, batch.Files); err != nil {
					return
				}
				for _, connection := range batch.Connections {
					if saveDeviceConnection(ctx, tx, connection) != nil {
						return
					}
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM activity WHERE at < ? OR id <= COALESCE((SELECT id FROM activity ORDER BY id DESC LIMIT 1 OFFSET ?),0)`,
					now.Add(-activityDays*24*time.Hour).UnixMilli(), activityRows); err != nil {
					return
				}
				if err := saveProgress(ctx, tx, batch, now); err != nil {
					return
				}
				if tx.Commit() == nil {
					a.checkBatches(ctx, batch)
					engine, cursor, gap = generation, next, false
				}
			}()
		case <-ctx.Done():
			return
		}
	}
}

// Bound each statement independently of burst size. All chunks still share
// the transaction with peer progress and the event cursor advances on commit.
func (a *Activity) insertFiles(ctx context.Context, tx *sql.Tx, generation int64, files []syncthing.FileEvent) error {
	const chunk = 64
	const values = "(?,?,?,?,?,?,?),"
	const insert = "INSERT OR IGNORE INTO activity(engine,event,at,space,path,action,device) VALUES "
	for len(files) > 0 {
		n := min(len(files), chunk)
		args := make([]any, 0, n*7)
		for _, row := range files[:n] {
			if _, err := validatePath(row.Path, a.desktop); err != nil {
				continue
			}
			action := row.Action
			if (action == "added" || action == "modified" || action == "recent-create") && conflictPattern.MatchString(path.Base(row.Path)) {
				action = "conflict-detected"
			}
			args = append(args, generation, row.ID, row.At.UnixMilli(), row.Space, row.Path, action, row.Device)
		}
		files = files[n:]
		if len(args) == 0 {
			continue
		}
		statement := insert + strings.TrimSuffix(strings.Repeat(values, len(args)/7), ",")
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			return err
		}
	}
	return nil
}

func (c *Console) logFileAction(ctx context.Context, space, path, action string) {
	if c.Activity == nil {
		return
	}
	if _, err := validatePath(path, c.Activity.desktop); err == nil {
		_, _ = c.Activity.db.ExecContext(ctx, `INSERT INTO activity(at,space,path,action) VALUES(?,?,?,?)`, time.Now().UnixMilli(), space, path, action)
	}
}

type ActivityQuery struct {
	Batches string `json:"batches"`
	Term    string `json:"q"`
	Space   string `json:"space"`
	Action  string `json:"action"`
	Device  string `json:"device"`
	From    int64  `json:"from"`
	To      int64  `json:"to"`
	Offset  int    `json:"offset"`
	Group   bool   `json:"group"`
}

type ActivityPage struct {
	Batches []SyncBatch     `json:"batches,omitempty"`
	Items   []activityEntry `json:"items"`
	Next    int             `json:"next,omitempty"`
}

func (a *Activity) Query(ctx context.Context, query ActivityQuery, export bool) (ActivityPage, error) {
	if a == nil {
		return ActivityPage{}, errors.New("文件活动数据库不可用。")
	}
	query.Term = strings.TrimSpace(query.Term)
	query.Offset = min(max(0, query.Offset), activityRows)
	key := query
	if query.To <= 0 {
		query.To = time.Now().UnixMilli()
	}
	if query.Batches != "" && !export {
		return a.batches(ctx, query)
	}
	var stamp activityStamp
	var cacheable bool
	if query.Group && !export && key.To <= 0 && len(key.Term)+len(key.Action)+len(key.Space)+len(key.Device) <= 4096 {
		stamp, cacheable = a.stamp(ctx, query.To)
		if hit := a.grouped.Load(); cacheable && hit != nil && hit.stamp == stamp && hit.query == key && query.To >= hit.at && query.To-hit.at < 30000 {
			page := hit.page
			page.Items = slices.Clone(page.Items)
			return page, nil
		}
	}
	limit, offset := 201, query.Offset
	if export || query.Group {
		limit, offset = activityRows, 0
	}
	// Background queries for conflicts and transfers need no classification.
	source := "activity"
	switch query.Action {
	case "", "added", "modified", "change":
		source = "file_events"
	case "recent-create":
		return ActivityPage{Items: []activityEntry{}}, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id,at,space,path,action,device FROM `+source+` AS activity
 WHERE at >= ? AND at <= ? AND (? = '' OR space = ?) AND (? = '' OR action = ?) AND (? = '' OR instr(lower(path), lower(?)) > 0)
 AND (? = '' OR device = ? OR (? = 'unknown' AND device = ''))
 AND (? OR instr('/' || path, '/.') = 0)
 AND NOT EXISTS (SELECT 1 FROM space_access WHERE space_access.space = activity.space AND mode = 'hidden')
ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, query.From, query.To, query.Space, query.Space, query.Action, query.Action, query.Term, query.Term,
		query.Device, query.Device, query.Device, a.desktop, limit, offset)
	if err != nil {
		return ActivityPage{}, errors.New("无法读取文件活动。")
	}
	defer rows.Close()
	if query.Group && !export {
		page, err := groupedActivity(rows, query.Offset)
		if err != nil {
			return ActivityPage{}, errors.New("无法读取文件活动。")
		}
		if cacheable && len(page.Items) <= 512 {
			snapshot := page
			snapshot.Items = slices.Clone(page.Items)
			a.grouped.Store(&groupResult{stamp, key, query.To, snapshot})
		}
		return page, nil
	}
	page := ActivityPage{Items: []activityEntry{}}
	for rows.Next() {
		var item activityEntry
		if err := rows.Scan(&item.ID, &item.At, &item.Space, &item.Path, &item.Action, &item.Device); err != nil {
			return ActivityPage{}, errors.New("无法读取文件活动。")
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return ActivityPage{}, errors.New("无法读取文件活动。")
	}
	if !export && len(page.Items) == limit {
		page.Items = page.Items[:limit-1]
		page.Next = query.Offset + len(page.Items)
	}
	return page, nil
}

// Page by groups so a short burst is never split by the raw event limit.
// Keep the visible sample bounded. Export still contains every matching event.
func groupedActivity(rows *sql.Rows, offset int) (ActivityPage, error) {
	const pageSize, detailLimit, batchWindow = 200, 24, 10000
	type groupKey struct{ space, directory, action, device string }
	type group struct {
		at    int64
		count int
		rows  []activityEntry
		keep  bool
	}
	active := make(map[groupKey]*group)
	selected := make([]*group, 0, pageSize)
	result := ActivityPage{Items: []activityEntry{}}
	index := 0
	var lastIncluded int64
	var item activityEntry
	for rows.Next() {
		if err := rows.Scan(&item.ID, &item.At, &item.Space, &item.Path, &item.Action, &item.Device); err != nil {
			return ActivityPage{}, err
		}
		if result.Next != 0 && item.At < lastIncluded-batchWindow {
			break
		}
		key := groupKey{item.Space, path.Dir(item.Path), item.Action, item.Device}
		current := active[key]
		// Once the next page exists, only rows extending a selected group matter.
		if result.Next != 0 && (current == nil || !current.keep || current.at-item.At > batchWindow) {
			continue
		}
		if current == nil || current.at-item.At > batchWindow {
			current = &group{at: item.At, keep: index >= offset && index < offset+pageSize}
			active[key] = current
			if current.keep {
				selected = append(selected, current)
				lastIncluded = item.At
			} else if index == offset+pageSize {
				result.Next = index
			}
			index++
		}
		if current.keep {
			current.count++
			if len(current.rows) < detailLimit {
				current.rows = append(current.rows, item)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return ActivityPage{}, err
	}
	for _, group := range selected {
		if group.count > 20 {
			group.rows[0].BatchTotal = group.count
		}
		result.Items = append(result.Items, group.rows...)
	}
	return result, nil
}

func (p ActivityPage) WriteCSV(ctx context.Context, destination io.Writer) error {
	writer := csv.NewWriter(destination)
	_ = writer.Write([]string{"时间", "空间", "路径", "操作", "关联设备"})
	for _, row := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		_ = writer.Write([]string{time.UnixMilli(row.At).Format(time.RFC3339), csvCell(row.Space), csvCell(row.Path), row.Action, csvCell(row.Device)})
	}
	writer.Flush()
	return writer.Error()
}

func (c *Console) ExportActivity(ctx context.Context, query ActivityQuery, target, tag string) (int, error) {
	page, err := c.Activity.Query(ctx, query, true)
	if err != nil {
		return 0, err
	}
	err = c.startExportJob(ctx, target, tag, func(worker context.Context) error {
		return exportToPath(worker, target, func(out io.Writer) error {
			if err := page.WriteCSV(worker, out); err != nil {
				if worker.Err() != nil {
					return worker.Err()
				}
				return errExportWrite
			}
			return nil
		}, nil)
	})
	if err != nil {
		return 0, err
	}
	return len(page.Items), nil
}

func (c *Console) activityList(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	from, _ := strconv.ParseInt(params.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(params.Get("to"), 10, 64)
	offset, _ := strconv.Atoi(params.Get("offset"))
	export := params.Get("export") == "csv"
	page, err := c.Activity.Query(r.Context(), ActivityQuery{
		Batches: params.Get("batches"), Term: params.Get("q"), Space: params.Get("space"), Action: params.Get("action"), Device: params.Get("device"),
		From: from, To: to, Offset: offset, Group: params.Get("group") == "1",
	}, export)
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, err)
		return
	}
	if export {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=synccat-activity.csv")
		_ = page.WriteCSV(r.Context(), w)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (c *Console) activityQueue(w http.ResponseWriter, r *http.Request) {
	c.withManager(w, r, func(ctx context.Context) {
		queue, err := c.Manager.QueueWithProgress(ctx, func(ctx context.Context, space syncthing.Space) (bool, error) {
			if c.Manager.ServiceStorageRoot(space.Path) == "" {
				return false, nil
			}
			mode, err := c.accessMode(ctx, space.ID)
			return mode == "read" || mode == "write", err
		}, r.URL.Query().Get("remote") == "1")
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, err)
			return
		}
		queue.Items = slices.DeleteFunc(queue.Items, func(file syncthing.QueueFile) bool {
			_, err := relativePath(file.Path, false)
			return err != nil
		})
		queue.Recent = c.Activity.RecentTransfers(ctx, queue.Spaces)
		writeJSON(w, http.StatusOK, queue)
	})
}

func csvCell(value string) string {
	if trimmed := strings.TrimLeft(value, " \t\r\n"); trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
