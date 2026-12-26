package webadmin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"synccat/agent/internal/shareinvite"
)

func TestLinkInviteErrorResponse(t *testing.T) {
	c := Console{Invites: shareinvite.New(nil, make(chan struct{}, 1), "", "", shareinvite.Tailnet{})}
	t.Cleanup(c.Invites.Close)
	check := func(body string, want map[string]any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/console/invites", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.linkInvite(w, r)
		var got map[string]any
		if w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("expected HTTP 400 with only the safe invitation error fields")
		}
	}
	check(`{"action":"join","link":"synccat://join/private-fixture!","password":"0007","directory":"private-folder"}`, map[string]any{
		"error":         "请输入有效的 SyncCat 空间邀请链接。",
		"inviteFailure": map[string]any{"stage": "link", "reason": "invalid_link", "channel": "unknown"},
	})
	check(`{"action":"unknown"}`, map[string]any{"error": "未知的链接邀请操作。"})
}
