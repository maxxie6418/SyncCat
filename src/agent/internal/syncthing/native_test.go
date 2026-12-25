package syncthing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeTools(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("requires local official engine")
	}
	root := engineTempDir(t)
	ctx := t.Context()
	m, e := New(binary, filepath.Join(root, "state"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if e != nil {
		t.Fatal(e)
	}
	m.nativeSync = false
	defer m.Close()
	if e = m.Start(ctx); e != nil {
		t.Fatal(e)
	}
	waitReady(t, m)
	dir := filepath.Join(root, "data")
	if e = os.MkdirAll(filepath.Join(dir, "photos"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "photos", "a.txt"), []byte("sample"), 0600); e != nil {
		t.Fatal(e)
	}
	added, e := m.Action(ctx, Request{Action: "add_space", Path: dir, Label: "isolated"})
	if e != nil {
		t.Fatal(e)
	}
	id := added.(AddSpaceResult).SpaceID
	run := func(q NativeRequest) any {
		t.Helper()
		q.Space = id
		got, err := m.Action(ctx, Request{Action: "native", Native: &q})
		if err != nil {
			t.Fatalf("%s: %v", q.Kind, err)
		}
		return got
	}
	for _, kind := range []string{"errors", "stats", "network"} {
		run(NativeRequest{Kind: kind})
	}
	for _, prefix := range []string{"", "photos"} {
		var page NativePage
		for range 25 {
			page = run(NativeRequest{Kind: "browse", Path: prefix}).(NativePage)
			if len(page.Items) > 0 {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if len(page.Items) != 1 || page.Items[0].Directory != (prefix == "") {
			t.Errorf("index %s %+v", prefix, page)
		}
	}
	values := run(NativeRequest{Kind: "policy"}).(map[string]any)["values"].(map[string]string)
	t.Log("initial", values)
	for key, v := range map[string]string{"order": "smallestFirst", "minDiskFree": "2%", "blockPullOrder": "inOrder", "copyRangeMethod": "all"} {
		t.Log("testing", key)
		q := NativeRequest{Kind: "policy", Change: &PolicyChange{key, values[key], v}}
		run(q)
		if _, err := m.Native(ctx, &NativeRequest{Kind: "policy", Space: id, Change: q.Change}); err == nil {
			t.Fatal("accepted stale write")
		}
		q.Change = &PolicyChange{key, v, values[key]}
		run(q)
	}
	for _, s := range []VersionSettings{{Strategy: "simple", Count: 3}, {Strategy: "staggered", Days: 30}, {Strategy: "trashcan", Days: 7}, {Strategy: "off"}} {
		current, err := m.SpaceVersionSettings(ctx, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.Previous = current.Previous
		got, err := m.SpaceVersionSettings(ctx, id, &s)
		if err != nil || got.Strategy != s.Strategy {
			t.Fatalf("strategy %s %v", s.Strategy, err)
		}
	}
	base := filepath.Join(root, "archive")
	if destination := os.Getenv("SYNCCAT_TEST_ARCHIVE_PARENT"); destination != "" {
		parent, e := os.MkdirTemp(destination, "synccat-test-")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { os.RemoveAll(parent) })
		base = filepath.Join(parent, "archive")
	}
	if e = os.Mkdir(base, 0700); e != nil {
		t.Fatal(e)
	}
	change := func(location string) error {
		current, err := m.SpaceVersionSettings(ctx, id, nil)
		if err != nil {
			return err
		}
		current, err = m.SpaceVersionSettings(ctx, id, &VersionSettings{Strategy: "simple", Count: 4, Previous: current.Previous, Archive: &location})
		if err == nil && (current.Archive == nil || *current.Archive != location || !current.Editable) {
			t.Fatalf("settings %+v", current)
		}
		return err
	}
	if change(dir) == nil {
		t.Fatal("archive inside sync root")
	}
	if e = change(base); e != nil {
		t.Fatal(e)
	}
	v, e := m.Versioning(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	actions, e := m.OpenArchiveDirectory(ctx, id, v, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = actions.WriteFile("sample", []byte("prior"), 0600); e != nil {
		t.Fatal(e)
	}
	actions.Close()
	if err := os.Rename(filepath.Join(base, archiveLeaf(id)), filepath.Join(base, "offline")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.OpenArchiveDirectory(ctx, id, v, true); err == nil {
		t.Fatal("missing archive accepted")
	}
	if change(base) == nil {
		t.Fatal("recreated an offline archive")
	}
	if err := os.Rename(filepath.Join(base, "offline"), filepath.Join(base, archiveLeaf(id))); err != nil {
		t.Fatal(err)
	}
	if e = change(""); e != nil {
		t.Fatal(e)
	}
	if m.checkArchiveOverlap(base) == nil {
		t.Fatal("archive no longer protected")
	}
	if e = change(base); e != nil {
		t.Fatal(e)
	}
	if raw, e := os.ReadFile(filepath.Join(base, archiveLeaf(id), "actions", "sample")); e != nil || string(raw) != "prior" {
		t.Fatal("lost history")
	}
	if e = change(""); e != nil {
		t.Fatal(e)
	}
	// Simulate a folder joined as receive-only without changing the product's join-only rule.
	if e = m.rest(ctx, "PATCH", "config/folders/"+id, map[string]string{"type": "receiveonly"}, nil); e != nil {
		t.Fatal(e)
	}
	run(NativeRequest{Kind: "changes"})
}
func TestNativeEventAndPageBoundaries(t *testing.T) {
	now := time.Now()
	signals := newSignals()
	signals.observe("FolderScanProgress", now, "s", "", "", "", ScanSample{Current: 3, Total: 5})
	signals.observe("FolderWatchStateChanged", now, "s", "", "failed", "", ScanSample{})
	signals.observe("DeviceDiscovered", now, "", "p", "", "", ScanSample{})
	signals.observe("ListenAddressesChanged", now, "", "", "", "", ScanSample{})
	s := Snapshot{Spaces: []Space{{ID: "s", State: "scanning", Watcher: new(true), LocalFiles: new(int64(1))}}, Devices: []Device{{ID: "p"}}}
	signals.decorate(&s)
	if s.Spaces[0].Scan == nil || s.Spaces[0].WatchRecovered == 0 || s.ListenerChanged == 0 || s.Devices[0].DiscoveredAt == 0 {
		t.Fatal("missing signal")
	}
	var batch ActivityBatch
	batch.hint("s", "p")
	batch.hint("s", "p")
	if len(batch.IndexHints) != 1 {
		t.Fatal("duplicate check")
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/events":
			fmt.Fprintf(w, `[{"time":%q,"type":"RemoteDownloadProgress","data":{"folder":"s","device":"p","state":{"a.txt":4}}}]`, now.Format(time.RFC3339Nano))
		case "/rest/folder/errors":
			fmt.Fprint(w, `{"errors":[{"path":"file","error":"open /private/secret permission denied"},{"path":"../other"},{"path":".hidden/file"}]}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
	tasks := []QueueFile{{Space: "s", Device: "p", Path: "a.txt", Direction: "send"}, {Space: "s", Device: "other", Path: "a.txt", Direction: "send"}}
	api.attachRemoteProgress(context.Background(), tasks)
	if tasks[0].RemoteBlocks != 4 || tasks[1].RemoteBlocks != 0 || tasks[0].Done != nil {
		t.Fatal(tasks)
	}
	page, e := api.nativePage(t.Context(), Space{ID: "s"}, NativeRequest{Kind: "errors"})
	data, _ := json.Marshal(page)
	if e != nil || len(page.Items) != 1 || !page.Filtered || strings.Contains(string(data), "secret") {
		t.Fatal(page, e)
	}
}

func TestPriorityRequiresLiveQueue(t *testing.T) {
	writes := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/config/folders":
			fmt.Fprint(w, `[{"id":"s","type":"sendreceive"}]`)
		case "/rest/db/need":
			fmt.Fprint(w, `{"queued":[{"name":"a & b.txt"},{"name":"gone","deleted":true}],"progress":[{"name":"active"}],"rest":[{"name":"later"}]}`)
		case "/rest/db/prio":
			if r.URL.Query().Get("folder") != "s" || r.Method != "POST" {
				t.Error("wrong target")
			}
			writes <- r.URL.Query().Get("file")
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	for _, name := range []string{"active", "later", "gone", "../escape", "unlisted", "a & b.txt"} {
		_, err := m.Native(t.Context(), &NativeRequest{Space: "s", Kind: "priority", Path: name})
		if (err == nil) != (name == "a & b.txt") {
			t.Fatalf("%q: %v", name, err)
		}
	}
	if len(writes) != 1 || <-writes != "a & b.txt" {
		t.Fatal("unexpected priority writes")
	}
}

func TestProtectExternalAndStaleStrategies(t *testing.T) {
	v := Versioning{Type: "external", Params: map[string]string{"command": "private"}}
	if err := applyStrategy(&v, VersionSettings{Strategy: "trashcan", Previous: v.revision()}); err == nil || v.Type != "external" {
		t.Fatal("external configuration overwritten")
	}
	v = Versioning{Type: "simple", Params: map[string]string{"keep": "5"}}
	before := v.revision()
	v.Params["keep"] = "8"
	if err := applyStrategy(&v, VersionSettings{Strategy: "off", Previous: before}); err == nil || v.Type != "simple" {
		t.Fatal("stale form overwrote policy")
	}
}

func TestRemoteProgressInvalidation(t *testing.T) {
	now := time.Now()
	sample := func(at time.Time, n int) string {
		return fmt.Sprintf(`{"time":%q,"type":"RemoteDownloadProgress","data":{"folder":"s","device":"p","state":{"a":%d}}}`, at.Format(time.RFC3339Nano), n)
	}
	good := sample(now, 3)
	for name, events := range map[string]string{
		"expired":    sample(now.Add(-15*time.Second), 3),
		"oversize":   sample(now, 6),
		"cleared":    good + "," + sample(now, 0),
		"disconnect": good + `,{"type":"DeviceDisconnected","data":{"id":"p"}}`,
		"reconnect":  good + `,{"type":"DeviceConnected","data":{"id":"p"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "["+events+"]") }))
			defer server.Close()
			api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
			tasks := []QueueFile{{Space: "s", Device: "p", Path: "a", Direction: "send", Reason: "remote-need", blocks: 5}}
			api.attachRemoteProgress(t.Context(), tasks)
			if tasks[0].RemoteBlocks != 0 || tasks[0].Reason != "remote-need" {
				t.Fatal(tasks)
			}
		})
	}
}
