package webadmin

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"synccat/agent/internal/syncthing"
)

type SyncBatch struct {
	ID        int64  `json:"id"`
	Space     string `json:"space"`
	Device    string `json:"device"`
	Started   int64  `json:"started"`
	At        int64  `json:"at"`
	State     string `json:"state"`
	Initial   int64  `json:"initial"`
	Bytes     *int64 `json:"bytes"`
	Remaining int64  `json:"remaining"`
	Deletes   int64  `json:"deletes"`
	Gap       bool   `json:"gap"`
}

func saveProgress(ctx context.Context, tx *sql.Tx, b syncthing.ActivityBatch, now time.Time) error {
	if b.Gap {
		if _, err := tx.ExecContext(ctx, `UPDATE sync_batches SET gap=1,state='unknown',checked=0 WHERE state<>'complete'`); err != nil {
			return err
		}
	}
	// Resume interrupted batches only after a connection signal, a fresh
	// event for this folder, or a new engine session. Idle peers need no writes.
	for _, peer := range b.Connections {
		if _, err := tx.ExecContext(ctx, `UPDATE sync_batches SET state='unknown',checked=0 WHERE device=? AND state='interrupted'`, peer.Device); err != nil {
			return err
		}
	}
	for _, e := range b.Progress {
		at := e.At.UnixMilli()
		if e.Device == "" || e.At.IsZero() {
			continue
		}
		var err error
		switch e.State {
		case "interrupted":
			_, err = tx.ExecContext(ctx, `UPDATE sync_batches SET state='interrupted',gap=1,at=? WHERE device=? AND state<>'complete' AND at<=?`, at, e.Device, at)
		case "pending":
			_, err = tx.ExecContext(ctx, `INSERT INTO sync_batches(space,device,started,at,state,initial,bytes,remaining,deletes,base_seq)
 SELECT ?,?,?,?,'pending',?,?,?,?,?
 WHERE NOT EXISTS(SELECT 1 FROM sync_batches WHERE space=? AND device=? AND state='complete' AND at>=?)
 ON CONFLICT(space,device) WHERE state<>'complete' DO UPDATE SET
 at=excluded.at,state='pending',remaining=excluded.remaining,deletes=excluded.deletes,
 base_seq=coalesce(base_seq,excluded.base_seq)
 WHERE excluded.at>=at AND (state<>'pending' OR remaining<>excluded.remaining OR deletes<>excluded.deletes)`,
				e.Space, e.Device, at, at, e.NeedItems, e.NeedBytes, e.NeedItems, e.NeedDeletes, e.Sequence, e.Space, e.Device, at)
		default:
			_, err = tx.ExecContext(ctx, `UPDATE sync_batches SET state=?,at=?,checked=0 WHERE space=? AND device=? AND at<=? AND state<>'complete' AND state<>? AND NOT(state='interrupted' AND ?='unknown')`, e.State, at, e.Space, e.Device, at, e.State, e.State)
		}
		if err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM sync_batches WHERE at<? OR id IN (SELECT id FROM sync_batches ORDER BY at DESC,id DESC LIMIT -1 OFFSET 5000)`, now.Add(-activityDays*24*time.Hour).UnixMilli())
	return err
}

// No network calls while holding the sole SQLite connection. Only unfinished
// batches need rechecking, including those that survived a process restart.
func (a *Activity) checkBatches(ctx context.Context, b syncthing.ActivityBatch) {
	if b.Check == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	// Index events shorten the wait only for the exact peer and space.
	// The existing sequence check remains the sole completion criterion.
	due := "checked < ? - 15000"
	for range b.IndexHints {
		due += " OR (space=? AND device=? AND checked < ? - 5000)"
	}
	for range 4 {
		var id int64
		var space, device string
		var seq sql.NullInt64
		now := time.Now()
		args := []any{now.UnixMilli()}
		for _, h := range b.IndexHints {
			args = append(args, h.Space, h.Device, now.UnixMilli())
		}
		err := a.db.QueryRowContext(ctx, `SELECT id,space,device,base_seq FROM sync_batches
 WHERE state<>'complete' AND state<>'interrupted' AND (`+due+`)
 ORDER BY checked LIMIT 1`, args...).Scan(&id, &space, &device, &seq)
		if err != nil {
			return
		}
		e := b.Check(ctx, space, device)
		if ctx.Err() != nil {
			return
		}
		if e.State == "complete" && (!seq.Valid || e.Sequence == nil || *e.Sequence <= seq.Int64) {
			e.State = "unknown"
		}
		if e.State == "complete" || e.State == "pending" {
			_, err = a.db.ExecContext(ctx, `UPDATE sync_batches SET state=?,at=?,checked=?,remaining=?,deletes=? WHERE id=?`,
				e.State, e.At.UnixMilli(), now.UnixMilli(), e.NeedItems, e.NeedDeletes, id)
		} else {
			_, err = a.db.ExecContext(ctx, `UPDATE sync_batches SET state=?,gap=gap OR ?='interrupted',checked=? WHERE id=?`, e.State, e.State, now.UnixMilli(), id)
		}
		if err != nil {
			return
		}
	}
}

func (a *Activity) batches(ctx context.Context, q ActivityQuery) (ActivityPage, error) {
	var page ActivityPage
	statement := `SELECT id,space,device,started,at,state,initial,bytes,remaining,deletes,gap FROM sync_batches b
 WHERE at BETWEEN ? AND ? AND (?='' OR space=?) AND (?='' OR device=?)
 AND NOT EXISTS(SELECT 1 FROM space_access WHERE space=b.space AND mode='hidden')`
	if q.Batches == "latest" {
		statement += ` AND id IN (SELECT MAX(id) FROM sync_batches GROUP BY space, device)`
	}
	rows, err := a.db.QueryContext(ctx, statement+` ORDER BY at DESC,id DESC LIMIT 101 OFFSET ?`, q.From, q.To, q.Space, q.Space, q.Device, q.Device, q.Offset)
	if err != nil {
		return page, errors.New("无法读取同步记录。")
	}
	defer rows.Close()
	for rows.Next() {
		var r SyncBatch
		if err := rows.Scan(&r.ID, &r.Space, &r.Device, &r.Started, &r.At, &r.State, &r.Initial, &r.Bytes, &r.Remaining, &r.Deletes, &r.Gap); err != nil {
			return page, err
		}
		if len(page.Batches) == 100 {
			page.Next = q.Offset + 100
			break
		}
		page.Batches = append(page.Batches, r)
	}
	return page, rows.Err()
}
