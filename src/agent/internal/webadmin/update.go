package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"

	"synccat/agent/internal/updatefeed"
)

type nodeUpdateStatus struct {
	OfflineImport         bool   `json:"offlineImport,omitempty"`
	PinnedUpdate          bool   `json:"pinnedUpdate,omitempty"`
	RetryAt               int64  `json:"retryAt,omitempty"`
	Supported             bool   `json:"supported"`
	Available             bool   `json:"available"`
	CanCheck              bool   `json:"canCheck"`
	CanInstall            bool   `json:"canInstall"`
	LocalCheck            bool   `json:"localCheck,omitempty"`
	CredentialInput       bool   `json:"credentialInput,omitempty"`
	EnvironmentCredential bool   `json:"environmentCredential,omitempty"`
	HostError             string `json:"hostError,omitempty"`
	Phase                 string `json:"phase"`
	Version               string `json:"version"`
	Downloaded            int64  `json:"downloaded"`
	Total                 int64  `json:"total"`
	Error                 string `json:"error"`
}

var errIndependentUpdateCheck = errors.New("宿主机更新器需要升级才能单独检查版本。请使用正式发布包中的更新器。")
var errCredentialRead = errors.New("无法读取已保存的更新凭据。")
var errCredentialSave = errors.New("无法保存更新凭据。")
var errCredentialHost = errors.New("请升级宿主机更新器，使其能够使用网页保存的凭据。")

func loadUpdateToken(file string) (string, error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errCredentialRead
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 2561))
	if err != nil || !updatefeed.ValidToken(string(raw)) {
		return "", errCredentialRead
	}
	return string(raw), nil
}

func saveUpdateToken(file, token string) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".update-credential-*")
	if err != nil {
		return errCredentialSave
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(token)
	syncErr := f.Sync()
	if errors.Join(writeErr, syncErr, f.Close()) != nil || os.Rename(f.Name(), file) != nil {
		return errCredentialSave
	}
	return nil
}

