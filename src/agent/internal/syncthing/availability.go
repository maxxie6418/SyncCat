package syncthing

import (
	"context"
	"net/url"
	"os"
	"slices"
	"time"
)

type FileAvailability struct {
	At      int64             `json:"at"`
	State   string            `json:"state"`
	Devices map[string]string `json:"devices,omitempty"`
}

type indexedFile struct {
	Type                                  string
	Version                               []string
	Modified                              time.Time
	Size                                  int64
	Invalid, Ignored, Deleted, MustRescan bool
}

func (f indexedFile) usable() bool {
	return f.Type == "FILE_INFO_TYPE_FILE" && !f.Invalid && !f.Ignored && !f.Deleted && !f.MustRescan && len(f.Version) > 0
}

// Called under the existing console/sidecar manager gate for one authorized file.
func (m *Manager) FileAvailability(ctx context.Context, space, name string, info os.FileInfo) FileAvailability {
	result := FileAvailability{At: time.Now().UnixMilli(), State: "unknown"}
	var data struct {
		Local, Global indexedFile
		Availability  []struct {
			ID            string
			FromTemporary *bool
		}
	}
	q := url.Values{"folder": {space}, "file": {name}}
	if m.client == nil || m.rest(ctx, "GET", "db/file?"+q.Encode(), nil, &data) != nil {
		return result
	}
	if !data.Local.usable() || !data.Global.usable() {
		result.State = "invalid"
		return result
	}
	if data.Local.Size != info.Size() || !data.Local.Modified.Equal(info.ModTime()) {
		result.State = "scanning"
		return result
	}
	if !slices.Equal(data.Local.Version, data.Global.Version) {
		result.State = "different"
		return result
	}
	result.State = "matched"
	result.Devices = make(map[string]string)
	for _, a := range data.Availability {
		if a.ID == "" || a.FromTemporary == nil || result.Devices[a.ID] == "available" {
			continue
		}
		if *a.FromTemporary {
			result.Devices[a.ID] = "temporary"
		} else {
			result.Devices[a.ID] = "available"
		}
	}
	return result
}
