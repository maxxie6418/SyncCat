package connectivity

import (
	"context"
	"errors"
	"os"
	"runtime/debug"
	"time"

	"synccat/agent/internal/observe"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
)

var Version = func() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, module := range info.Deps {
			if module.Path == "tailscale.com" {
				return module.Version
			}
		}
	}
	return ""
}()

func Decorate(ctx context.Context, snapshot *syncthing.Snapshot, network *tailnet.Manager) {
	if network == nil {
		return
	}
	snapshot.TailnetVersion = Version
	devices := make(map[string]bool, len(snapshot.Devices))
	for i := range snapshot.Devices {
		device := &snapshot.Devices[i]
		devices[device.ID] = !device.Paused && device.Connected != nil && !*device.Connected
		device.SelectedRoute = network.SelectedRoute(device.ID)
	}
	if len(devices) == 0 {
		return
	}
	presenceCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	presences := network.DevicePresence(presenceCtx, devices)
	for i := range snapshot.Devices {
		device := &snapshot.Devices[i]
		presence, found := presences[device.ID]
		if !found {
			continue
		}
		bound := presence.Bound
		device.TailnetBound = &bound
		device.TailnetOnline = presence.Online
		device.TailnetProbe = presence.Probe
	}
}

func MaintainRoutes(ctx context.Context, engine *syncthing.Manager, network *tailnet.Manager, gate chan struct{}) {
	ticker := time.NewTicker(2500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll, cancel := context.WithTimeout(ctx, 2*time.Second)
			select {
			case gate <- struct{}{}:
				network.MaintainRoutes(poll, engine)
				<-gate
			case <-poll.Done():
			}
			cancel()
		}
	}
}

type Request struct {
	Action   string `json:"action"`
	DeviceID string `json:"deviceId"`
	Enabled  *bool  `json:"enabled"`
	Node     string `json:"node"`
	Route    string `json:"route"`
}

// New owns a separate interactive Tailnet identity for each SyncCat node.
func New(state string) *tailnet.Manager {
	for _, name := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE", "TSNET_FORCE_LOGIN"} {
		_ = os.Unsetenv(name)
	}
	return tailnet.New(state)
}

func PeerAction(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, req syncthing.Request) (any, error) {
	if network != nil {
		switch req.Action {
		case "remove_device":
			device, _ := manager.DeviceID(req.DeviceID)
			result, err := manager.Action(ctx, req)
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
		}
	}
	return manager.Action(ctx, req)
}

func Execute(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, observation *observe.Service, req Request) (any, error) {
	switch req.Action {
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
			if observation != nil {
				observation.Route(time.Now(), req.DeviceID, req.Route, false, false)
			}
			err = network.SetRoute(ctx, manager, req.DeviceID, req.Route)
			if observation != nil {
				observation.Route(time.Now(), req.DeviceID, req.Route, true, err != nil)
			}
		}
		if err != nil {
			return nil, err
		}
		return network.DeviceNetwork(ctx, req.DeviceID)
	default:
		return nil, errors.New("不支持的 Tailnet 操作。")
	}
}

func CaptureObservation(manager *syncthing.Manager, network *tailnet.Manager) observe.Source {
	source := manager.CaptureObservation()
	if source.Read == nil || network == nil {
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
