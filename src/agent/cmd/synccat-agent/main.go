package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"synccat/agent/internal/observe"
	"synccat/agent/internal/shareinvite"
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
	Limits  *syncthing.RateLimits `json:"limits"`
	Invite  *shareinvite.Request  `json:"invite"`
	Enabled *bool                 `json:"enabled"`
	Node    string                `json:"node"`
	Route   string                `json:"route"`
	Query   observe.Query         `json:"query"`
}

func execute(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, observation *observe.Service, req request) (any, error) {
	switch req.Action {
	case "tray_state":
		return manager.TrayState(ctx)
	case "transfer_limits":
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return manager.TransferLimits(ctx, req.DeviceID, req.Limits)
	case "observation_status":
		return observation.Status(time.Now()), nil
	case "observation_versions":
		versions := map[string]string{"synccat": appVersion, "syncthing": engineVersion}
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, module := range info.Deps {
				if module.Path == "tailscale.com" {
					versions["tsnet"] = module.Version
					break
				}
			}
		}
		return versions, nil
	case "observation_start":
		device, err := manager.DeviceID(req.DeviceID)
		if err != nil {
			return nil, err
		}
		if _, _, err = manager.PeerRouting(ctx, device); err != nil {
			return nil, err
		}
		return observation.Start(time.Now(), device)
	case "observation_stop":
		return observation.Stop(time.Now()), nil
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
		if exit, ok := result.(syncthing.ExitObservation); err == nil && ok {
			device, _ := manager.DeviceID(req.DeviceID)
			if exit.Channel == "tailnet" {
				path := network.ObservedPath(ctx, device)
				exit.AddTailnetPath(ctx, path.Transport, path.Endpoint, path.Region)
			}
			observation.Exit(time.Now(), device, exit.Exit)
			return exit, nil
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
			observation.Route(time.Now(), req.DeviceID, req.Route, false, false)
			err = network.SetRoute(ctx, manager, req.DeviceID, req.Route)
			observation.Route(time.Now(), req.DeviceID, req.Route, true, err != nil)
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

func run(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, observation *observe.Service, input io.Reader, output io.Writer) {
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
	invites := shareinvite.New(manager, make(chan struct{}, 1), "", "", shareinvite.Tailnet{
		Listen: network.ListenInvite, Dialer: network.InviteDialer, SyncPort: tailnet.InviteSyncPort(),
		Bind: func(ctx context.Context, m *syncthing.Manager, device string, address netip.Addr, added bool) error {
			return network.BindInvite(ctx, m, device, address, added)
		},
	})
	defer invites.Close()
	maintenance := time.NewTicker(2500 * time.Millisecond)
	defer maintenance.Stop()
	sampling := time.NewTicker(time.Second)
	defer sampling.Stop()
	enc := json.NewEncoder(output)
	queries := make(chan response, 1)
	readingHistory := false
	for {
		available := lines
		if readingHistory {
			available = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-maintenance.C:
			maintenanceCtx, done := context.WithTimeout(ctx, 2*time.Second)
			_ = invites.Local(maintenanceCtx, func() error {
				network.MaintainRoutes(maintenanceCtx, manager)
				return nil
			})
			done()
		case tick := <-sampling.C:
			_ = invites.Local(ctx, func() error {
				observation.Tick(ctx, tick, func() observe.Source { return captureObservation(manager, network) })
				return nil
			})
		case reply := <-queries:
			readingHistory = false
			if enc.Encode(reply) != nil {
				return
			}
		case line, ok := <-available:
			if !ok {
				return
			}
			var req request
			result := response{}
			if json.Unmarshal(line, &req) != nil {
				result.Error = "无效的应用请求。"
			} else if req.Action == "observation_query" {
				readingHistory = true
				go func(query observe.Query) {
					data, err := observation.Query(query)
					if err != nil {
						queries <- response{Error: "无法查询本机网络记录，请核对筛选和存储状态。"}
						return
					}
					queries <- response{OK: true, Data: data}
				}(req.Query)
				continue
			} else {
				var data any
				var err error
				if req.Action == "link_invite" && req.Invite != nil {
					inviteCtx, stop := context.WithTimeout(ctx, 12*time.Second)
					req.Invite.Path = req.Path
					data, err = invites.Command(inviteCtx, *req.Invite)
					stop()
				} else {
					err = invites.Local(ctx, func() error {
						value, failure := execute(ctx, manager, network, observation, req)
						if snapshot, ok := value.(syncthing.Snapshot); ok {
							view := observation.Status(time.Now())
							snapshot.Observation = &view
							for i := range snapshot.Devices {
								snapshot.Devices[i].SelectedRoute = network.SelectedRoute(snapshot.Devices[i].ID)
							}
							value = snapshot
						}
						data = value
						return failure
					})
				}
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

func captureObservation(manager *syncthing.Manager, network *tailnet.Manager) observe.Source {
	source := manager.CaptureObservation()
	if source.Read == nil {
		return source
	}
	read, readPaths := source.Read, network.CapturePaths()
	source.Read = func(ctx context.Context) (observe.Reading, error) {
		reading, err := read(ctx)
		if err != nil {
			return reading, err
		}
		devices := make(map[string]struct{})
		for _, link := range reading.Links {
			if link.Channel == "tailnet" {
				devices[link.Device] = struct{}{}
			}
		}
		paths := readPaths(ctx, devices)
		for i := range reading.Links {
			link := &reading.Links[i]
			if path := paths[link.Device]; path != "" && link.Channel == "tailnet" {
				link.Path = path
			}
		}
		return reading, nil
	}
	return source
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
	observation := observe.New(*data, os.Getenv("SYNCCAT_OBSERVATION_OFF") == "1")
	defer observation.Close()
	network.ObserveBridgeChanges(observation.Bridge)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	run(ctx, manager, network, observation, os.Stdin, os.Stdout)
}
