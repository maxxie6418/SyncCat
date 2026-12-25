package syncthing

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerProgressKeepsPendingDeletesScopedToFolderAndDevice(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/db/completion" || r.URL.Query().Get("device") != "peer" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		switch r.URL.Query().Get("folder") {
		case "pending":
			fmt.Fprint(w, `{"remoteState":"valid","completion":100,"needItems":0,"needDeletes":2}`)
		case "unknown":
			fmt.Fprint(w, `{"remoteState":"valid","completion":100,"needItems":0}`)
		default:
			t.Errorf("unexpected folder: %s", r.URL)
		}
	}))
	defer server.Close()
	m := Manager{
		engineAPI:    engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")},
		peerProgress: make(map[folderPeerKey]PeerProgress),
	}
	online := peerConnection{Connected: true}
	key := folderPeerKey{folder: "pending", device: "peer"}
	spaces := []Space{{ID: key.folder, Members: []folderMember{{DeviceID: key.device}}}}
	m.observeSpaceProgress(t.Context(), spaces, map[string]peerConnection{key.device: online})
	current := spaces[0].Peers[0]
	if current.Stale || current.NeedDeletes == nil || *current.NeedDeletes != 2 {
		t.Fatalf("pending deletions missing: %+v", current)
	}
	other := m.readProgress(t.Context(), folderPeerKey{folder: "unknown", device: "peer"}, online)
	if other.State != "valid" || other.NeedDeletes != nil {
		t.Fatalf("missing delete count must stay unknown: %+v", other)
	}
	cached := m.readProgress(t.Context(), key, peerConnection{})
	if !cached.Stale || cached.ObservedAt != current.ObservedAt || cached.NeedDeletes == nil || *cached.NeedDeletes != 2 {
		t.Fatalf("offline progress lost its last observation: %+v", cached)
	}
	unseen := m.readProgress(t.Context(), folderPeerKey{folder: "pending", device: "other"}, peerConnection{})
	if unseen.State != "unknown" || unseen.NeedDeletes != nil {
		t.Fatalf("another device inherited cached progress: %+v", unseen)
	}
}

func TestLongScanRunsOnceOutsideRPC(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/db/scan" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
	api.client.Timeout = 10 * time.Millisecond
	m := Manager{engineAPI: api, scanCtx: context.Background(), scans: make(map[string]*scanJob)}
	if err := m.queuePath("folder", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("scan did not start")
	}
	job := m.scans["folder"]
	if err := m.queuePath("folder", ""); err != nil {
		t.Fatal(err)
	}
	if m.scans["folder"] != job {
		t.Fatal("duplicate scan queued")
	}
	select {
	case <-job.done:
		t.Fatal("long scan ended at RPC timeout")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case <-job.done:
	case <-time.After(time.Second):
		t.Fatal("scan did not finish")
	}
	if job.err != nil {
		t.Fatal(job.err)
	}
}

func TestManyFoldersShareStatusDeadline(t *testing.T) {
	var active atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if active.Add(1) > 4 {
			t.Error("more than four concurrent state requests")
		}
		defer active.Add(-1)
		<-r.Context().Done()
	}))
	defer server.Close()
	m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	folders := make([]Space, 30)
	path := t.TempDir()
	for i := range folders {
		folders[i].ID = fmt.Sprint(i)
		folders[i].Path = path
	}
	folders[0].Paused = true
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	start := time.Now()
	m.readStates(ctx, folders)
	if time.Since(start) > 2*time.Second {
		t.Fatal("status deadline multiplied by folder count")
	}
	if folders[0].State != "paused" {
		t.Fatal("missing cached paused configuration")
	}
	for _, f := range folders[1:] {
		if f.State != "unknown" {
			t.Fatalf("invented state %q", f.State)
		}
	}
}
func TestDifferentDeviceIsNeverReady(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{\"myID\":\"other-device\"}")
	}))
	defer server.Close()
	m := Manager{cmd: &exec.Cmd{}, done: make(chan struct{}), device: "expected", verified: true,
		engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	if state, _ := m.status(context.Background()); state != "unavailable" || m.verified {
		t.Fatal("foreign device trusted")
	}
}

