package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"synccat/agent/internal/cloud"
	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/observe"
	"synccat/agent/internal/shareinvite"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
	"synccat/agent/internal/webadmin"
)

var appVersion = "dev"
var engineVersion = "unlocked"

type response struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// The desktop command pipe rejects with a string. Carry the same optional
// fields as the authenticated console without changing other command errors.
func inviteError(err error) string {
	if detail := shareinvite.FailureDetails(err); detail != nil {
		if data, e := json.Marshal(map[string]any{"error": err.Error(), "inviteFailure": detail}); e == nil {
			return string(data)
		}
	}
	return err.Error()
}

type request struct {
	Sharing  webadmin.SharingRequest       `json:"sharing"`
	Recovery webadmin.LocalRecoveryRequest `json:"recovery"`
	Cloud    cloud.Request                 `json:"cloud"`
	Note     webadmin.NoteRequest          `json:"note"`
	syncthing.Request
	Limits     *syncthing.RateLimits     `json:"limits"`
	Invite     *shareinvite.Request      `json:"invite"`
	Enabled    *bool                     `json:"enabled"`
	Node       string                    `json:"node"`
	ProbePeers bool                      `json:"probePeers"`
	Route      string                    `json:"route"`
	Query      observe.Query             `json:"query"`
	Activity   webadmin.ActivityQuery    `json:"activity"`
	File       webadmin.LocalFileRequest `json:"file"`
}

