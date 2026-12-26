package syncthing

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const sourceWaiting = "source-waiting"

// Syncthing v2.1.7 includes missing sources in db/status.errors. ItemFinished
// uses the inner error, while folder/errors adds syncing and finishing context.
// Match only engine messages, never a substring of a local path or an I/O error.
func waitingForSource(reason string) bool {
	reason = strings.TrimPrefix(reason, "syncing: ")
	reason = strings.TrimPrefix(reason, "finishing: ")
	switch reason {
	case "folder stopped: context canceled", "folder stopped: context deadline exceeded",
		"pull: context canceled", "pull: context deadline exceeded":
		return true
	}
	reason = strings.TrimPrefix(reason, "pull: ")
	switch reason {
	case "no connected device has the required version of this file",
		"peers who had this file went away, or the file has changed while syncing. will retry later",
		"connection closed":
		return true
	}
	id, ok := strings.CutPrefix(reason, "requestGlobal: no connection to device: ")
	if !ok || len(id) != 7 {
		return false
	}
	for _, c := range id {
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

// Bound background work to one request per affected space. Decode reasons
// only; neither the workspace snapshot nor the tray needs the file names.
// A changed count, truncated response or timeout cannot prove a file failure.
func (api engineAPI) classifyErrors(ctx context.Context, f *Space, total int) (waiting bool) {
	f.ErrorCount, f.ErrorsPending = 0, false
	if total <= 0 {
		return false
	}
	if f.Mode == "sendonly" || f.needItems == 0 && len(f.Members) <= 1 {
		// No incoming work or remote members: only local errors are possible.
		f.ErrorCount = total
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	const limit = 4096
	args := url.Values{"folder": {f.ID}, "perpage": {strconv.Itoa(min(total, limit) + 1)}, "page": {"1"}}
	var result struct{ Errors []struct{ Error string } }
	if err := api.rest(ctx, "GET", "folder/errors?"+args.Encode(), nil, &result); err != nil {
		f.ErrorsPending = true
		return false
	}
	f.ErrorsPending = len(result.Errors) != total || total > limit
	for _, entry := range result.Errors {
		switch {
		case waitingForSource(entry.Error):
			waiting = true
		case strings.TrimSpace(entry.Error) == "":
			f.ErrorsPending = true
		default:
			f.ErrorCount++
		}
	}
	return waiting
}

// Before the first pull the engine may report pending files but no error yet.
// Only this folder's remote members can be potential sources. A connected
// device in another space cannot supply these files.
func (s *Space) checkSources(local string, connections map[string]peerConnection) {
	if s.Paused || s.Issue != "" || s.Mode == "sendonly" || !s.needFiles || connections == nil || local == "" {
		return
	}
	switch s.State {
	case "idle", "sync-waiting", "sync-preparing", "syncing":
	default:
		return
	}
	shared := false
	for _, member := range s.Members {
		if member.DeviceID == local {
			continue
		}
		shared = true
		if connections[member.DeviceID].Connected {
			return
		}
	}
	if shared {
		s.State = sourceWaiting
	}
}