func TestSpaceIssuesAndObservedCounts(t *testing.T) {
	cases := []struct {
		id, summary, state, issue string
		knownZero                 bool
	}{
		{"zero", `{"state":"idle","localFiles":0,"localBytes":0}`, "idle", "", true},
		{"absent", `{"state":"idle"}`, "idle", "", false},
		{"items", `{"state":"idle","errors":2}`, "error", "2 项", false},
		{"marker", `{"state":"error","error":"folder marker missing (private path)"}`, "error", "标记缺失", false},
		{"watch", `{"state":"scanning","watchError":"private path"}`, "scanning", "监听异常", false},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.summary) }))
			defer server.Close()
			m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
			folders := []Space{{ID: tc.id, Path: t.TempDir()}}
			m.readStates(context.Background(), folders)
			f := folders[0]
			if f.State != tc.state || !strings.Contains(f.Issue, tc.issue) || (tc.issue == "" && f.Issue != "") || strings.Contains(f.Issue, "private path") {
				t.Fatalf("unexpected state or issue: %+v", f)
			}
			if tc.knownZero {
				if f.LocalFiles == nil || *f.LocalFiles != 0 || f.LocalBytes == nil || *f.LocalBytes != 0 {
					t.Fatal("observed zero counts not preserved")
				}
			} else if f.LocalFiles != nil || f.LocalBytes != nil {
				t.Fatal("missing counts reported as measured")
			}
		})
	}
}
func TestUnscheduledDirectoryProbeIsNotAnError(t *testing.T) {
	for i := 0; i < cap(directoryProbes); i++ {
		directoryProbes <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(directoryProbes); i++ {
			<-directoryProbes
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if issue := checkFolderPath(ctx, t.TempDir()); issue != "" {
		t.Fatal("unobserved directory marked unavailable")
	}
}

func TestQueueSampleChecksConfigurationAndPermissions(t *testing.T) {
	var files atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/system/status":
			fmt.Fprint(w, `{"myID":"self"}`)
		case "/rest/config/folders":
			fmt.Fprint(w, `[{"id":"a","path":"dir","devices":[{"deviceID":"peer"}]}]`)
		case "/rest/db/remoteneed":
			files.Add(1)
			fmt.Fprint(w, `{"files":[{"name":"incoming.txt","type":"FILE","size":123}]}`)
		default:
			t.Errorf("unexpected duplicate request %s", r.URL)
		}
	}))
	defer server.Close()
	m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}, cmd: &exec.Cmd{}, verified: true, networkPrepared: true, device: "self"}
	n := int64(1)
	original := Space{ID: "a", Path: "dir", State: "idle", Members: []folderMember{{DeviceID: "peer"}}, Peers: []PeerProgress{{DeviceID: "peer", State: "valid", NeedItems: &n}}}
	m.queueSample = newQueueSample(time.Now(), []Space{original})
	hidden, err := m.ActivityQueue(t.Context(), func(context.Context, Space) (bool, error) { return false, nil })
	if err != nil || len(hidden.Spaces) != 0 || files.Load() != 0 {
		t.Fatalf("permissions ignored: %+v %v", hidden, err)
	}
	allowed, err := m.ActivityQueue(t.Context(), nil)
	if err != nil || len(allowed.Items) != 1 || allowed.Items[0].Direction != "send" || files.Load() != 1 {
		t.Fatalf("missing live file: %+v %v", allowed, err)
	}
	changed := original
	changed.Path = "new"
	if m.queueSample.apply([]Space{changed}) {
		t.Fatal("reused changed folder")
	}
	changed = original
	changed.Members[0].DeviceID = "other"
	if m.queueSample.apply([]Space{changed}) {
		t.Fatal("reused changed membership")
	}
	m.queueSample.at = time.Now().Add(-2 * time.Second)
	if m.queueSample.apply([]Space{m.queueSample.spaces["a"]}) {
		t.Fatal("reused expired progress")
	}
}

func TestProgressBoundedParallelReads(t *testing.T) {
	var running, peak atomic.Int32
	ready := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				if n == 3 {
					close(ready)
				}
				break
			}
		}
		select {
		case <-ready:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, `{"remoteState":"valid","needItems":1}`)
	}))
	defer server.Close()
	m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
	spaces := []Space{{ID: "f"}}
	online := map[string]peerConnection{}
	for i := range 8 {
		id := fmt.Sprint(i)
		spaces[0].Members = append(spaces[0].Members, folderMember{DeviceID: id})
		online[id] = peerConnection{Connected: true}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	m.observeSpaceProgress(ctx, spaces, online)
	if peak.Load() != 3 || len(m.peerProgress) != 8 {
		t.Fatalf("peak %d, progress %d", peak.Load(), len(m.peerProgress))
	}
	for i, p := range spaces[0].Peers {
		if p.DeviceID != fmt.Sprint(i) || p.State != "valid" {
			t.Fatalf("wrong peer %d: %+v", i, p)
		}
	}
}
