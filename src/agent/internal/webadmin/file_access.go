package webadmin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

func (c *Console) accessMode(ctx context.Context, space string) (string, error) {
	if c.Activity == nil {
		return "", errors.New("空间访问设置不可用。")
	}
	var mode string
	err := c.Activity.db.QueryRowContext(ctx, `SELECT mode FROM space_access WHERE space=?`, space).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "read", nil
	}
	return mode, err
}

func (c *Console) fileAccess(w http.ResponseWriter, r *http.Request) {
	space := r.URL.Query().Get("space")
	var body struct {
		Mode string `json:"mode"`
	}
	if r.Method == http.MethodPost {
		if !readJSON(w, r, &body) {
			return
		}
		if body.Mode != "read" && body.Mode != "write" && body.Mode != "hidden" {
			consoleError(w, http.StatusBadRequest, errPath)
			return
		}
	}
	c.withManager(w, r, func(ctx context.Context) {
		root, err := c.spaceRoot(ctx, space)
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
			return
		}
		root.Close()
		mode, err := c.accessMode(ctx, space)
		if err == nil && body.Mode != "" {
			mode = body.Mode
			_, err = c.Activity.db.ExecContext(ctx, `INSERT INTO space_access(space,mode) VALUES(?,?) ON CONFLICT(space) DO UPDATE SET mode=excluded.mode`, space, mode)
		}
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("空间访问设置不可用。"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"mode": mode})
	})
}

func (c *Console) mayWrite(ctx context.Context, w http.ResponseWriter, space string) bool {
	mode, err := c.accessMode(ctx, space)
	if err != nil || mode != "write" {
		consoleError(w, http.StatusForbidden, errors.New("请先为此空间启用网页写入。"))
		return false
	}
	return true
}