func (a *webAdmin) registerNodeUpdate(mux *http.ServeMux, cfg *Console) {
	socket := cfg.UpdateSocket
	credentialFile := filepath.Join(cfg.State, "web-update-credential")
	feed := cfg.UpdateFeed
	if feed.Cache == nil {
		feed.Cache = new(updatefeed.Cache)
	}
	current := "v" + feed.Version
	localCheck := updatefeed.ValidVersion(current) && feed.PublicKey != ""
	dialer := net.Dialer{Timeout: time.Second}
	host := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	requestHost := func(ctx context.Context, method, action string, headers http.Header) (nodeUpdateStatus, error) {
		if socket == "" {
			return nodeUpdateStatus{}, os.ErrNotExist
		}
		request, err := http.NewRequestWithContext(ctx, method, "http://localhost/"+action, nil)
		if err != nil {
			return nodeUpdateStatus{}, err
		}
		if headers != nil {
			request.Header = headers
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
		result.Supported, result.Available = true, true
		return result, nil
	}

	decorate := func(status nodeUpdateStatus, token string) nodeUpdateStatus {
		status.CanCheck = localCheck || status.Available
		status.CanInstall = status.Available && (token == "" || status.CredentialInput)
		if status.Available && !status.CanInstall {
			status.HostError = errCredentialHost.Error()
		}
		return status
	}
	hostStatus := func(ctx context.Context) nodeUpdateStatus {
		if socket == "" {
			return nodeUpdateStatus{Phase: "idle", HostError: "未接入宿主机更新器"}
		}
		status, err := requestHost(ctx, http.MethodGet, "status", nil)
		if err != nil {
			_, statErr := os.Stat(socket)
			message := "宿主机更新器无响应，请检查服务状态"
			switch {
			case errors.Is(err, os.ErrNotExist), errors.Is(statErr, os.ErrNotExist):
				message = "未找到更新套接字，请检查宿主机服务和目录挂载"
			case errors.Is(err, os.ErrPermission):
				message = "无权访问更新套接字，请检查目录和容器组权限"
			case errors.Is(err, syscall.ECONNREFUSED):
				message = "更新套接字拒绝连接，请检查宿主机更新器是否运行"
			case errors.Is(err, context.DeadlineExceeded):
				message = "宿主机更新器连接超时，请稍后刷新"
			}
			return nodeUpdateStatus{Supported: true, Phase: "idle", HostError: message}
		}
		return status
	}

	mux.HandleFunc("GET /api/console/update", func(w http.ResponseWriter, r *http.Request) {
		status := hostStatus(r.Context())
		token, err := loadUpdateToken(credentialFile)
		if err != nil {
			status.Error = err.Error()
		}
		writeJSON(w, http.StatusOK, decorate(status, token))
	})
	mux.HandleFunc("POST /api/console/update/check", func(w http.ResponseWriter, r *http.Request) {
		token, err := loadUpdateToken(credentialFile)
		if err != nil {
			consoleError(w, http.StatusInternalServerError, err)
			return
		}
		status := decorate(hostStatus(r.Context()), token)
		refresh := r.URL.Query().Get("refresh") == "1"
		// An older host still checks the release list. Where possible, let the
		// newer container do public discovery without spending an API request.
		if status.Available && token == "" && (status.PinnedUpdate || status.EnvironmentCredential || !localCheck) {
			headers := make(http.Header)
			if refresh {
				headers.Set("X-SyncCat-Refresh", "1")
			}
			reply, err := requestHost(r.Context(), http.MethodPost, "check", headers)
			if err == nil {
				writeJSON(w, http.StatusOK, decorate(reply, token))
				return
			}
			if errors.Is(err, errIndependentUpdateCheck) {
				consoleError(w, http.StatusNotImplemented, err)
				return
			}
		}
		if !localCheck {
			consoleError(w, http.StatusServiceUnavailable, errors.New("宿主机更新器未配置或暂不可用"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		client := feed
		client.Token = token
		check := client.Latest
		if refresh {
			check = client.Refresh
		}
		found, err := check(ctx, "docker", current)
		if err != nil {
			updateCheckError(w, err)
			return
		}
		status.LocalCheck = true
		status.RetryAt = 0
		status.Error = ""
		status.Phase, status.Version = "current", current
		if found != "" {
			status.Phase, status.Version = "available", found
		}
		writeJSON(w, http.StatusOK, status)
	})

	mux.HandleFunc("POST /api/console/update", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Password      string `json:"password"`
			Version       string `json:"version"`
			RequirePinned bool   `json:"requirePinned"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if _, ok := a.verifyPasswordUntil(w, r, input.Password); !ok {
			return
		}
		token, err := loadUpdateToken(credentialFile)
		if err != nil {
			consoleError(w, http.StatusInternalServerError, err)
			return
		}
		status := decorate(hostStatus(r.Context()), token)
		if !status.CanInstall {
			consoleError(w, http.StatusServiceUnavailable, errors.New(status.HostError))
			return
		}
		headers := make(http.Header)
		if token != "" {
			headers.Set("Authorization", "Bearer "+token)
		}
		if input.RequirePinned && !status.PinnedUpdate {
			consoleError(w, http.StatusConflict, errors.New("宿主机更新器已变化，无法安装指定版本，请重新检查更新"))
			return
		}
		if status.PinnedUpdate {
			if !updatefeed.ValidVersion(input.Version) || semver.Prerelease(input.Version) != "" || semver.Compare(input.Version, current) <= 0 {
				consoleError(w, http.StatusBadRequest, errors.New("请重新检查并确认更高的正式版本"))
				return
			}
			headers.Set("X-SyncCat-Version", input.Version)
		}
		status, err = requestHost(r.Context(), http.MethodPost, "update", headers)
		if err != nil {
			consoleError(w, http.StatusServiceUnavailable, errors.New("宿主机更新器未配置或暂不可用"))
			return
		}
		writeJSON(w, http.StatusOK, decorate(status, token))
	})

	mux.HandleFunc("POST /api/console/update/offline", a.offlineUpdate(feed, host, hostStatus))
	mux.HandleFunc("GET /api/console/update/credential", func(w http.ResponseWriter, r *http.Request) {
		token, err := loadUpdateToken(credentialFile)
		if err != nil {
			consoleError(w, http.StatusInternalServerError, err)
			return
		}
		source := "none"
		if token != "" {
			source = "saved"
		} else if hostStatus(r.Context()).EnvironmentCredential {
			source = "environment"
		}
		writeJSON(w, http.StatusOK, source)
	})
	mux.HandleFunc("POST /api/console/update/credential", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Token string `json:"token"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		token := strings.TrimSpace(input.Token)
		if !updatefeed.ValidToken(token) {
			consoleError(w, http.StatusBadRequest, errors.New("请输入完整的 GitHub 细粒度令牌。"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		client := feed
		client.Token = token
		found, err := client.Latest(ctx, "docker", "")
		if err != nil {
			updateCheckError(w, err)
			return
		}
		if found == "" {
			consoleError(w, http.StatusBadGateway, errors.New("没有找到可验证的正式 Docker 更新包。"))
			return
		}
		if !a.auth.session(cookie(r)).SignedIn {
			consoleError(w, http.StatusUnauthorized, errSession)
			return
		}
		if err := saveUpdateToken(credentialFile, token); err != nil {
			consoleError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, "saved")
	})
	mux.HandleFunc("POST /api/console/update/credential/clear", func(w http.ResponseWriter, _ *http.Request) {
		if err := os.Remove(credentialFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			consoleError(w, http.StatusInternalServerError, errors.New("无法清除已保存的更新凭据。"))
			return
		}
		writeJSON(w, http.StatusOK, "none")
	})
}

func updateCheckError(w http.ResponseWriter, err error) {
	if at := updatefeed.RetryAt(err); at != 0 {
		w.Header().Set("Retry-After", time.Unix(at, 0).UTC().Format(http.TimeFormat))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": err.Error(), "retryAt": at})
		return
	}
	consoleError(w, http.StatusBadGateway, err)
}
