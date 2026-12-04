package webadmin

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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

func (c *Console) RecordActivity(ctx context.Context) {
	if c.Activity == nil {
		return
	}
	timer := time.NewTicker(3 * time.Second)
	defer timer.Stop()
	var engine int64
	var cursor int
	for {
		select {
		case now := <-timer.C:
			_, _ = c.Activity.db.ExecContext(ctx, `DELETE FROM signin_history WHERE at < ?`, now.Add(-activityDays*24*time.Hour).UnixMilli())
			func() {
				poll, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				select {
				case c.Gate <- struct{}{}:
				case <-poll.Done():
					return
				}
				generation, next, rows, err := c.Manager.FileEvents(poll, engine, cursor)
				<-c.Gate
				if err != nil {
					return
				}
				tx, err := c.Activity.db.BeginTx(ctx, nil)
				if err != nil {
					return
				}
				defer tx.Rollback()
				for _, row := range rows {
					if _, err := relativePath(row.Path, false); err != nil || len(row.Path) > 1024 {
						continue
					}
					if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO activity(engine,event,at,space,path,action) VALUES(?,?,?,?,?,?)`,
						generation, row.ID, row.At.UnixMilli(), row.Space, row.Path, row.Action); err != nil {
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

func (c *Console) activityList(w http.ResponseWriter, r *http.Request) {
	if c.Activity == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("文件活动数据库不可用。"))
		return
	}
	query := r.URL.Query()
	term := strings.TrimSpace(query.Get("q"))
	space, action := query.Get("space"), query.Get("action")
	from, _ := strconv.ParseInt(query.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(query.Get("to"), 10, 64)
	offset, _ := strconv.Atoi(query.Get("offset"))
	offset = min(max(0, offset), activityRows)
	if to <= 0 {
		to = time.Now().UnixMilli()
	}
	export := query.Get("export") == "csv"
	limit := 201
	if export {
		limit, offset = activityRows, 0
	}
	rows, err := c.Activity.db.QueryContext(r.Context(), `SELECT id,at,space,path,action FROM activity
 WHERE at >= ? AND at <= ? AND (? = '' OR space = ?) AND (? = '' OR action = ?) AND instr(lower(path), lower(?)) > 0
 AND NOT EXISTS (SELECT 1 FROM space_access WHERE space_access.space = activity.space AND mode = 'hidden')
ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, from, to, space, space, action, action, term, limit, offset)
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取文件活动。"))
		return
	}
	defer rows.Close()
	items := []activityEntry{}
	for rows.Next() {
		var item activityEntry
		if err := rows.Scan(&item.ID, &item.At, &item.Space, &item.Path, &item.Action); err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取文件活动。"))
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取文件活动。"))
		return
	}
	if export {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=synccat-activity.csv")
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"时间", "空间", "路径", "操作"})
		for _, row := range items {
			_ = writer.Write([]string{time.UnixMilli(row.At).Format(time.RFC3339), csvCell(row.Space), csvCell(row.Path), row.Action})
		}
		writer.Flush()
		return
	}
	more := 0
	if len(items) == limit {
		items = items[:limit-1]
		more = offset + len(items)
	}
	writeJSON(w, http.StatusOK, struct {
		Items []activityEntry `json:"items"`
		Next  int             `json:"next,omitempty"`
	}{items, more})
}

func csvCell(value string) string {
	if trimmed := strings.TrimLeft(value, " \t\r\n"); trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}
