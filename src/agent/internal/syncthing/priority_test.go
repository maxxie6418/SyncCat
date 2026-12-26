package syncthing

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPriorityPair(t *testing.T) {
	spaces := []Space{{ID: "notes", State: "sync-waiting", needItems: 1}, {ID: "bulk", State: "syncing", needItems: 5}, {ID: "manual", Paused: true, needItems: 5}}
	if priorityPair(spaces, "notes") != "bulk" {
		t.Fatal("eligible pair")
	}
	if priorityPair(spaces, "manual") != "" || priorityPair(spaces, "absent") != "" {
		t.Fatal("wrong target")
	}
	for _, third := range []Space{
		{ID: "another", State: "idle", needItems: 1},
		{ID: "encrypted", Mode: "receiveencrypted", State: "syncing", needItems: 1},
		{ID: "offline", State: "unknown"},
	} {
		if priorityPair(append(spaces, third), "notes") != "" {
			t.Fatal("ambiguous contenders")
		}
	}
	for _, kind := range []string{"priority_begin", "priority_cancel"} {
		if !(NativeRequest{Kind: kind}).Write() {
			t.Fatal("missing write check")
		}
	}
}

func TestPriorityLeaseRecovery(t *testing.T) {
	var slots atomic.Int32
	var deny atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/config/options" {
			t.Error("unexpected operation", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Method == "PATCH" {
			if deny.Load() {
				w.WriteHeader(503)
				return
			}
			var patch map[string]int
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 || patch["maxFolderConcurrency"] != 1 {
				t.Error("unrelated settings changed")
			}
			slots.Store(1)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int32{"maxFolderConcurrency": slots.Load()})
	}))
	defer server.Close()
	root := t.TempDir()
	newNode := func() *Manager {
		return &Manager{root: root, engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	}
	record := func() *Manager {
		m := newNode()
		m.priority = &priorityLease{Target: "a", Other: "b", Until: time.Now().Add(30 * time.Second)}
		m.priorityLoaded = true
		raw, _ := json.Marshal(m.priority)
		if err := os.WriteFile(m.priorityPath(), raw, 0600); err != nil {
			t.Fatal(err)
		}
		slots.Store(2)
		return m
	}
	verify := func(m *Manager, want int32) {
		t.Helper()
		if err := m.MaintainPriority(t.Context()); err != nil || slots.Load() != want || m.priority != nil {
			t.Fatalf("recovery failed: %v %d", err, slots.Load())
		}
		if _, err := os.Stat(m.priorityPath()); !os.IsNotExist(err) {
			t.Fatal("stale journal")
		}
	}
	record()
	verify(newNode(), 1)
	m := record()
	m.priority.Until = time.Now().Add(-time.Minute)
	verify(m, 1)
	m = record()
	if _, err := m.requestPriority(t.Context(), "b", true); err == nil || slots.Load() != 2 {
		t.Fatal("cancelled wrong target")
	}
	if _, err := m.requestPriority(t.Context(), "a", true); err != nil {
		t.Fatal(err)
	}
	verify(m, 1)
	record()
	slots.Store(4)
	verify(newNode(), 4)
	record()
	deny.Store(true)
	if newNode().MaintainPriority(t.Context()) == nil {
		t.Fatal("failed restoration ignored")
	}
	deny.Store(false)
	verify(newNode(), 1)
}
