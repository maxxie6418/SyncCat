package shareinvite

import (
	"context"
	"errors"
	"sync"
	"time"
)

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
	inspect   bool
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
		return nil, errors.New("邀请处理繁忙，请稍后重试。")
	}
	if a.running == nil {
		a.running = make(map[string]*asyncInvite)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	task := &asyncInvite{PendingID: randomID(), inspect: inspect, cancel: cancel, done: make(chan struct{})}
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
		if task.err != nil && ctx.Err() != nil {
			task.err = errNetwork
		}
	}()
	return task, nil
}

func (a *asyncInvites) poll(id string) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	task := a.running[id]
	if task == nil {
		return nil, errors.New("本次等待已结束，请重新查看邀请。")
	}
	select {
	case <-task.done:
		delete(a.running, id)
		task.timer.Stop()
		return task.value, task.err
	default:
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
	if task := a.running[id]; task != nil && task.inspect {
		delete(a.running, id)
		task.cancel()
		task.timer.Stop()
	}
}
