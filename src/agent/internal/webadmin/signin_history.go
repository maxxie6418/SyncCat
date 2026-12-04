package webadmin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

const signinRows = 3000

type signinEntry struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Method string `json:"method"`
	Entry  string `json:"entry"`
	Result string `json:"result"`
}

func (a *webAdmin) recordSignin(r *http.Request, method string, until time.Time, authErr error) {
	if a.activity == nil {
		return
	}
	var result string
	var deadline *int64
	switch authErr {
	case nil:
		result = "success"
	case errCredentials, errCode:
		result = "failed"
	case errLocked:
		result = "locked"
		millis := until.UnixMilli()
		deadline = &millis
	default:
		return
	}
	entry := "https"
	if isLocalHost(r) {
		entry = "loopback"
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	tx, err := a.activity.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	now := a.now()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO signin_history(at,method,entry,result,locked_until) VALUES(?,?,?,?,?)`,
		now.UnixMilli(), method, entry, result, deadline); err != nil {
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM signin_history WHERE at < ? OR id <= COALESCE((SELECT id FROM signin_history ORDER BY id DESC LIMIT 1 OFFSET ?),0)`,
		now.Add(-activityDays*24*time.Hour).UnixMilli(), signinRows); err != nil {
		return
	}
	_ = tx.Commit()
}

func (c *Console) signinList(w http.ResponseWriter, r *http.Request) {
	if c.Activity == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("登录记录暂不可用。"))
		return
	}
	query := r.URL.Query()
	result := query.Get("result")
	if result != "" && result != "success" && result != "failed" && result != "locked" {
		consoleError(w, http.StatusBadRequest, errors.New("无效的登录结果筛选。"))
		return
	}
	from, _ := strconv.ParseInt(query.Get("from"), 10, 64)
	from = max(from, time.Now().Add(-activityDays*24*time.Hour).UnixMilli())
	offset, _ := strconv.Atoi(query.Get("offset"))
	offset = min(max(offset, 0), signinRows)
	rows, err := c.Activity.db.QueryContext(r.Context(), `SELECT id,at,method,entry,result FROM signin_history
WHERE at >= ? AND (? = '' OR result = ?) ORDER BY at DESC, id DESC LIMIT 101 OFFSET ?`, from, result, result, offset)
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取登录记录。"))
		return
	}
	defer rows.Close()
	items := make([]signinEntry, 0, 100)
	for rows.Next() {
		var item signinEntry
		if err := rows.Scan(&item.ID, &item.At, &item.Method, &item.Entry, &item.Result); err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取登录记录。"))
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("无法读取登录记录。"))
		return
	}
	var next int
	if len(items) == 101 {
		next = offset + 100
		items = items[:100]
	}
	writeJSON(w, http.StatusOK, struct {
		Items []signinEntry `json:"items"`
		Next  int           `json:"next,omitempty"`
	}{items, next})
}
