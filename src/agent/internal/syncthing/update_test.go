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
)

func TestPrepareUpdateWaitsForScanningAndOutboundWork(t *testing.T) {
	var state atomic.Int32
	done := make(chan struct{})
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/rest/system/status":
			fmt.Fprint(w, `{"myID":"local"}`)
		case "/rest/config/folders":
			fmt.Fprint(w, `[{"id":"space","devices":[{"deviceId":"remote"}]}]`)
		case "/rest/system/connections":
			fmt.Fprint(w, `{"connections":{"remote":{"connected":true}}}`)
		case "/rest/db/status":
			if state.Load() == 0 {
				fmt.Fprint(w, `{"state":"scanning"}`)
			} else {
				fmt.Fprint(w, `{"state":"idle"}`)
			}
		case "/rest/db/completion":
			fmt.Fprintf(w, `{"remoteState":"valid","needItems":0,"needDeletes":%d}`, 2-state.Load())
		case "/rest/system/shutdown":
			close(done)
		default:
			http.NotFound(w, req)
		}
	}))
	defer api.Close()
	manager := &Manager{
		engineAPI: engineAPI{address: strings.TrimPrefix(api.URL, "https://"), client: api.Client()},
		cmd:       &exec.Cmd{}, done: done, device: "local", verified: true,
	}
	for _, phase := range []int32{0, 1, 2} {
		state.Store(phase)
		ready, err := manager.PrepareUpdate(context.Background())
		if err != nil || ready != (phase == 2) {
			t.Fatalf("phase %d: ready=%v, error=%v", phase, ready, err)
		}
	}
	if manager.cmd != nil {
		t.Fatal("update gate accepted without stopping the engine")
	}
}
