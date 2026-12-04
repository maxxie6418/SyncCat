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

	"synccat/agent/internal/syncthing"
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

func startWeb(ctx context.Context, address, assets, state string, manager *syncthing.Manager, gate chan struct{}) (*http.Server, error) {
	status := func(ctx context.Context) (webadmin.Status, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return webadmin.Status{}, ctx.Err()
		}
		snap := manager.Snapshot(ctx)
		return webadmin.Status{
			DeviceName: snap.DeviceName, DeviceID: snap.Device, AppVersion: snap.AppVersion,
			EngineVersion: snap.EngineVersion, EngineState: snap.State, SpaceCount: len(snap.Spaces), DeviceCount: len(snap.Devices),
		}, nil
	}
	code := os.Getenv("SYNCCAT_ACTIVATION_CODE")
	if err := os.Unsetenv("SYNCCAT_ACTIVATION_CODE"); err != nil {
		return nil, err
	}
	handler, err := webadmin.New(filepath.Join(state, "web-auth.json"), assets, os.Getenv("SYNCCAT_WEB_ORIGIN"), code, status)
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
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print("Web 管理端监听已停止。")
		}
	}()
	return server, nil
}
