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
	current := m.readProgress(t.Context(), key, online)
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
	m.queueScan("folder")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("scan did not start")
	}
	job := m.scans["folder"]
	m.queueScan("folder")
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
