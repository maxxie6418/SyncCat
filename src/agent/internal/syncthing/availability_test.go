package syncthing

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileVersionEvidence(t *testing.T) {
	name := "图 & #.jpg"
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	original := indexedFile{Type: "FILE_INFO_TYPE_FILE", Size: info.Size(), Modified: info.ModTime(), Version: []string{"A:1"}}
	for _, state := range []string{"matched", "different", "invalid", "scanning", "unknown"} {
		t.Run(state, func(t *testing.T) {
			local, global := original, original
			switch state {
			case "different":
				global.Version = []string{"A:2"}
			case "invalid":
				local.Ignored = true
			case "scanning":
				local.Size++
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/rest/db/file" || r.URL.Query().Get("file") != name || r.URL.Query().Get("folder") != "space" {
					t.Error("bad file scope")
				}
				if state == "unknown" {
					w.WriteHeader(503)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"local": local, "global": global, "availability": []map[string]any{
					{"id": "full", "fromTemporary": false}, {"id": "full", "fromTemporary": true}, {"id": "temp", "fromTemporary": true}, {"id": "missing"},
				}})
			}))
			defer server.Close()
			m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}}
			result := m.FileAvailability(t.Context(), "space", name, info)
			if result.State != state {
				t.Fatal(result)
			}
			if state == "matched" {
				if result.Devices["full"] != "available" || result.Devices["temp"] != "temporary" || len(result.Devices) != 2 {
					t.Fatal(result)
				}
			} else if len(result.Devices) != 0 {
				t.Fatal("unexpected device claim")
			}
		})
	}
}

func TestProgressStates(t *testing.T) {
	d := CompletionData{RemoteState: "valid", Completion: new(100.0)}
	if d.progressState() != "unknown" {
		t.Fatal("percent alone")
	}
	d.NeedItems = new(int64)
	d.NeedDeletes = new(int64(1))
	if d.progressState() != "pending" {
		t.Fatal("outstanding deletion")
	}
	d.RemoteState = "paused"
	if d.progressState() != "unknown" {
		t.Fatal("paused")
	}
}
