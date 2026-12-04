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

func TestHTTPSActivationSetsAccountAndConsumesCode(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "auth.json")
	overview := func(context.Context) (Status, error) { return Status{DeviceName: "test-node"}, nil }
	handler, err := New(state, root, "https://synccat.example.com", testCode, overview, nil)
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
		if req.URL.Scheme == "https" {
			req.TLS = nil
			req.Header.Set("X-Forwarded-Proto", "https")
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
	rec := request("GET", public+"/api/auth/session", "", nil, "", 200)
	if !strings.Contains(rec.Body.String(), `"needsActivation":true`) || strings.Contains(rec.Body.String(), testCode) {
		t.Fatal("the session view must indicate setup without disclosing the code")
	}
	legacy := `{"username":"admin","password":"admin321"}`
	request("POST", public+"/api/auth/login", legacy, nil, public, 409)
	activation := func(code, password string) string {
		return `{"code":"` + code + `","username":"owner","password":"` + password + `"}`
	}
	request("POST", public+"/api/auth/activate", activation(testCode, testPassword), nil, "https://unrelated.example.com", 403)
	request("POST", public+"/api/auth/activate", activation("745829", testPassword), nil, public, 401)
	for _, candidate := range []string{"12345678", "abcdefgh", "abc123", "admin321"} {
		request("POST", public+"/api/auth/activate", activation(testCode, candidate), nil, public, 400)
	}
	rec = request("POST", public+"/api/auth/activate", activation(testCode, testPassword), nil, public, 200)
	session := rec.Result().Cookies()[0]
	if !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode || strings.Contains(rec.Body.String(), `"needsActivation"`) {
		t.Fatal("activation should establish a protected HTTPS session")
	}
	request("GET", public+"/api/status", "", session, "", 200)
	request("POST", public+"/api/auth/activate", activation(testCode, "another!1234"), nil, public, 409)
	request("POST", public+"/api/auth/logout", "{}", session, public, 200)
	request("GET", public+"/api/status", "", session, "", 401)
	handler, err = New(state, root, public, "", overview, nil)
	if err != nil {
		t.Fatal(err)
	}
	request("POST", public+"/api/auth/activate", activation(testCode, testPassword), nil, public, 409)
	request("POST", local+"/api/auth/login", legacy, nil, "", 401)
	request("POST", public+"/api/auth/login", `{"username":"owner","password":"`+testPassword+`"}`, nil, public, 200)
	data, err := os.ReadFile(state)
	if err != nil || strings.Contains(string(data), testPassword) || strings.Contains(string(data), testCode) {
		t.Fatal("state file must not retain the plaintext password or activation code")
	}
}
