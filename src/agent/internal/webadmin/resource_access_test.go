package webadmin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResourceAccess(t *testing.T) {
	a, err := OpenActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err = a.db.Exec("INSERT INTO space_access VALUES ('hidden','hidden'),('edit','write')"); err != nil {
		t.Fatal(err)
	}
	c := Console{Activity: a, Gate: make(chan struct{}, 1)}
	for _, tc := range []struct {
		method, path, body string
		status             int
		handler            http.HandlerFunc
	}{
		{"POST", "/api/console/native/query", `{"kind":"revert","space":"edit","revert":{}}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/apply", `{"kind":"revert","space":"read","revert":{}}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/query", `{"kind":"network","network":{"service":"relay","mode":"private"}}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/query", `{"kind":"browse","space":"hidden"}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/query", `{"kind":"priority","space":"edit","path":"x"}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/query", `{"kind":"peer","change":{"key":"compression"}}`, 403, c.nativeQuery},
		{"POST", "/api/console/native/apply", `{"kind":"priority","space":"read","path":"x"}`, 403, c.nativeQuery},
		{"GET", "/resources?space=hidden", "", 403, c.resources},
		{"GET", "/resources?space=", "", 400, c.resources},
		{"POST", "/resources?space=read", `{"previous":{},"next":{}}`, 403, c.resources},
		{"POST", "/workspace", `{"action":"scan_path","id":"read","sub":"file"}`, 403, c.workspaceAction},
		{"POST", "/workspace", `{"action":"scan_path","id":"edit","sub":"../file"}`, 400, c.workspaceAction},
		{"POST", "/workspace", `{"action":"scan_path","id":"edit","sub":""}`, 400, c.workspaceAction},
		{"POST", "/workspace", `{"action":"node_resources","resources":{}}`, 400, c.workspaceAction},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		tc.handler(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s got %d", tc.path, tc.body, w.Code)
		}
	}
}
