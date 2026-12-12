//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"synccat/agent/internal/observe"
	"synccat/agent/internal/webadmin"
)

func TestBackgroundIndependentOfWebListener(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	state := t.TempDir()
	c := &webadmin.Console{State: state, Gate: make(chan struct{}, 1), Observation: observe.New(state, false)}
	defer c.Observation.Close()
	// Block manager access as if a command were active. The individual workers
	// must still start and local health must not depend on that command.
	c.Gate <- struct{}{}
	var err error
	c.Activity, err = webadmin.OpenActivity(state)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Activity.Close()
	c.Backups, err = webadmin.NewBackups(ctx, c, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Backups.Close()
	t.Setenv("SYNCCAT_ACTIVATION_CODE", "123456")
	t.Setenv("SYNCCAT_WEB_ORIGIN", "")
	if err := os.WriteFile(filepath.Join(state, "web.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var components backgroundState
	if server, err := components.startWeb(ctx, listener.Addr().String(), state, c); err == nil || server != nil || !strings.Contains(err.Error(), "端口") {
		t.Fatalf("expected listener conflict: %v", err)
	}
	var group sync.WaitGroup
	components.start(ctx, c, &group)
	defer func() { stop(); group.Wait() }()
	health := func() any { return components.status(c) }
	control := newControlHandler(nil, "", 0, c.Gate, nil, health)
	w := httptest.NewRecorder()
	control.ServeHTTP(w, httptest.NewRequest("POST", "/control", strings.NewReader(`["health-detail"]`)))
	var got struct {
		Result backgroundStatus `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	s := got.Result
	if s.Web != "unavailable" || s.Activity != "running" || s.Observation != "running" || s.Scheduler != "running" || s.Backup == nil {
		t.Fatalf("web failure affected background jobs: %+v", s)
	}
	if strings.Contains(w.Body.String(), state) || strings.Contains(w.Body.String(), "123456") {
		t.Fatal("health exposed private state")
	}
	stop()
	group.Wait()
	if s := components.status(c); s.Scheduler != "stopped" || s.Observation != "stopped" {
		t.Fatal("reported stopped workers as live")
	}
}

func TestBackgroundDisabledOrInvalidBackupConfiguration(t *testing.T) {
	var components backgroundState
	var group sync.WaitGroup
	components.start(t.Context(), nil, &group)
	if s := components.status(nil); s.Web != "disabled" || s.Activity != "disabled" || s.Scheduler != "disabled" || s.Observation != "disabled" {
		t.Fatal("unexpected background work with Web disabled")
	}
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "web-backups.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &webadmin.Console{State: state, Observation: observe.New(state, true)}
	defer c.Observation.Close()
	var err error
	c.Backups, err = webadmin.NewBackups(t.Context(), c, t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatal("invalid backup configuration accepted")
	}
	components.start(t.Context(), c, &group)
	if s := components.status(c); s.Scheduler != "configuration_error" || s.Backup != nil || s.Observation != "disabled" || s.Activity != "unavailable" {
		t.Fatalf("configuration failure misreported: %+v", s)
	}
}
