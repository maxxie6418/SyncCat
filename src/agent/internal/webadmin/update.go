package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

type nodeUpdateStatus struct {
	Supported  bool   `json:"supported"`
	Available  bool   `json:"available"`
	Phase      string `json:"phase"`
	Version    string `json:"version"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Error      string `json:"error"`
}

var errIndependentUpdateCheck = errors.New("宿主机更新器需要升级才能单独检查版本。请使用正式发布包中的更新器。")

func (a *webAdmin) registerNodeUpdate(mux *http.ServeMux, socket string) {
	dialer := net.Dialer{Timeout: time.Second}
	host := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	requestHost := func(ctx context.Context, method, action string) (nodeUpdateStatus, error) {
		if socket == "" {
			return nodeUpdateStatus{}, os.ErrNotExist
		}
		request, err := http.NewRequestWithContext(ctx, method, "http://localhost/"+action, nil)
		if err != nil {
			return nodeUpdateStatus{}, err
		}
		reply, err := host.Do(request)
		if err != nil {
			return nodeUpdateStatus{}, err
		}
		defer reply.Body.Close()
		if action == "check" && (reply.StatusCode == http.StatusNotFound || reply.StatusCode == http.StatusMethodNotAllowed) {
			return nodeUpdateStatus{}, errIndependentUpdateCheck
		}
		var result nodeUpdateStatus
		if reply.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(reply.Body, 4096)).Decode(&result) != nil {
			return nodeUpdateStatus{}, errors.New("无法读取宿主机更新状态")
		}
		result.Supported = true
		result.Available = true
		return result, nil
	}
	mux.HandleFunc("GET /api/console/update", func(w http.ResponseWriter, r *http.Request) {
		if socket == "" {
			writeJSON(w, http.StatusOK, nodeUpdateStatus{})
			return
		}
		status, err := requestHost(r.Context(), http.MethodGet, "status")
		if err != nil {
			status = nodeUpdateStatus{Supported: true, Phase: "idle", Error: "宿主机更新器暂不可用"}
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/console/update/check", func(w http.ResponseWriter, r *http.Request) {
		status, err := requestHost(r.Context(), http.MethodPost, "check")
		if errors.Is(err, errIndependentUpdateCheck) {
			consoleError(w, http.StatusNotImplemented, err)
			return
		}
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("宿主机更新器未配置或暂不可用"))
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/console/update", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Password string `json:"password"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if _, ok := a.verifyPasswordUntil(w, r, input.Password); !ok {
			return
		}
		status, err := requestHost(r.Context(), http.MethodPost, "update")
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("宿主机更新器未配置或暂不可用"))
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
}
