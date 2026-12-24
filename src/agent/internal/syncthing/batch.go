package syncthing

import (
	"context"
	"net/url"
	"time"
)

type CompletionData struct {
	RemoteState                                 string
	NeedItems, NeedDeletes, NeedBytes, Sequence *int64
	Completion                                  *float64
}

type ProgressEvent struct {
	CompletionData
	Space, Device, State string
	At                   time.Time
}

func (d CompletionData) progressState() string {
	if d.RemoteState != "valid" || d.NeedItems == nil || d.NeedDeletes == nil || *d.NeedItems < 0 || *d.NeedDeletes < 0 {
		return "unknown"
	}
	if *d.NeedItems > 0 || *d.NeedDeletes > 0 {
		return "pending"
	}
	return "checking"
}

// A queued zero event may belong to an earlier scan or connection.
func (api engineAPI) checkProgress(ctx context.Context, space, device string) ProgressEvent {
	e := ProgressEvent{Space: space, Device: device, At: time.Now(), State: "unknown"}
	links, err := api.connections(ctx)
	if err != nil {
		return e
	}
	if !links.Connections[device].Connected {
		e.State = "interrupted"
		return e
	}
	status := func() (int64, bool) {
		var s struct {
			State, Error, Invalid              string
			Errors, PullErrors, NeedTotalItems int64
			Sequence                           *int64
		}
		if api.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(space), nil, &s) != nil || s.State != "idle" || s.Sequence == nil || s.Error != "" || s.Invalid != "" || s.Errors != 0 || s.PullErrors != 0 || s.NeedTotalItems != 0 {
			return 0, false
		}
		return *s.Sequence, true
	}
	seq, ok := status()
	if !ok {
		return e
	}
	q := url.Values{"folder": {space}, "device": {device}}
	if api.rest(ctx, "GET", "db/completion?"+q.Encode(), nil, &e.CompletionData) != nil {
		return e
	}
	e.State = e.progressState()
	if e.State == "checking" && e.Sequence != nil && e.NeedBytes != nil && *e.NeedBytes == 0 && e.Completion != nil && *e.Completion == 100 {
		if now, ok := status(); ok && now == seq {
			e.State = "complete"
		}
	}
	e.At = time.Now()
	return e
}
