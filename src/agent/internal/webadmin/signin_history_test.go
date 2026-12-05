package webadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSigninHistoryIsPrivateAndRecordsOnlyOutcomes(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	audit, err := OpenActivity(root)
	if err != nil {
		t.Fatal(err)
	}
	defer audit.Close()
	const origin = "https://sync.example.com"
	console := &Console{Activity: audit}
	handler, err := New(filepath.Join(root, "auth.json"), root, origin, testCode, func(context.Context) (Status, error) { return Status{}, nil }, console)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", path, response.Code, want, response.Body.String())
		}
		return response
	}
	const history = "/api/console/activity/signins"
	request(http.MethodGet, history, "", nil, http.StatusUnauthorized)
	setup := request(http.MethodPost, "/api/auth/activate", `{"code":"`+testCode+`","username":"owner","password":"`+testPassword+`"}`, nil, http.StatusOK)
	signedIn := request(http.MethodPost, "/api/auth/login", `{"username":"owner","password":"`+testPassword+`"}`, nil, http.StatusOK)
	wrong := `{"username":"synthetic-claimed-identifier","password":"synthetic-wrong-secret"}`
	for _, want := range []int{401, 401, 429, 429} {
		request(http.MethodPost, "/api/auth/login", wrong, nil, want)
	}
	request(http.MethodGet, history, "", setup.Result().Cookies()[0], http.StatusUnauthorized)
	response := request(http.MethodGet, history, "", signedIn.Result().Cookies()[0], http.StatusOK)
	var rows struct{ Items []signinEntry }
	if err := json.Unmarshal(response.Body.Bytes(), &rows); err != nil || len(rows.Items) != 5 {
		t.Fatalf("expected two successful, two failed and one lock event: %v", err)
	}
	for _, value := range []string{testCode, testPassword, "synthetic-claimed-identifier", "synthetic-wrong-secret", signedIn.Result().Cookies()[0].Value} {
		if strings.Contains(response.Body.String(), value) {
			t.Fatal("login history response included credential or request contents")
		}
	}
	filtered := request(http.MethodGet, history+"?result=locked", "", signedIn.Result().Cookies()[0], http.StatusOK)
	if err := json.Unmarshal(filtered.Body.Bytes(), &rows); err != nil || len(rows.Items) != 1 || rows.Items[0].Result != "locked" || rows.Items[0].Entry != "https" {
		t.Fatal("lock history or entry classification did not match")
	}
}
