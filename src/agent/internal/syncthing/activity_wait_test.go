package syncthing

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestActivitySkipsInterruptedPullsWithoutLosingLaterEvents(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/events" || r.URL.Query().Get("since") != "20" {
			t.Errorf("unexpected activity request: %s", r.URL)
		}
		fmt.Fprint(w, `[
			{"id":21,"type":"LocalChangeDetected","data":{"type":"file","folder":"s","path":"edit.txt","action":"modified"}},
			{"id":22,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"resume.bin","error":"pull: connection closed"}},
			{"id":23,"time":"2026-12-26T12:00:00Z","type":"DeviceDisconnected","data":{"id":"PEER"}},
			{"id":24,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"later.bin","error":"pull: no connected device has the required version of this file"}},
			{"id":25,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"protected.txt","error":"permission denied"}},
			{"id":26,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"full.bin","error":"pull: no space left on device"}},
			{"id":27,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"resume.bin","error":null}},
			{"id":28,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"another.txt","error":""}},
			{"id":29,"type":"ItemFinished","data":{"type":"file","folder":"s","item":"stopped.bin","error":"folder stopped: context canceled"}}
		]`)
	}))
	defer server.Close()
	api := engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}
	_, cursor, batch, err := api.activity(t.Context(), 7, 7, 20, "LOCAL", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cursor != 29 || batch.Gap || len(batch.Progress) != 1 || batch.Progress[0].Device != "PEER" || batch.Progress[0].State != "interrupted" {
		t.Fatalf("lost cursor or device interruption: cursor=%d gap=%t progress=%+v", cursor, batch.Gap, batch.Progress)
	}
	want := []FileEvent{
		{Local: true, ID: 21, Space: "s", Path: "edit.txt", Action: "modified", Device: "LOCAL"},
		{ID: 25, Space: "s", Path: "protected.txt", Action: "failed", Device: "LOCAL"},
		{ID: 26, Space: "s", Path: "full.bin", Action: "failed", Device: "LOCAL"},
		{ID: 27, Space: "s", Path: "resume.bin", Action: "applied", Device: "LOCAL"},
		{ID: 28, Space: "s", Path: "another.txt", Action: "applied", Device: "LOCAL"},
	}
	if !slices.Equal(batch.Files, want) {
		t.Fatalf("file activity = %+v, want %+v", batch.Files, want)
	}
}
