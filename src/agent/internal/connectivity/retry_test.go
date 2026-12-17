package connectivity

import (
	"context"
	"errors"
	"testing"
)

type retryFixture struct {
	calls      []bool
	cancel     context.CancelFunc
	failResume bool
}

func (f *retryFixture) WritePeerRouting(ctx context.Context, id string, addresses []string, pause *bool) error {
	if ctx.Err() != nil || id != "peer" || addresses != nil || pause == nil {
		return errors.New("unexpected change")
	}
	f.calls = append(f.calls, *pause)
	if *pause && f.cancel != nil {
		f.cancel()
		return context.Canceled
	}
	if !*pause && f.failResume {
		return errors.New("offline")
	}
	return nil
}

func TestRetryDisconnected(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := &retryFixture{cancel: cancel}
	if retryDisconnected(ctx, f, "peer") == nil || len(f.calls) != 2 || !f.calls[0] || f.calls[1] {
		t.Fatal("lost pause response must still restore device")
	}
	if retryDisconnected(ctx, f, "peer") == nil || len(f.calls) != 2 {
		t.Fatal("cancelled retry wrote configuration")
	}
	f = &retryFixture{failResume: true}
	if retryDisconnected(t.Context(), f, "peer") == nil || len(f.calls) != 3 {
		t.Fatal("resume failure ignored")
	}
	f = &retryFixture{}
	if retryDisconnected(t.Context(), f, "peer") != nil || len(f.calls) != 2 || !f.calls[0] || f.calls[1] {
		t.Fatal("retry did not resume")
	}
}
