package shareinvite

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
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
	if raw, err := json.Marshal(j); err != nil || string(raw) != `{"pendingId":"`+j.PendingID+`"}` {
		t.Fatal("join should not report inspection phases")
	}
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

func TestInspectProgressSnapshots(t *testing.T) {
	var jobs asyncInvites
	defer jobs.close()
	ready := make(chan *inspectProgress, 1)
	first, err := jobs.start(true, func(ctx context.Context) (any, error) {
		ready <- ctx.Value(inspectProgressKey{}).(*inspectProgress)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	p := <-ready
	id := first.(*asyncInvite).PendingID
	poll := func() any {
		t.Helper()
		result, err := jobs.poll(id)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	check := func(result any, phase string) {
		t.Helper()
		raw, err := json.Marshal(result)
		if err != nil || string(raw) != `{"pendingId":"`+id+`","phase":"`+phase+`"}` {
			t.Fatalf("unexpected pending response: %s, %v", raw, err)
		}
	}
	p.verifying.Store(true)
	connected := poll()
	p.verifying.Store(false)
	check(first, "connecting")
	check(connected, "verifying")
	check(poll(), "connecting")
	jobs.close()
	if _, err = jobs.poll(id); err == nil {
		t.Fatal("closed task returned progress")
	}
}

func TestInspectDeadlineIncludesCleanup(t *testing.T) {
	for _, delay := range []time.Duration{0, 3 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var jobs asyncInvites
				defer jobs.close()
				result, err := jobs.start(true, func(ctx context.Context) (any, error) {
					ctx.Value(inspectProgressKey{}).(*inspectProgress).verifying.Store(delay != 0)
					<-ctx.Done()
					time.Sleep(delay)
					return nil, ctx.Err()
				})
				if err != nil {
					t.Fatal(err)
				}
				id := result.(*asyncInvite).PendingID
				time.Sleep(89 * time.Second)
				phase, stage := "connecting", "connect"
				if delay != 0 {
					phase, stage = "verifying", "verify"
				}
				if p, err := jobs.poll(id); err != nil || p.(*asyncInvite).Phase != phase {
					t.Fatal("preview timed out early")
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if p, err := jobs.poll(id); p != nil || !errors.Is(err, errInspectTimeout) {
					t.Fatalf("did not end after 90 seconds: %v, %v", p, err)
				} else {
					expectFailure(t, err, stage, "timeout", channelST)
				}
				time.Sleep(delay + time.Second)
				if _, err := jobs.poll(id); err == nil || errors.Is(err, errInspectTimeout) {
					t.Fatal("expired result returned twice")
				}
			})
		})
	}
}
