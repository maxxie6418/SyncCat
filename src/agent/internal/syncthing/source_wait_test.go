package syncthing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/observe"
)

const noSource = "syncing: no connected device has the required version of this file"

func TestWaitingForSource(t *testing.T) {
	for _, reason := range []string{
		noSource, "syncing: finishing: pull: connection closed",
		"pull: requestGlobal: no connection to device: ABCD234",
		"pull: peers who had this file went away, or the file has changed while syncing. will retry later",
		"folder stopped: context canceled", "pull: context deadline exceeded",
	} {
		if !waitingForSource(reason) {
			t.Errorf("missed interrupted pull %q", reason)
		}
	}
	for _, reason := range []string{
		"", "context canceled", "scanning: connection closed", "syncing: finishing: pull: hash mismatch",
		"open /path/connection closed: permission denied", "pull: no space left on device",
		"pull: requestGlobal: no connection to device: ABCD234: access denied",
	} {
		if waitingForSource(reason) {
			t.Errorf("misclassified %q", reason)
		}
	}
}

func TestSourceWaitClassification(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		reasons      []string
		state, issue string
		errors       int
		pending      bool
	}{
		{"offline", `"state":"idle","errors":1`, []string{noSource}, sourceWaiting, "", 0, false},
		{"active", `"state":"syncing","errors":1`, []string{noSource}, "syncing", "", 0, false},
		{"mixed", `"state":"idle","errors":3`, []string{noSource, "permission denied", "no space left on device"}, "error", "2 项", 2, false},
		{"marker", `"state":"error","error":"folder marker missing","errors":1`, []string{noSource}, "error", "标记缺失", 0, false},
		{"watch", `"state":"idle","watchError":"private","errors":1`, []string{noSource}, "error", "监听异常", 0, false},
		{"unavailable", `"state":"idle","errors":1`, nil, "sync-waiting", "", 0, true},
		{"missing reason", `"state":"idle","errors":1`, []string{""}, "sync-waiting", "", 0, true},
		{"changed", `"state":"idle","errors":2`, []string{noSource}, sourceWaiting, "", 0, true},
		{"partial", `"state":"idle","errors":2`, []string{"locked"}, "error", "已确认", 1, true},
		{"healthy", `"state":"idle","errors":0`, nil, "idle", "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/db/status":
					fmt.Fprintf(w, `{%s,"needFiles":1,"needTotalItems":1}`, tc.status)
				case "/rest/folder/errors":
					if tc.name == "healthy" || r.URL.Query().Get("folder") != "f" {
						t.Errorf("unexpected query %s", r.URL)
					}
					if tc.reasons == nil {
						w.WriteHeader(503)
						return
					}
					var rows []map[string]string
					for _, reason := range tc.reasons {
						rows = append(rows, map[string]string{"path": "private", "error": reason})
					}
					json.NewEncoder(w).Encode(map[string]any{"errors": rows})
				default:
					t.Errorf("unexpected request %s", r.URL)
				}
			}))
			defer server.Close()
			api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
			f := Space{ID: "f", Mode: "receiveonly"}
			api.readFolderStatus(t.Context(), &f)
			if f.State != tc.state || !f.needFiles || f.ErrorCount != tc.errors || f.ErrorsPending != tc.pending ||
				!strings.Contains(f.Issue, tc.issue) || tc.issue == "" && f.Issue != "" || strings.Contains(f.Issue, "private") {
				t.Fatalf("unexpected file status %+v", f)
			}
		})
	}
}