func execute(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, observation *observe.Service, content *webadmin.Console, req request) (any, error) {
	if content.Recovering() {
		switch req.Action {
		case "remove_space", "set_space_mode", "space_ignores", "space_version_settings", "accept_space", "set_paused":
			return nil, fmt.Errorf("本机历史或冲突操作尚未结束，请稍后再修改空间。")
		case "native":
			if req.Native != nil && req.Native.Write() {
				return nil, fmt.Errorf("请等待本机历史或冲突操作结束。")
			}
		}
	}
	switch req.Action {
	case "snapshot":
		if req.ProbePeers {
			network.RequestPresenceProbe()
		}
		return manager.Snapshot(ctx), nil
	case "replica_key":
		return manager.ReplicaKey(ctx, req.Request)
	case "private_note":
		return content.PrivateNote(ctx, req.Note)
	case "local_recovery":
		return content.LocalRecovery(ctx, req.Recovery)
	case "local_file":
		return content.LocalFile(ctx, req.File)
	case "activity_query":
		return content.Activity.Query(ctx, req.Activity, false)
	case "activity_conflicts":
		return content.RecentConflicts(ctx, false)
	case "activity_export":
		return content.ExportActivity(ctx, req.Activity, req.Path, req.File.Tag)
	case "activity_queue":
		queue, err := manager.QueueWithProgress(ctx, nil, req.Enabled != nil && *req.Enabled)
		if err == nil {
			queue.Recent = content.Activity.RecentTransfers(ctx, queue.Spaces)
		}
		return queue, err
	case "tray_state":
		state, err := manager.TrayState(ctx)
		if err == nil {
			state.Recent = content.Activity.RecentTransfers(ctx, state.Spaces)
		}
		return state, err
	case "transfer_limits":
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return manager.TransferLimits(ctx, req.DeviceID, req.Limits)
	case "observation_status":
		return observation.Status(time.Now()), nil
	case "observation_versions":
		versions := map[string]string{"synccat": appVersion, "syncthing": engineVersion}
		if connectivity.Version != "" {
			versions["tsnet"] = connectivity.Version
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
		if content.Exporting() || content.Recovering() {
			return false, nil
		}
		return manager.PrepareUpdate(ctx)
	case "tailnet_status", "tailnet_logout", "tailnet_change", "tailnet_authorization_url",
		"device_network", "device_probe", "device_connect", "tailnet_bind", "tailnet_unbind", "device_route":
		return connectivity.Execute(ctx, manager, network, observation, connectivity.Request{
			Action: req.Action, DeviceID: req.DeviceID, Enabled: req.Enabled, Node: req.Node, Route: req.Route,
		})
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
	default:
		return connectivity.PeerAction(ctx, manager, network, req.Request)
	}
}

func run(ctx context.Context, manager *syncthing.Manager, network *tailnet.Manager, observation *observe.Service, state string, input io.Reader, output io.Writer) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte, 8)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 8<<20)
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
	manager.SetPeerRegistrationGuard(network.Forget)
	gate := make(chan struct{}, 1)
	invites := shareinvite.New(manager, gate, "", "", shareinvite.Tailnet{
		Listen: network.ListenInvite, Dialer: network.InviteDialer, SyncPort: tailnet.InviteSyncPort(),
		Capture: network.CaptureInvite, Verify: network.VerifyInvite,
		Bind: func(ctx context.Context, m *syncthing.Manager, device string, address netip.Addr, added bool) error {
			return network.BindInvite(ctx, m, device, address, added)
		},
	})
	invites.StartPeers(ctx, network)
	defer invites.Close()
	identityDone := make(chan struct{})
	go func() {
		defer close(identityDone)
		connectivity.MaintainIdentities(ctx, manager, network, gate)
	}()
	defer func() { cancel(); <-identityDone }()
	content := &webadmin.Console{Manager: manager, Tailnet: network, State: state, Gate: gate}
	content.InitRoles(ctx, "", true)
	content.Roles.Restore()
	defer content.Roles.Close()
	sharingDesk := content.StartSharingDesk(ctx)
	defer sharingDesk.Close()
	if activity, err := webadmin.OpenDesktopActivity(state); err == nil {
		content.Activity = activity
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			content.RecordActivity(ctx)
		}()
		defer func() { cancel(); <-stopped; _ = activity.Close() }()
	}
	defer content.CloseExport()
	defer content.CloseRecovery()
	clouds := cloud.New(ctx, state)
	defer clouds.Close()
	maintenance := time.NewTicker(2500 * time.Millisecond)
	defer maintenance.Stop()
	sampling := time.NewTicker(time.Second)
	defer sampling.Stop()
	indicator := "idle"
	updates := make(chan string, 1)
	trayDone := make(chan struct{})
	go func() {
		defer close(trayDone)
		syncthing.WatchTray(ctx, manager, invites.Local, updates)
	}()
	defer func() { cancel(); <-trayDone }()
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
		case indicator = <-updates:
		case <-maintenance.C:
			maintenanceCtx, done := context.WithTimeout(ctx, 2*time.Second)
			_ = invites.Local(maintenanceCtx, func() error {
				_ = manager.MaintainPriority(maintenanceCtx)
				network.MaintainRoutes(maintenanceCtx, manager)
				return nil
			})
			done()
		case tick := <-sampling.C:
			_ = invites.Local(ctx, func() error {
				observation.Tick(ctx, tick, func() observe.Source { return connectivity.CaptureObservation(manager, network) })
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
			} else if req.Action == "cloud" {
				data, err := clouds.Command(req.Cloud)
				if err != nil {
					result.Error = err.Error()
				} else {
					result = response{OK: true, Data: data}
				}
			} else if req.Action == "prepare_update" && clouds.Busy() {
				result = response{OK: true, Data: false}
			} else if req.Action == "tray_indicator" {
				result = response{OK: true, Data: indicator}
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
				if req.Action == "sharing" {
					shareCtx, stop := context.WithTimeout(ctx, 24*time.Second)
					data, err = content.DesktopSharing(shareCtx, sharingDesk, req.Sharing)
					stop()
				} else if req.Action == "link_invite" && req.Invite != nil {
					inviteCtx, stop := context.WithTimeout(ctx, 12*time.Second)
					req.Invite.Path = req.Path
					data, err = invites.Command(inviteCtx, *req.Invite)
					stop()
				} else {
					err = invites.Local(ctx, func() error {
						value, failure := execute(ctx, manager, network, observation, content, req)
						decorate := func(snapshot *syncthing.Snapshot) {
							view := observation.Status(time.Now())
							snapshot.Observation = &view
							if snapshot.State == "ready" {
								snapshot.EngineUsage = observe.ProcessUsage(manager.CaptureObservation().EnginePID)
							}
							connectivity.Decorate(ctx, snapshot, network)
							invites.DecoratePeers(snapshot)
							content.Activity.FillDeviceDetails(ctx, snapshot.Devices)
							snapshot.ActivityAvailable = content.Activity != nil
							snapshot.ActivityRetention = content.Activity.Retention()
							snapshot.ConfigDirectory, snapshot.DataDirectory = manager.LocalDirectories()
						}
						switch snapshot := value.(type) {
						case syncthing.Snapshot:
							decorate(&snapshot)
							value = snapshot
						case syncthing.AddSpaceResult:
							decorate(&snapshot.Snapshot)
							value = snapshot
						}
						data = value
						return failure
					})
				}
				if err != nil {
					if req.Action == "link_invite" {
						result.Error = inviteError(err)
					} else {
						result.Error = err.Error()
					}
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
	manager.EnableFolderIcons()
	network := connectivity.New(*data)
	defer network.Close()
	observation := observe.New(*data, os.Getenv("SYNCCAT_OBSERVATION_OFF") == "1")
	defer observation.Close()
	network.ObserveBridgeChanges(observation.Bridge)
	network.ObserveRouteChanges(observation.Route)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	run(ctx, manager, network, observation, *data, os.Stdin, os.Stdout)
}
