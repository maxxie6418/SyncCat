package syncthing

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResourceRestrictions(t *testing.T) {
	good := ResourceValues{"fsWatcherDelayS": 20, "fsWatcherTimeoutS": 60, "copiers": 1, "hashers": 1, "pullerMaxPendingKiB": 16384}
	if !validResources(good, folderLimits) {
		t.Fatal("preset rejected")
	}
	for name, v := range (ResourceValues{"fsWatcherDelayS": 0, "fsWatcherTimeoutS": 10, "copiers": -1, "hashers": 1.5, "pullerMaxPendingKiB": 1, "maxFolderConcurrency": 1, "paused": 1}) {
		bad := maps.Clone(good)
		bad[name] = v
		if validResources(bad, folderLimits) {
			t.Fatal(name)
		}
	}
	if validResources(good, nodeLimits) || validResources(nil, folderLimits) || validResources(ResourceValues{"maxFolderConcurrency": 65}, nodeLimits) {
		t.Fatal("invalid scope or limit accepted")
	}
}

func TestScopedScan(t *testing.T) {
	root := engineTempDir(t)
	space := Space{Path: filepath.Join(root, "files")}
	if err := os.Mkdir(space.Path, 0700); err != nil {
		t.Fatal(err)
	}
	const sub = "照片 & 1.jpg"
	if err := os.WriteFile(filepath.Join(space.Path, sub), nil, 0600); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/rest/db/scan" || r.URL.Query().Get("folder") != "test" || r.URL.Query().Get("sub") != sub {
			t.Error("wrong scan scope")
		}
		<-release
	}))
	defer server.Close()
	m := Manager{root: filepath.Join(root, "app"), engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}, scanCtx: context.Background(), scans: make(map[string]*scanJob)}
	for _, path := range []string{"", ".", "../file", "/absolute", "missing", "a\\b", ".stfolder", "a/../file", "a:stream"} {
		if m.validateScanPath(space, path) == nil {
			t.Fatal(path)
		}
	}
	if err := m.validateScanPath(space, sub); err != nil {
		t.Fatal(err)
	}
	if err := m.queuePath("test", sub); err != nil {
		t.Fatal(err)
	}
	job := m.scans["test"]
	if m.queuePath("test", sub) != nil || m.scans["test"] != job || m.queuePath("test", "") == nil {
		t.Error("scan request coalescing failed")
	}
	close(release)
	select {
	case <-job.done:
		if job.err != nil {
			t.Fatal(job.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scan timed out")
	}
}

func TestNativeResources(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires isolated official engine")
	}
	root := engineTempDir(t)
	ctx := t.Context()
	m, err := New(binary, filepath.Join(root, "app"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	m.nativeSync = false
	defer m.Close()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, m)
	dir := filepath.Join(root, "files")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	added, err := m.Action(ctx, Request{Action: "add_space", Path: dir, Label: "resource-test"})
	if err != nil {
		t.Fatal(err)
	}
	id := added.(AddSpaceResult).SpaceID
	run := func(req Request) ResourceSettings {
		t.Helper()
		value, err := m.Action(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return value.(ResourceSettings)
	}
	folder := Request{Action: "space_resources", ID: id}
	node := Request{Action: "node_resources"}
	initial := run(folder).Current
	original := run(node).Current
	t.Log("baseline", initial, original)
	for i, req := range []Request{folder, folder, node} {
		before := run(req)
		next := ResourceValues{"fsWatcherDelayS": 20, "fsWatcherTimeoutS": 60, "copiers": 1, "hashers": 1, "pullerMaxPendingKiB": 16384}
		if i == 1 {
			next = ResourceValues{"fsWatcherDelayS": 5, "fsWatcherTimeoutS": 0, "copiers": 8, "hashers": 4, "pullerMaxPendingKiB": 65536}
		}
		if req.ID == "" {
			next = ResourceValues{"maxFolderConcurrency": 1}
		}
		req.Resources = &ResourceChange{before.Current, next}
		changed := run(req)
		var restart map[string]bool
		if err := m.rest(ctx, "GET", "config/restart-required", nil, &restart); err != nil {
			t.Fatal(err)
		}
		if requires, ok := restart["requiresRestart"]; !ok || requires {
			t.Fatalf("%s unexpected restart state %v", req.Action, restart)
		}
		if req.ID == "" {
			if err := m.Start(ctx); err != nil {
				t.Fatal(err)
			}
			waitReady(t, m)
			if !maps.Equal(run(node).Current, next) {
				t.Fatal("node limit did not persist")
			}
		}
		if !maps.Equal(changed.Undo, before.Current) || !maps.Equal(changed.Current, next) {
			t.Fatal(changed)
		}
		if _, err := m.Action(ctx, req); err == nil {
			t.Fatal("stale write accepted")
		}
		if req.ID == "" && !maps.Equal(run(folder).Current, initial) || req.ID != "" && !maps.Equal(run(node).Current, original) {
			t.Fatal("changed other scope")
		}
		req.Resources = &ResourceChange{changed.Current, changed.Undo}
		if !maps.Equal(run(req).Current, before.Current) {
			t.Fatal("undo failed")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Action(ctx, Request{Action: "scan_path", ID: id, Sub: "hello.txt"}); err != nil {
		t.Fatal(err)
	}
	job := m.scans[id]
	select {
	case <-job.done:
		if job.err != nil {
			t.Fatal(job.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("scan timed out")
	}
}
