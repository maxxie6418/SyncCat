package webadmin

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNodeUpdateAvailability(t *testing.T) {
	statusFrom := func(socket string) nodeUpdateStatus {
		t.Helper()
		mux := http.NewServeMux()
		(&webAdmin{}).registerNodeUpdate(mux, socket)
		reply := httptest.NewRecorder()
		mux.ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "/api/console/update", nil))
		var status nodeUpdateStatus
		if reply.Code != http.StatusOK || json.NewDecoder(reply.Body).Decode(&status) != nil {
			t.Fatalf("unexpected updater status response %d", reply.Code)
		}
		return status
	}
	if status := statusFrom(""); status.Supported || status.Available {
		t.Fatalf("unconfigured host reported as available: %+v", status)
	}
	socket := filepath.Join(t.TempDir(), "host.sock")
	if status := statusFrom(socket); !status.Supported || status.Available || status.Error == "" {
		t.Fatalf("unreachable host reported as available: %+v", status)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("Unix sockets unavailable in this test directory: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "idle"})
	})}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	if status := statusFrom(socket); !status.Supported || !status.Available || status.Phase != "idle" {
		t.Fatalf("reachable host reported as unavailable: %+v", status)
	}
}

func TestNodeUpdateCheckAuth(t *testing.T) {
	root := t.TempDir()
	socket := filepath.Join(root, "host.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("Unix sockets unavailable in this test directory: %v", err)
	}
	var checks, installs atomic.Int32
	var oldHost atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /check", func(w http.ResponseWriter, r *http.Request) {
		if oldHost.Load() {
			http.NotFound(w, r)
			return
		}
		checks.Add(1)
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "available", Version: "v0.7.3"})
	})
	mux.HandleFunc("POST /update", func(w http.ResponseWriter, _ *http.Request) {
		installs.Add(1)
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "checking"})
	})
	server := &http.Server{Handler: mux}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()

	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	handler, err := New(filepath.Join(root, "auth.json"), root, "", testCode,
		func(context.Context) (Status, error) { return Status{}, nil }, &Console{UpdateSocket: socket})
	if err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	post := func(path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if session != nil {
			req.AddCookie(session)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Fatalf("POST %s: got %d, want %d: %s", path, reply.Code, want, reply.Body.String())
		}
		return reply
	}
	post("/api/console/update/check", "{}", http.StatusUnauthorized)
	activation := post("/api/auth/activate", `{"code":"`+testCode+`","username":"owner","password":"`+testPassword+`"}`, http.StatusOK)
	session = activation.Result().Cookies()[0]
	status := post("/api/console/update/check", "{}", http.StatusOK)
	if !strings.Contains(status.Body.String(), `"phase":"available"`) || checks.Load() != 1 || installs.Load() != 0 {
		t.Fatalf("check should only discover the new release: %s", status.Body.String())
	}
	post("/api/console/update", "{}", http.StatusUnprocessableEntity)
	oldHost.Store(true)
	post("/api/console/update/check", "{}", http.StatusNotImplemented)
	if installs.Load() != 0 {
		t.Fatal("read-only checks or missing password started an installation")
	}
	post("/api/console/update", `{"password":"`+testPassword+`"}`, http.StatusOK)
	if installs.Load() != 1 {
		t.Fatal("password-confirmed installation did not reach the host")
	}
}
