package shareinvite

import (
	"context"
	"testing"
	"time"
)

func TestCancelOnlyUnfinishedPreview(t *testing.T) {
	var jobs asyncInvites
	defer jobs.close()
	wait := func(ctx context.Context) (any, error) { <-ctx.Done(); return nil, ctx.Err() }
	preview, err := jobs.start(true, wait)
	if err != nil {
		t.Fatal(err)
	}
	p := preview.(*asyncInvite)
	jobs.cancelInspect(p.PendingID)
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
		t.Fatal("preview not cancelled")
	}
	if _, err = jobs.poll(p.PendingID); err == nil {
		t.Fatal("cancelled result still visible")
	}
	release := make(chan struct{})
	join, err := jobs.start(false, func(ctx context.Context) (any, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return "folder", nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	j := join.(*asyncInvite)
	jobs.cancelInspect(j.PendingID)
	if got, err := jobs.poll(j.PendingID); err != nil || got != j {
		t.Fatal("preview cancellation affected a join")
	}
	close(release)
	<-j.done
	if result, err := jobs.poll(j.PendingID); err != nil || result != "folder" {
		t.Fatal("lost join result")
	}
	if _, err := jobs.poll(j.PendingID); err == nil {
		t.Fatal("consumed result returned twice")
	}
}
