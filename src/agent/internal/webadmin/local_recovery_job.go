package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"
)

// Only the serialized sidecar loop mutates the job map. A worker publishes
// its fields once by closing done. Disk walks and file hashing run off-gate.
type recoveryJob struct {
	done    chan struct{}
	cancel  context.CancelFunc
	reply   json.RawMessage
	err     error
	ended   time.Time
	writing bool
}

func (c *Console) lockRecoveryEngine(ctx context.Context) (func(), error) {
	if c.recoveryGate == nil {
		return func() {}, nil
	}
	select {
	case c.recoveryGate <- struct{}{}:
		return func() { <-c.recoveryGate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Console) Recovering() bool {
	for key, job := range c.recovery {
		select {
		case <-job.done:
			if time.Since(job.ended) > time.Minute {
				delete(c.recovery, key)
			}
		default:
			return true
		}
	}
	return false
}

func (c *Console) CloseRecovery() {
	for _, job := range c.recovery {
		job.cancel()
	}
	for _, job := range c.recovery {
		<-job.done
	}
}

func (c *Console) queueRecovery(ctx context.Context, root *os.Root, req LocalRecoveryRequest) (any, error) {
	if c.recovery == nil {
		c.recovery = make(map[string]*recoveryJob)
	}
	writing := req.Action == "restore" || req.Action == "resolve"
	for key, j := range c.recovery {
		select {
		case <-j.done:
			if time.Since(j.ended) > time.Minute {
				delete(c.recovery, key)
			}
		default:
			if writing && j.writing {
				root.Close()
				return nil, errors.New("另一项恢复操作尚未完成。")
			}
		}
	}
	if len(c.recovery) >= 12 {
		root.Close()
		return nil, errors.New("正在处理其他恢复请求，请稍后重试。")
	}
	key := randomName()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	job := &recoveryJob{done: make(chan struct{}), cancel: cancel, writing: writing}
	c.recovery[key] = job
	worker := &Console{Activity: c.Activity, Manager: c.Manager, State: c.State, recoveryGate: c.Gate}
	go func() {
		defer close(job.done)
		defer cancel()
		defer root.Close()
		data, err := worker.localRecoveryAt(ctx, root, req)
		if err == nil {
			var raw []byte
			raw, err = json.Marshal(data)
			if err == nil && len(raw) > 7<<20 {
				err = errors.New("本机版本清单超过单次读取上限，请缩小查询范围。")
			}
			if err == nil {
				job.reply = raw
			}
		}
		job.err, job.ended = err, time.Now()
	}()
	return map[string]string{"pending": key}, nil
}

func (c *Console) recoveryPoll(key string) (any, error) {
	j := c.recovery[key]
	if j == nil {
		return nil, errors.New("本次读取已过期，请重新核对。")
	}
	select {
	case <-j.done:
		delete(c.recovery, key)
		return j.reply, j.err
	default:
		return map[string]string{"pending": key}, nil
	}
}
