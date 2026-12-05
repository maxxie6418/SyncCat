package webadmin

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
