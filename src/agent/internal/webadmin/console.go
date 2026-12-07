package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"synccat/agent/internal/connectivity"
	"synccat/agent/internal/observe"
	"synccat/agent/internal/shareinvite"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tailnet"
	"synccat/agent/internal/updatefeed"
)

// Console connects the authenticated browser to the service node's business operations.
type Console struct {
	Invites      *shareinvite.Service
	UpdateSocket string
	UpdateFeed   updatefeed.Client
	Manager      *syncthing.Manager
	Tailnet      *tailnet.Manager
	Observation  *observe.Service
	Activity     *Activity
	Backups      *Backups
	Spaces       string
	State        string
	Gate         chan struct{}
}

func (a *webAdmin) consoleHandler(c *Console) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/console/workspace", c.workspace)
	mux.HandleFunc("POST /api/console/workspace", c.workspaceAction)
	mux.HandleFunc("POST /api/console/invites", c.linkInvite)
	mux.HandleFunc("POST /api/console/diagnostics/query", c.observationQuery)
	mux.HandleFunc("POST /api/console/diagnostics/session", c.observationSession)
	mux.HandleFunc("POST /api/console/verify", a.verify)
	mux.HandleFunc("GET /api/console/files", c.listFiles)
	mux.HandleFunc("GET /api/console/files/access", c.fileAccess)
	mux.HandleFunc("POST /api/console/files/access", a.requireVerification(c.fileAccess))
	mux.HandleFunc("GET /api/console/file", c.getFile)
	mux.HandleFunc("PUT /api/console/file", a.requireVerification(c.putFile))
	mux.HandleFunc("GET /api/console/versions", c.listVersions)
	mux.HandleFunc("GET /api/console/version", c.getVersion)
	mux.HandleFunc("POST /api/console/version/restore", a.requireVerification(c.restoreVersion))
	mux.HandleFunc("POST /api/console/versions/policy", a.requireVerification(c.versionsPolicy))
	mux.HandleFunc("POST /api/console/conflict", a.requireVerification(c.resolveConflict))
	mux.HandleFunc("GET /api/console/activity", c.activityList)
	mux.HandleFunc("GET /api/console/activity/signins", c.signinList)
	mux.HandleFunc("GET /api/console/backups", c.backupsList)
	mux.HandleFunc("POST /api/console/backups", a.requireVerification(c.backupsSave))
	mux.HandleFunc("POST /api/console/backups/action", a.requireVerification(c.backupsAction))
	mux.HandleFunc("GET /api/console/backups/snapshots", c.backupsSnapshots)
	mux.HandleFunc("GET /api/console/settings/limits", c.limits)
	mux.HandleFunc("POST /api/console/settings/limits", a.requireVerification(c.limits))
	mux.HandleFunc("GET /api/console/devices/policy", c.peerPolicy)
	mux.HandleFunc("POST /api/console/devices/policy", a.requireVerification(c.peerPolicy))
	mux.HandleFunc("GET /api/console/tailnet", c.tailnetStatus)
	mux.HandleFunc("GET /api/console/devices/network", c.deviceNetwork)
	mux.HandleFunc("POST /api/console/tailnet", a.requireVerification(c.tailnetChange))
	mux.HandleFunc("POST /api/console/devices/network", a.requireVerification(c.deviceNetworkChange))
	mux.HandleFunc("POST /api/console/settings/password", a.requireVerification(a.changePassword))
	a.registerNodeUpdate(mux, c)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.auth.session(cookie(r)).SignedIn {
			consoleError(w, http.StatusUnauthorized, errSession)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (c *Console) limits(w http.ResponseWriter, r *http.Request) {
	var update *syncthing.RateLimits
	if r.Method == http.MethodPost {
		update = new(syncthing.RateLimits)
		if !readJSON(w, r, update) {
			return
		}
	}
	c.withManager(w, r, func(ctx context.Context) {
		result, err := c.Manager.TransferLimits(ctx, r.URL.Query().Get("device"), update)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func (c *Console) peerPolicy(w http.ResponseWriter, r *http.Request) {
	var update *syncthing.PeerPolicy
	if r.Method == http.MethodPost {
		update = new(syncthing.PeerPolicy)
		if !readJSON(w, r, update) {
			return
		}
	}
	c.withManager(w, r, func(ctx context.Context) {
		device := r.URL.Query().Get("device")
		if update != nil && c.Tailnet != nil {
			id, err := c.Manager.DeviceID(device)
			if err != nil {
				consoleError(w, http.StatusBadRequest, err)
				return
			}
			if c.Tailnet.SelectedRoute(id) == "tailnet" {
				consoleError(w, http.StatusConflict, errors.New("切回原生通道后可修改固定同步地址。"))
				return
			}
		}
		result, err := c.Manager.ServicePeerPolicy(ctx, device, update)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func (a *webAdmin) changePassword(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	newToken, err := a.auth.changePassword(cookie(r), input.Password)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	setCookie(w, r, newToken, int(sessionLifetime/time.Second))
	writeJSON(w, http.StatusOK, a.auth.session(newToken))
}

func (a *webAdmin) verify(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	until, ok := a.verifyPasswordUntil(w, r, input.Password)
	if ok {
		writeJSON(w, http.StatusOK, map[string]int64{"verifiedUntil": until.UnixMilli()})
	}
}

func (a *webAdmin) verifyPasswordUntil(w http.ResponseWriter, r *http.Request, password string) (time.Time, bool) {
	until, err := a.auth.verify(cookie(r), password)
	switch err {
	case nil:
		return until, true
	case errCredentials:
		consoleError(w, http.StatusUnprocessableEntity, errors.New("管理员密码有误。"))
	case errLocked:
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": err.Error(), "lockedUntil": until.UnixMilli()})
	case errSession:
		consoleError(w, http.StatusUnauthorized, err)
	default:
		consoleError(w, http.StatusServiceUnavailable, err)
	}
	return time.Time{}, false
}

func (a *webAdmin) requireVerification(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.auth.verified(cookie(r)) {
			consoleError(w, http.StatusPreconditionRequired, errors.New("请重新验证管理员密码。"))
			return
		}
		fn(w, r)
	}
}

func consoleError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (c *Console) withManager(w http.ResponseWriter, r *http.Request, fn func(context.Context)) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	select {
	case c.Gate <- struct{}{}:
		defer func() { <-c.Gate }()
		fn(ctx)
	case <-ctx.Done():
		consoleError(w, http.StatusServiceUnavailable, errors.New("管理服务繁忙，请重试。"))
	}
}

func (c *Console) snapshot(ctx context.Context) syncthing.Snapshot {
	return c.decorate(ctx, c.Manager.Snapshot(ctx))
}

func (c *Console) decorate(ctx context.Context, snapshot syncthing.Snapshot) syncthing.Snapshot {
	for i := range snapshot.Spaces {
		snapshot.Spaces[i].Path = filepath.Base(snapshot.Spaces[i].Path)
	}
	connectivity.Decorate(&snapshot, c.Tailnet)
	c.Activity.FillDeviceDetails(ctx, snapshot.Devices)
	snapshot.ActivityAvailable = c.Activity != nil
	if c.Observation != nil {
		status := c.Observation.Status(time.Now())
		snapshot.Observation = &status
		snapshot.EngineUsage = observe.ProcessUsage(c.Manager.CaptureObservation().EnginePID)
	}
	return snapshot
}

func (c *Console) workspace(w http.ResponseWriter, r *http.Request) {
	c.withManager(w, r, func(ctx context.Context) { writeJSON(w, http.StatusOK, c.snapshot(ctx)) })
}

func (c *Console) linkInvite(w http.ResponseWriter, r *http.Request) {
	if c.Invites == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("链接邀请当前不可用。"))
		return
	}
	var request shareinvite.Request
	if !readJSON(w, r, &request) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	result, err := c.Invites.Command(ctx, request)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (c *Console) workspaceAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		syncthing.Request
		Directory string `json:"directory"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Path != "" {
		consoleError(w, http.StatusBadRequest, errors.New("请使用同步空间目录名。"))
		return
	}
	c.withManager(w, r, func(ctx context.Context) {
		switch input.Action {
		case "add_space", "accept_space":
			path, err := syncthing.PrepareServiceDirectory(c.Spaces, input.Directory)
			if err != nil {
				consoleError(w, http.StatusBadRequest, err)
				return
			}
			input.Path = path
		case "pause_spaces":
			if input.Paused == nil {
				consoleError(w, http.StatusBadRequest, errors.New("请提供目标暂停状态。"))
				return
			}
			var failures int
			for _, space := range c.Manager.Snapshot(ctx).Spaces {
				if space.Paused != *input.Paused {
					if _, err := c.Manager.Action(ctx, syncthing.Request{Action: "set_paused", ID: space.ID, Paused: input.Paused}); err != nil {
						failures++
					}
				}
			}
			if failures != 0 {
				consoleError(w, http.StatusConflict, errors.New("部分空间无法更新同步状态，请查看空间列表。"))
				return
			}
			writeJSON(w, http.StatusOK, c.snapshot(ctx))
			return
		case "open_pairing", "close_pairing", "add_device", "confirm_device", "rename_device", "remove_device", "set_device_paused",
			"share_space", "stop_sharing", "reject_space", "set_space_mode", "set_paused", "set_transfer_paused", "rename_space", "scan", "remove_space", "restart_engine":
		default:
			consoleError(w, http.StatusBadRequest, errors.New("该操作在 Web 管理端不可用。"))
			return
		}
		result, err := connectivity.PeerAction(ctx, c.Manager, c.Tailnet, input.Request)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		switch snapshot := result.(type) {
		case syncthing.Snapshot:
			writeJSON(w, http.StatusOK, c.decorate(ctx, snapshot))
		case syncthing.AddSpaceResult:
			snapshot.Snapshot = c.decorate(ctx, snapshot.Snapshot)
			writeJSON(w, http.StatusOK, snapshot)
		default:
			writeJSON(w, http.StatusOK, c.snapshot(ctx))
		}
	})
}

func (c *Console) observationQuery(w http.ResponseWriter, r *http.Request) {
	var query struct {
		observe.Query
		Export bool `json:"export"`
	}
	if !readJSON(w, r, &query) {
		return
	}
	if c.Observation == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("诊断记录当前不可用。"))
		return
	}
	page, err := c.Observation.Query(query.Query)
	if err != nil {
		consoleError(w, http.StatusBadRequest, errors.New("无法查询此时间范围的诊断记录。"))
		return
	}
	if !query.Export {
		writeJSON(w, http.StatusOK, page)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", "attachment; filename=synccat-diagnostics.jsonl")
	encoder := json.NewEncoder(w)
	for {
		for _, record := range page.Records {
			if err := encoder.Encode(record); err != nil {
				return
			}
		}
		if page.Next == nil || r.Context().Err() != nil {
			return
		}
		query.Cursor = page.Next
		page, err = c.Observation.Query(query.Query)
		if err != nil {
			return
		}
	}
}

func (c *Console) observationSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DeviceID *string `json:"deviceId"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if c.Observation == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("诊断记录当前不可用。"))
		return
	}
	if input.DeviceID == nil {
		writeJSON(w, http.StatusOK, c.Observation.Stop(time.Now()))
		return
	}
	c.withManager(w, r, func(ctx context.Context) {
		for _, device := range c.Manager.Snapshot(ctx).Devices {
			if device.ID == *input.DeviceID {
				status, err := c.Observation.Start(time.Now(), device.ID)
				if err != nil {
					consoleError(w, http.StatusBadRequest, err)
					return
				}
				writeJSON(w, http.StatusOK, status)
				return
			}
		}
		consoleError(w, http.StatusBadRequest, errors.New("请先选择已配对的设备。"))
	})
}
