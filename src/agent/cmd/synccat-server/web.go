//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/observe"
	"synccat/agent/internal/webadmin"
)

func printActivationStatus() error {
	needed, err := webadmin.NeedsActivation(filepath.Join(defaultState, "web-auth.json"))
	if err != nil {
		return err
	}
	if needed {
		fmt.Println("required")
	} else {
		fmt.Println("configured")
	}
	return nil
}

func (s *backgroundState) startWeb(ctx context.Context, address, assets string, console *webadmin.Console) (*http.Server, error) {
	status := func(ctx context.Context) (webadmin.Status, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		select {
		case console.Gate <- struct{}{}:
			defer func() { <-console.Gate }()
		case <-ctx.Done():
			return webadmin.Status{}, ctx.Err()
		}
		snap := console.Manager.Snapshot(ctx)
		return webadmin.Status{
			DeviceName: snap.DeviceName, DeviceID: snap.Device, AppVersion: snap.AppVersion,
			EngineVersion: snap.EngineVersion, EngineState: snap.State, SpaceCount: len(snap.Spaces), DeviceCount: len(snap.Devices),
		}, nil
	}
	code := os.Getenv("SYNCCAT_ACTIVATION_CODE")
	if err := os.Unsetenv("SYNCCAT_ACTIVATION_CODE"); err != nil {
		return nil, err
	}
	handler, err := webadmin.New(filepath.Join(console.State, "web-auth.json"), assets, os.Getenv("SYNCCAT_WEB_ORIGIN"), code, status, console)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, errors.New("无法打开 Web 管理端口。")
	}
	server := &http.Server{
		Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second,
	}
	s.web.Store(true)
	go func() {
		defer s.web.Store(false)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print("Web 管理端监听已停止。")
		}
	}()
	return server, nil
}

func recordObservation(ctx context.Context, console *webadmin.Console) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			console.Observation.Tick(ctx, now, func() observe.Source {
				select {
				case console.Gate <- struct{}{}:
					defer func() { <-console.Gate }()
					return connectivity.CaptureObservation(console.Manager, console.Tailnet)
				case <-ctx.Done():
					return observe.Source{}
				}
			})
		case <-ctx.Done():
			return
		}
	}
}
