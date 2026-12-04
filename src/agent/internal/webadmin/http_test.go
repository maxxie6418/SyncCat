package webadmin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapRotatesCredentialsAndSessions(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "auth.json")
	overview := func(context.Context) (Status, error) { return Status{DeviceName: "test-node"}, nil }
	handler, err := New(state, root, "https://synccat.example.com", overview)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, url, body string, session *http.Cookie, origin string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if session != nil {
			req.AddCookie(session)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, req.URL.Path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	const local = "http://localhost:17680"
	const public = "https://synccat.example.com"
	request("GET", local+"/api/status", "", nil, "", 401)
	request("GET", "http://rebinding.example.com/api/status", "", nil, "", 403)
	body := `{"username":"admin","password":"admin321"}`
	request("POST", public+"/api/auth/login", body, nil, "", 403)
	request("POST", local+"/api/auth/login", body, nil, "https://unrelated.example.com", 403)
	rec := request("POST", local+"/api/auth/login", body, nil, "", 200)
	initial := rec.Result().Cookies()[0]
	if !initial.HttpOnly || initial.SameSite != http.SameSiteStrictMode || !strings.Contains(rec.Body.String(), `"mustChange":true`) {
		t.Fatal("expected a restricted initial session and a protected cookie")
	}
	request("GET", local+"/api/status", "", initial, "", 403)
	for _, candidate := range []string{"12345678", "abcdefgh", "abc123", initialPassword} {
		request("POST", local+"/api/auth/password", `{"password":"`+candidate+`"}`, initial, "", 400)
	}
	const password = "new!1234"
	rec = request("POST", local+"/api/auth/password", `{"password":"`+password+`"}`, initial, "", 200)
	replacement := rec.Result().Cookies()[0]
	request("GET", local+"/api/status", "", replacement, "", 200)
	request("GET", local+"/api/status", "", initial, "", 401)
	request("POST", local+"/api/auth/logout", "{}", replacement, "", 200)
	request("GET", local+"/api/status", "", replacement, "", 401)
	handler, err = New(state, root, public, overview)
	if err != nil {
		t.Fatal(err)
	}
	request("POST", local+"/api/auth/login", body, nil, "", 401)
	rec = request("POST", public+"/api/auth/login", `{"username":"admin","password":"`+password+`"}`, nil, "", 200)
	if !rec.Result().Cookies()[0].Secure || strings.Contains(rec.Body.String(), `"mustChange":true`) {
		t.Fatal("expected the replacement password to persist and HTTPS cookie to be Secure")
	}
	data, err := os.ReadFile(state)
	if err != nil || strings.Contains(string(data), password) {
		t.Fatal("password must not be stored in plaintext")
	}
}