func TestFileErrorPageExcludesInterruptedPulls(t *testing.T) {
	type row struct{ Path, Error string }
	var rows []row
	for range 600 {
		rows = append(rows, row{"waiting.bin", noSource})
	}
	rows = append(rows, row{"blank", ""}, row{".hidden/name", "disk full"})
	for n := 0; n <= nativePageSize; n++ {
		rows = append(rows, row{fmt.Sprintf("%d.txt", n), "open private: permission denied"})
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("perpage"))
		if r.URL.Path != "/rest/folder/errors" || q.Get("folder") != "f" || n < 1 || size < 1 {
			t.Errorf("unexpected query %s", r.URL)
			w.WriteHeader(400)
			return
		}
		start, end := min(len(rows), (n-1)*size), min(len(rows), n*size)
		json.NewEncoder(w).Encode(map[string]any{"errors": rows[start:end]})
	}))
	defer server.Close()
	api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
	for n, count := range []int{nativePageSize, 1, 0} {
		page, err := api.nativePage(t.Context(), Space{ID: "f"}, NativeRequest{Kind: "errors", Page: n})
		if err != nil || len(page.Items) != count || page.More != (n == 0) || !page.Filtered {
			t.Fatalf("page %d got %d errors, more %t, filtered %t, err %v", n, len(page.Items), page.More, page.Filtered, err)
		}
		for i, item := range page.Items {
			if item.Path != fmt.Sprintf("%d.txt", n*nativePageSize+i) || !strings.HasPrefix(item.Detail, "权限不足") {
				t.Fatalf("bad page entry %+v", item)
			}
		}
	}
}

func TestSourceWaitUsesOnlyRelevantConnections(t *testing.T) {
	space := Space{ID: "f", State: "syncing", needFiles: true, Members: []folderMember{{DeviceID: "local"}, {DeviceID: "peer"}}}
	connections := map[string]peerConnection{"unrelated": {Connected: true}, "local": {Connected: true}}
	for _, s := range []Space{
		{State: "idle"}, {State: "scanning", needFiles: true}, {State: "idle", Paused: true, needFiles: true},
		{State: "error", Issue: "disk", needFiles: true}, {State: "idle", Mode: "sendonly", needFiles: true},
	} {
		s.Members = space.Members
		s.checkSources("local", connections)
		if s.State == sourceWaiting {
			t.Fatalf("should not override %+v", s)
		}
	}
	space.checkSources("local", nil)
	if space.State != "syncing" {
		t.Fatal("missing connection snapshot treated as disconnected")
	}
	need := neededFiles{Progress: []neededFile{{Name: "a"}}, Queued: []neededFile{{Name: "b"}}}
	waiting := space
	waiting.checkSources("local", connections)
	tasks := need.receiveTasks(waiting, true)
	if waiting.State != sourceWaiting || len(tasks) != 2 || tasks[0].State != sourceWaiting || tasks[1].Reason != "awaiting-device" {
		t.Fatalf("stale transfer after disconnect: %+v", tasks)
	}
	connections["peer"] = peerConnection{Connected: true}
	space.checkSources("local", connections)
	if space.State != "syncing" || need.receiveTasks(space, true)[0].State != "syncing" {
		t.Fatal("online source did not restore normal progress")
	}
}

func TestTraySourceWaitingResetsAfterRestart(t *testing.T) {
	monitor := trayMonitor{local: "self", issue: true, checked: time.Now()}
	generation := time.Now()
	links := []observe.Link{{Device: "unrelated"}}
	source := observe.Source{Read: func(context.Context) (observe.Reading, error) {
		return observe.Reading{Engine: generation, Links: links}, nil
	}}
	for _, tc := range []struct {
		errors    int
		connected bool
		want      string
	}{
		{0, false, "waiting"}, // Pending files before the first pull.
		{1, false, "waiting"},
		{0, true, "idle"},
	} {
		generation = generation.Add(time.Second)
		if tc.connected {
			links = append(links, observe.Link{Device: "peer"})
		}
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/rest/config/folders":
				fmt.Fprint(w, `[{"id":"f","devices":[{"deviceID":"self"},{"deviceID":"peer"}]}]`)
			case "/rest/db/status":
				fmt.Fprintf(w, `{"state":"idle","errors":%d,"needTotalItems":1,"needFiles":1}`, tc.errors)
			case "/rest/folder/errors":
				fmt.Fprintf(w, `{"errors":[{"error":%q}]}`, noSource)
			default:
				t.Errorf("unexpected request %s", r.URL)
			}
		}))
		api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
		got := monitor.sample(t.Context(), api, source)
		server.Close()
		if got != tc.want {
			t.Fatalf("tray with errors=%d connected=%t: got %s, want %s", tc.errors, tc.connected, got, tc.want)
		}
	}
}
