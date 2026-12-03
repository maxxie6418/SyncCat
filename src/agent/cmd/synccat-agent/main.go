package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

var appVersion = "dev"
var engineVersion = "unlocked"

type response struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type request struct {
	syncthing.Request
	Enabled *bool  `json:"enabled"`
	Node    string `json:"node"`
	Route   string `json:"route"`
}

func execute(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, req request) (any, error) {
	switch req.Action {
	case "prepare_update":
		return manager.PrepareUpdate(ctx)
	case "tailnet_status":
		return network.Status(ctx), nil
	case "tailnet_logout":
		if err := network.Logout(ctx); err != nil {
			return nil, err
		}
		return network.Status(ctx), nil
	case "tailnet_change":
		if req.Enabled == nil {
			return nil, errors.New("请指定是否启用 Tailnet。")
		}
		if err := network.SetEnabled(ctx, *req.Enabled); err != nil {
			return nil, err
		}
		return network.Status(ctx), nil
	case "tailnet_authorization_url":
		return network.AuthorizationURL(ctx)
	case "inspect_exit":
		result, err := manager.Action(ctx, req.Request)
		if observation, ok := result.(syncthing.ExitObservation); err == nil && ok && observation.Channel == "tailnet" {
			device, _ := manager.DeviceID(req.DeviceID)
			path := network.ObservedPath(ctx, device)
			observation.AddTailnetPath(ctx, path.Transport, path.Endpoint, path.Region)
			return observation, nil
		}
		return result, err
	case "device_network", "tailnet_bind", "tailnet_unbind", "device_route":
		device, err := manager.DeviceID(req.DeviceID)
		if err != nil {
			return nil, err
		}
		req.DeviceID = device
		if _, _, err := manager.PeerRouting(ctx, req.DeviceID); err != nil {
			return nil, err
		}
		switch req.Action {
		case "tailnet_bind":
			err = network.Bind(ctx, req.DeviceID, req.Node)
		case "tailnet_unbind":
			if err = network.SetRoute(ctx, manager, req.DeviceID, "native"); err == nil {
				err = network.Forget(req.DeviceID)
			}
		case "device_route":
			err = network.SetRoute(ctx, manager, req.DeviceID, req.Route)
		}
		if err != nil {
			return nil, err
		}
		return network.DeviceNetwork(ctx, req.DeviceID)
	case "remove_device":
		device, _ := manager.DeviceID(req.DeviceID)
		result, err := manager.Action(ctx, req.Request)
		if err == nil && device != "" {
			_ = network.Forget(device)
		}
		return result, err
	case "set_device_paused":
		device, err := manager.DeviceID(req.DeviceID)
		if err != nil {
			return nil, err
		}
		if req.Paused != nil && *req.Paused {
			if err := network.PreserveUserPause(device); err != nil {
				return nil, err
			}
		}
		return manager.Action(ctx, req.Request)
	default:
		return manager.Action(ctx, req.Request)
	}
}

func run(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, input io.Reader, output io.Writer) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte, 8)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	_ = manager.Start(ctx)
	network.Restore()
	manager.SetTailnetPathProbe(network.HasBridgeSession)
	maintenance := time.NewTicker(2500 * time.Millisecond)
	defer maintenance.Stop()
	enc := json.NewEncoder(output)
	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenance.C:
			maintenanceCtx, done := context.WithTimeout(ctx, 2*time.Second)
			network.MaintainRoutes(maintenanceCtx, manager)
			done()
		case line, ok := <-lines:
			if !ok {
				return
			}
			var req request
			result := response{}
			if json.Unmarshal(line, &req) != nil {
				result.Error = "无效的应用请求。"
			} else {
				data, err := execute(ctx, manager, network, req)
				if err != nil {
					result.Error = err.Error()
				} else {
					result.OK = true
					result.Data = data
				}
			}
			if enc.Encode(result) != nil {
				return
			}
		}
	}
}
func main() {
	binary := flag.String("engine", "", "official Syncthing executable")
	data := flag.String("data", "", "SyncCat application data")
	flag.Parse()
	manager, err := syncthing.New(*binary, *data, appVersion, engineVersion)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer manager.Close()
	// The desktop uses interactive authorization and its own node profile.
	for _, name := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE", "TSNET_FORCE_LOGIN"} {
		_ = os.Unsetenv(name)
	}
	network := tailnet.New(*data)
	defer network.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	run(ctx, manager, network, os.Stdin, os.Stdout)
}
