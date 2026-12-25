package syncthing

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/observe"
)

func TestTrayIndicator(t *testing.T) {
	var monitor trayMonitor
	if got := monitor.update(observe.Reading{Waiting: true}); got != "waiting" {
		t.Fatalf("offline peers: %s", got)
	}
	generation := time.Now()
	connected := true
	check := func(in, out int64, want string) {
		t.Helper()
		r := observe.Reading{Engine: generation, Totals: map[string]observe.Counters{"peer": {In: in, Out: out}}}
		if connected {
			r.Links = []observe.Link{{Device: "peer"}}
		}
		if got := monitor.update(r); got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
	check(5000, 3000, "idle")
	check(5100, 3100, "idle")
	check(8000, 3100, "download")
	check(8000, 6000, "upload")
	check(8000, 6000, "idle")
	check(10000, 8000, "active")
	check(12000, 1008000, "upload")
	check(1012000, 1010000, "download")
	monitor.paused = true
	check(10000, 10000, "idle")
	monitor.issue = true
	check(20000, 20000, "issue")
	monitor.paused, monitor.issue = false, false
	connected = false
	check(20000, 20000, "idle")
	connected = true
	check(40000, 40000, "idle")
	check(0, 0, "idle")
	generation = generation.Add(time.Minute)
	check(50000, 50000, "idle")
	fail := observe.Source{Read: func(context.Context) (observe.Reading, error) { return observe.Reading{}, context.DeadlineExceeded }}
	for _, want := range []string{"unknown", "unknown", "error"} {
		if got := monitor.sample(t.Context(), engineAPI{}, fail); got != want {
			t.Fatalf("engine failure got %s want %s", got, want)
		}
	}
	check(60000, 60000, "idle")
}

func TestTrayDirectionsAcrossPeers(t *testing.T) {
	var monitor trayMonitor
	generation := time.Now()
	sample := func(sent, received int64) string {
		return monitor.update(observe.Reading{
			Engine: generation,
			Links:  []observe.Link{{Device: "A"}, {Device: "B"}},
			Totals: map[string]observe.Counters{"A": {Out: sent}, "B": {In: received}},
		})
	}
	if sample(0, 0) != "idle" || sample(1<<24, 2048) != "active" {
		t.Fatal("traffic on separate peers must not mask either direction")
	}
	if sample(0, 4096) != "download" {
		t.Fatal("a counter reset must not mask traffic on another peer")
	}
}

func TestTrayFolderRecovery(t *testing.T) {
	var monitor trayMonitor
	engine := time.Now()
	source := observe.Source{Read: func(context.Context) (observe.Reading, error) {
		return observe.Reading{Engine: engine}, nil
	}}
	for _, test := range []struct {
		paused       bool
		status, want string
	}{
		{false, `{"state":"error"}`, "issue"},
		{false, `{"state":"idle","errors":1}`, "issue"},
		{true, "", "idle"},
		{false, `{"state":"idle","watchError":"failed"}`, "issue"},
		{false, `{"state":"idle"}`, "idle"},
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/rest/config/folders":
				fmt.Fprintf(w, `[{"id":"space","paused":%t}]`, test.paused)
			case "/rest/db/status":
				if test.paused {
					t.Error("probed paused folder")
				}
				fmt.Fprint(w, test.status)
			default:
				t.Errorf("unexpected tray request: %s", r.URL)
			}
		}))
		api := engineAPI{address: strings.TrimPrefix(server.URL, "https://"), client: server.Client()}
		monitor.checked = time.Time{}
		got := monitor.sample(t.Context(), api, source)
		server.Close()
		if got != test.want {
			t.Fatalf("folder state %s: got %s want %s", test.status, got, test.want)
		}
	}
}
