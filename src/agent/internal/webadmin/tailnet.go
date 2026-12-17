package webadmin

import (
	"context"
	"errors"
	"net/http"

	"synccat/agent/internal/connectivity"
)

func (c *Console) runNetwork(w http.ResponseWriter, r *http.Request, req connectivity.Request) {
	if c.Tailnet == nil {
		consoleError(w, http.StatusServiceUnavailable, errors.New("Tailnet 服务不可用。"))
		return
	}
	c.withManager(w, r, func(ctx context.Context) {
		result, err := connectivity.Execute(ctx, c.Manager, c.Tailnet, c.Observation, req)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}

func (c *Console) tailnetStatus(w http.ResponseWriter, r *http.Request) {
	c.runNetwork(w, r, connectivity.Request{Action: "tailnet_status"})
}

func (c *Console) deviceNetwork(w http.ResponseWriter, r *http.Request) {
	c.runNetwork(w, r, connectivity.Request{Action: "device_network", DeviceID: r.URL.Query().Get("device")})
}

func (c *Console) tailnetChange(w http.ResponseWriter, r *http.Request) {
	var req connectivity.Request
	if !readJSON(w, r, &req) {
		return
	}
	switch req.Action {
	case "tailnet_change", "tailnet_logout", "tailnet_authorization_url":
		c.runNetwork(w, r, req)
	default:
		consoleError(w, http.StatusBadRequest, errors.New("不支持的 Tailnet 操作。"))
	}
}

func (c *Console) deviceNetworkChange(w http.ResponseWriter, r *http.Request) {
	var req connectivity.Request
	if !readJSON(w, r, &req) {
		return
	}
	switch req.Action {
	case "device_probe", "device_connect", "tailnet_bind", "tailnet_unbind", "device_route":
		c.runNetwork(w, r, req)
	default:
		consoleError(w, http.StatusBadRequest, errors.New("不支持的设备网络操作。"))
	}
}
