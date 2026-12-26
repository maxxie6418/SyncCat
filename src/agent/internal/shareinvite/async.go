package shareinvite

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var errInspectTimeout = errors.New("核验超时，请确认发送方在线后重试。")

type inspectProgressKey struct{}
type inspectProgress struct {
	deadline  time.Time
	verifying atomic.Bool
}

func (p *inspectProgress) timeout() error {
	stage := "connect"
	if p.verifying.Load() {
		stage = "verify"
	}
	return failed(errInspectTimeout, channelST, stage, "timeout")
}

// The desktop command pipe is serial and the web listener has a short write
// deadline. Discovery may take longer. Only local, authenticated callers can
// start an operation or collect its result. Polling never resubmits a PIN.
type asyncInvites struct {
	mu      sync.Mutex
	running map[string]*asyncInvite
	closed  bool
	wg      sync.WaitGroup
}

type asyncInvite struct {
	PendingID string `json:"pendingId"`
	Phase     string `json:"phase,omitempty"`
	progress  *inspectProgress
	cancel    context.CancelFunc
	timer     *time.Timer
	done      chan struct{}
	value     any
	err       error
}

func (a *asyncInvites) start(inspect bool, work func(context.Context) (any, error)) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || len(a.running) >= 16 {
		return nil, failed(errors.New("邀请处理繁忙，请稍后重试。"), channelST, "connect", "busy")
	}
	if a.running == nil {
		a.running = make(map[string]*asyncInvite)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	task := &asyncInvite{PendingID: randomID(), cancel: cancel, done: make(chan struct{})}
	if inspect {
		task.Phase = "connecting"
		deadline, _ := ctx.Deadline()
		task.progress = &inspectProgress{deadline: deadline}
		ctx = context.WithValue(ctx, inspectProgressKey{}, task.progress)
	}
	a.running[task.PendingID] = task
	task.timer = time.AfterFunc(2*time.Minute, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.running, task.PendingID)
	})
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		defer close(task.done)
		task.value, task.err = work(ctx)
		if inspect && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			task.value, task.err = nil, task.progress.timeout()
		} else if task.err != nil && ctx.Err() != nil {
			stage := "connect"
			if d := FailureDetails(task.err); d != nil {
				stage = d.Stage
			}
			task.err = failed(errNetwork, channelST, stage, networkReason(ctx.Err()))
		}
	}()
	return task, nil
}

func (a *asyncInvites) poll(id string) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	task := a.running[id]
	if task == nil {
		return nil, failed(errors.New("本次等待已结束，请重新查看邀请。"), channelST, "verify", "ended")
	}
	select {
	case <-task.done:
		delete(a.running, id)
		task.timer.Stop()
		return task.value, task.err
	default:
		if p := task.progress; p != nil {
			// Retraction can outlive the deadline. Do not prolong the user's
			// wait while the worker cleans up the isolated engine.
			if !time.Now().Before(p.deadline) {
				delete(a.running, id)
				task.cancel()
				task.timer.Stop()
				return nil, p.timeout()
			}
			if p.verifying.Load() {
				// Never mutate fields already handed to a JSON encoder.
				return &asyncInvite{PendingID: id, Phase: "verifying", done: task.done}, nil
			}
		}
		return task, nil
	}
}

func (a *asyncInvites) close() {
	a.mu.Lock()
	a.closed = true
	for _, task := range a.running {
		task.timer.Stop()
		task.cancel()
	}
	a.running = nil
	a.mu.Unlock()
	a.wg.Wait()
}

func (a *asyncInvites) cancelInspect(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if task := a.running[id]; task != nil && task.progress != nil {
		delete(a.running, id)
		task.cancel()
		task.timer.Stop()
	}
}
