package webadmin

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path"
	"strconv"
	"time"

	"synccat/agent/internal/syncthing"
)

func (c *Console) getAvailability(w http.ResponseWriter, r *http.Request) {
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		eventID, _ := strconv.ParseInt(r.URL.Query().Get("eventId"), 10, 64)
		result, err := c.fileAvailability(ctx, root, space, r.URL.Query().Get("path"), eventID)
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, result)
	})
}

type syncDetail struct {
	syncthing.FileAvailability
	Size               int64          `json:"size"`
	Basis              string         `json:"basis,omitempty"`
	Event              *activityEntry `json:"event,omitempty"`
	Related            []SyncBatch    `json:"related,omitempty"`
	HistoryUnavailable bool           `json:"historyUnavailable,omitempty"`
}

func (c *Console) fileAvailability(ctx context.Context, root *os.Root, space, relative string, eventID int64) (syncDetail, error) {
	var empty syncDetail
	name, err := relativePath(relative, false)
	if err != nil {
		return empty, errPath
	}
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return empty, errPath
	}
	defer dir.Close()
	file, info, err := openRegular(dir, path.Base(name))
	if err != nil {
		return empty, errPath
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result := c.Manager.FileAvailability(ctx, space, name, info)
	current, err := dir.Lstat(path.Base(name))
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return empty, errPath
	}
	detail := syncDetail{FileAvailability: result, Size: info.Size()}
	if c.Activity == nil || c.Activity.relatedBatches(ctx, space, name, eventID, &detail) != nil {
		detail.HistoryUnavailable = true
		detail.Related = nil
	}
	return detail, nil
}

// Match the exact selected event, or the latest event for a browser lookup.
// Batches are contextual evidence only. Never attribute a receipt to a file.
func (a *Activity) relatedBatches(ctx context.Context, space, name string, eventID int64, detail *syncDetail) error {
	var e activityEntry
	var raw string
	err := a.db.QueryRowContext(ctx, `SELECT id,at,space,path,action,device,raw_action FROM file_events
 WHERE space=? AND path=? AND (?=0 OR id=?) AND action IN ('added','modified','change','applied','upload','edit','restore','deleted')
 ORDER BY id DESC LIMIT 1`, space, name, eventID, eventID).Scan(&e.ID, &e.At, &e.Space, &e.Path, &e.Action, &e.Device, &raw)
	if err == sql.ErrNoRows || (err == nil && e.Action == "deleted") {
		return nil
	}
	if err != nil {
		return err
	}
	detail.Event = &e
	switch {
	case e.Action == "added" && raw == "recent-create":
		detail.Basis = "本机创建时间接近此次活动，推断为新增"
	case e.Action == "added" && raw == "modified":
		detail.Basis = "同一路径已有删除或上传记录"
	case e.Action == "modified":
		detail.Basis = "同一路径已有文件记录"
	case e.Action == "change":
		detail.Basis = "记录不足，无法区分新增和修改"
	}
	// Only compare bytes against the most recent observation. An older
	// version may have a different size even at the same path.
	rows, err := a.db.QueryContext(ctx, `SELECT id,space,device,started,at,state,initial,bytes,remaining,deletes,gap
 FROM sync_batches WHERE space=? AND started BETWEEN ? AND ? AND at>=?
 AND NOT EXISTS (SELECT 1 FROM activity WHERE space=? AND path=? AND id>? AND at<=sync_batches.started
                 AND action IN ('added','modified','recent-create','change','deleted','edit','upload','restore'))
 AND (initial<>1 OR bytes IS NULL OR bytes=? OR EXISTS
 (SELECT 1 FROM activity WHERE space=? AND path=? AND id>?))
 ORDER BY abs(started-?),id DESC LIMIT 12`, space, e.At-5000, e.At+60000, e.At, space, name, e.ID, detail.Size, space, name, e.ID, e.At)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b SyncBatch
		if err := rows.Scan(&b.ID, &b.Space, &b.Device, &b.Started, &b.At, &b.State, &b.Initial, &b.Bytes, &b.Remaining, &b.Deletes, &b.Gap); err != nil {
			return err
		}
		detail.Related = append(detail.Related, b)
	}
	return rows.Err()
}
