//go:build linux

package main

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"synccat/agent/internal/webadmin"
)

// A disabled Web configuration intentionally keeps the original sync-only
// behavior. Once configured, each service survives a failed HTTP listener.
type backgroundState struct {
	web, activity, observation, scheduler atomic.Bool
	observeEnabled                        bool
}

type backgroundStatus struct {
	Web         string                 `json:"web"`
	Activity    string                 `json:"activity"`
	Observation string                 `json:"observation"`
	Scheduler   string                 `json:"scheduler"`
	Backup      *webadmin.BackupHealth `json:"backup,omitempty"`
}

func (s *backgroundState) start(ctx context.Context, console *webadmin.Console, group *sync.WaitGroup) {
	if console == nil {
		return
	}
	start := func(alive *atomic.Bool, run func()) {
		alive.Store(true)
		group.Go(func() {
			defer alive.Store(false)
			run()
		})
	}
	if console.Activity != nil {
		start(&s.activity, func() { console.RecordActivity(ctx) })
	}
	s.observeEnabled = !console.Observation.Status(time.Now()).Disabled
	if s.observeEnabled {
		start(&s.observation, func() { recordObservation(ctx, console) })
	}
	if console.Backups != nil {
		start(&s.scheduler, console.Backups.Schedule)
	}
}

func (s *backgroundState) status(console *webadmin.Console) backgroundStatus {
	state := backgroundStatus{Web: "disabled", Activity: "disabled", Observation: "disabled", Scheduler: "disabled"}
	if console == nil {
		return state
	}
	live := func(alive *atomic.Bool, otherwise string) string {
		if alive.Load() {
			return "running"
		}
		return otherwise
	}
	state.Web = live(&s.web, "unavailable")
	state.Activity = live(&s.activity, "unavailable")
	if s.observeEnabled {
		state.Observation = live(&s.observation, "stopped")
	}
	if console.Backups == nil {
		state.Scheduler = "configuration_error"
	} else {
		state.Scheduler = live(&s.scheduler, "stopped")
		health := console.Backups.Health()
		state.Backup = &health
	}
	return state
}
