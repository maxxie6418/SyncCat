package webadmin

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"synccat/agent/internal/syncthing"

	_ "modernc.org/sqlite"
)

const activityDays = 30
const activityRows = 25000

type Activity struct{ db *sql.DB }

type activityEntry struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Space  string `json:"space"`
	Path   string `json:"path"`
	Action string `json:"action"`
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
  space TEXT NOT NULL, path TEXT NOT NULL, action TEXT NOT NULL,
  UNIQUE(engine,event)
);
CREATE INDEX IF NOT EXISTS activity_by_time ON activity(at DESC);
CREATE TABLE IF NOT EXISTS space_access (space TEXT PRIMARY KEY, mode TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS device_details (
  device TEXT PRIMARY KEY, connected_at INTEGER NOT NULL,
  engine_version TEXT NOT NULL, version_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS signin_history (
  id INTEGER PRIMARY KEY, at INTEGER NOT NULL, method TEXT NOT NULL, entry TEXT NOT NULL, result TEXT NOT NULL,
  locked_until INTEGER, UNIQUE(method,locked_until)
);
CREATE INDEX IF NOT EXISTS signin_by_time ON signin_history(at DESC);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Activity{db}, nil
}

func (a *Activity) Close() error { return a.db.Close() }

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
	now := time.Now()
	args := []any{now.Add(-7 * 24 * time.Hour).UnixMilli(), now.UnixMilli()}
	for _, space := range spaces {
		args = append(args, space.ID)
	}
	placeholders := strings.Repeat("?,", len(spaces)-1) + "?"
	rows, err := a.db.QueryContext(ctx, `SELECT space, path, MAX(at) FROM activity
 WHERE action = 'applied' AND at BETWEEN ? AND ? AND space IN (`+placeholders+`)
 GROUP BY space, path ORDER BY MAX(at) DESC, MAX(id) DESC LIMIT 12`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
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
			return read(poll, engine, cursor)
		case <-poll.Done():
			return engine, cursor, syncthing.ActivityBatch{}, poll.Err()
		}
	})
}

func (a *Activity) Record(ctx context.Context, read syncthing.ActivityReader) {
	timer := time.NewTicker(3 * time.Second)
	defer timer.Stop()
	var engine int64
	var cursor int
	for {
		select {
		case now := <-timer.C:
			_, _ = a.db.ExecContext(ctx, `DELETE FROM signin_history WHERE at < ?`, now.Add(-activityDays*24*time.Hour).UnixMilli())
			func() {
				poll, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				generation, next, batch, err := read(poll, engine, cursor)
				if err != nil {
					return
				}
				tx, err := a.db.BeginTx(ctx, nil)
				if err != nil {
					return
				}
				defer tx.Rollback()
				for _, row := range batch.Files {
					if _, err := relativePath(row.Path, false); err != nil || len(row.Path) > 1024 {
						continue
					}
					if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO activity(engine,event,at,space,path,action) VALUES(?,?,?,?,?,?)`,
						generation, row.ID, row.At.UnixMilli(), row.Space, row.Path, row.Action); err != nil {
						return
					}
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
				if tx.Commit() == nil {
					engine, cursor = generation, next
				}
			}()
		case <-ctx.Done():
			return
		}
	}
}

func (c *Console) logFileAction(ctx context.Context, space, path, action string) {
	if c.Activity != nil && len(path) <= 1024 {
		_, _ = c.Activity.db.ExecContext(ctx, `INSERT INTO activity(at,space,path,action) VALUES(?,?,?,?)`, time.Now().UnixMilli(), space, path, action)
	}
}

type ActivityQuery struct {
	Term   string `json:"q"`
	Space  string `json:"space"`
	Action string `json:"action"`
	From   int64  `json:"from"`
	To     int64  `json:"to"`
	Offset int    `json:"offset"`
}

type ActivityPage struct {
	Items []activityEntry `json:"items"`
	Next  int             `json:"next,omitempty"`
}

func (a *Activity) Query(ctx context.Context, query ActivityQuery, export bool) (ActivityPage, error) {
	if a == nil {
		return ActivityPage{}, errors.New("文件活动数据库不可用。")
	}
	query.Term = strings.TrimSpace(query.Term)
	query.Offset = min(max(0, query.Offset), activityRows)
	if query.To <= 0 {
		query.To = time.Now().UnixMilli()
	}
	limit := 201
	if export {
		limit, query.Offset = activityRows, 0
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id,at,space,path,action FROM activity
 WHERE at >= ? AND at <= ? AND (? = '' OR space = ?) AND (? = '' OR action = ?) AND instr(lower(path), lower(?)) > 0
 AND NOT EXISTS (SELECT 1 FROM space_access WHERE space_access.space = activity.space AND mode = 'hidden')
ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, query.From, query.To, query.Space, query.Space, query.Action, query.Action, query.Term, limit, query.Offset)
	if err != nil {
		return ActivityPage{}, errors.New("无法读取文件活动。")
	}
	defer rows.Close()
	page := ActivityPage{Items: []activityEntry{}}
	for rows.Next() {
		var item activityEntry
		if err := rows.Scan(&item.ID, &item.At, &item.Space, &item.Path, &item.Action); err != nil {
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

func (p ActivityPage) WriteCSV(destination io.Writer) error {
	writer := csv.NewWriter(destination)
	_ = writer.Write([]string{"时间", "空间", "路径", "操作"})
	for _, row := range p.Items {
		_ = writer.Write([]string{time.UnixMilli(row.At).Format(time.RFC3339), csvCell(row.Space), csvCell(row.Path), row.Action})
	}
	writer.Flush()
	return writer.Error()
}

func (a *Activity) Export(ctx context.Context, query ActivityQuery, target string) (int, error) {
	if !filepath.IsAbs(target) {
		return 0, errors.New("导出路径无效。")
	}
	page, err := a.Query(ctx, query, true)
	if err != nil {
		return 0, err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".synccat-activity-*.csv")
	if err != nil {
		return 0, errors.New("无法创建导出文件。")
	}
	defer os.Remove(file.Name())
	writeErr := page.WriteCSV(file)
	if errors.Join(writeErr, file.Sync(), file.Close()) != nil || os.Rename(file.Name(), target) != nil {
		return 0, errors.New("无法保存导出文件。")
	}
	return len(page.Items), nil
}

func (c *Console) activityList(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	from, _ := strconv.ParseInt(params.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(params.Get("to"), 10, 64)
	offset, _ := strconv.Atoi(params.Get("offset"))
	export := params.Get("export") == "csv"
	page, err := c.Activity.Query(r.Context(), ActivityQuery{Term: params.Get("q"), Space: params.Get("space"), Action: params.Get("action"), From: from, To: to, Offset: offset}, export)
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, err)
		return
	}
	if export {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=synccat-activity.csv")
		_ = page.WriteCSV(w)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func csvCell(value string) string {
	if trimmed := strings.TrimLeft(value, " \t\r\n"); trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
