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
		device.TailnetAutoBound = presence.AutoBound
		device.TailnetAutoBlocked = presence.AutoBlocked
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
				_ = engine.MaintainPriority(poll)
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

var ErrAddressRoute = errors.New("请先完成切回原生通道，再修改固定同步地址。")

// NativeAddressDevice is shared by Web policy changes and ctl address changes.
// The selected route can outlive the active Tailnet connection.
func NativeAddressDevice(manager *syncthing.Manager, network *tailnet.Manager, device string) (string, error) {
	id, err := manager.DeviceID(device)
	if err != nil {
		return "", err
	}
	if network != nil && !network.CanEditNativeAddress(id) {
		return "", ErrAddressRoute
	}
	return id, nil
}

type peerEngine interface {
	DeviceID(string) (string, error)
	Action(context.Context, syncthing.Request) (any, error)
}

func PeerAction(ctx context.Context, manager peerEngine, network *tailnet.Manager, req syncthing.Request) (any, error) {
	if network != nil {
		switch req.Action {
		case "remove_device":
			device, err := manager.DeviceID(req.DeviceID)
			if err != nil {
				return nil, err
			}
			result, err := manager.Action(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := network.Forget(device); err != nil {
				return nil, errors.New("同步引擎已移除设备，但旧绑定未清理。请检查 Tailnet 设置后重试移除。")
			}
			return result, nil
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
	case "device_network", "device_probe", "device_connect", "tailnet_bind", "tailnet_unbind", "device_route":
		device, err := manager.DeviceID(req.DeviceID)
		if err != nil {
			return nil, err
		}
		req.DeviceID = device
		_, paused, err := manager.PeerRouting(ctx, req.DeviceID)
		if err != nil {
			return nil, err
		}
		switch req.Action {
		case "device_probe", "device_connect":
			if paused {
				return nil, errors.New("设备已暂停，请先恢复。")
			}
			info, err := network.DeviceNetwork(ctx, device)
			if err != nil {
				return nil, err
			}
			if req.Action == "device_probe" {
				info.Discovery = manager.DiscoveredAddresses(ctx, device)
				info.Probe = network.ProbeDevice(ctx, info)
				observation.ConnectionAction(device, req.Action, "", info.Discovery == nil && info.Probe != "reachable")
				return info, nil
			}
			if req.Route != info.Route {
				return nil, errors.New("通道已变化，请刷新后再试。")
			}
			if err = manager.PeerDisconnected(ctx, device); err != nil {
				return nil, err
			}
			if info.Route == "tailnet" {
				if !info.Bound || info.Node != req.Node {
					return nil, errors.New("绑定已变化，请刷新后再试。")
				}
				err = network.SetRoute(ctx, manager, device, "tailnet")
			} else if info.Route == "native" && network.CanRetryNative(device) {
				err = retryDisconnected(ctx, manager, device)
			} else {
				return nil, errors.New("通道切换尚未完成。")
			}
			observation.ConnectionAction(device, req.Action, info.Route, err != nil)
			return info, err
		case "tailnet_bind":
			err = network.Bind(ctx, req.DeviceID, req.Node)
		case "tailnet_unbind":
			if err = network.ConfigureRoute(ctx, manager, req.DeviceID, "native"); err == nil {
				err = network.Unbind(req.DeviceID)
			}
		case "device_route":
			if req.Route != "native" && req.Route != "tailnet" {
				if err = network.ConfigureRoute(ctx, manager, device, req.Route); err != nil {
					return nil, err
				}
				return network.DeviceNetwork(ctx, device)
			}
			if observation != nil {
				observation.Route(time.Now(), req.DeviceID, req.Route, false, false)
			}
			err = network.ConfigureRoute(ctx, manager, req.DeviceID, req.Route)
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

// Syncthing schedules a fresh dial when a paused peer is resumed. Only an
// explicit request for a verified offline, unpaused peer reaches this point.
type retryWriter interface {
	WritePeerRouting(context.Context, string, []string, *bool) error
}

func retryDisconnected(ctx context.Context, engine retryWriter, device string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hold, run := true, false
	pauseErr := engine.WritePeerRouting(ctx, device, nil, &hold)
	// PATCH may have succeeded even when the reply or its readback was lost.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	if err := engine.WritePeerRouting(cleanup, device, nil, &run); err != nil {
		if engine.WritePeerRouting(cleanup, device, nil, &run) != nil {
			return errors.New("无法确认设备已恢复，请检查暂停状态。")
		}
	}
	return pauseErr
}
