package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const cookieName = "synccat_session"

type Status struct {
	DeviceName    string `json:"deviceName"`
	DeviceID      string `json:"deviceId"`
	AppVersion    string `json:"appVersion"`
	EngineVersion string `json:"engineVersion"`
	EngineState   string `json:"engineState"`
	SpaceCount    int    `json:"spaceCount"`
	DeviceCount   int    `json:"deviceCount"`
}

type webAdmin struct {
	auth      *auth
	status    func(context.Context) (Status, error)
	now       func() time.Time
	proxyHost string
}

type sessionView struct {
	SignedIn    bool  `json:"signedIn"`
	MustChange  bool  `json:"mustChange,omitempty"`
	LockedUntil int64 `json:"lockedUntil,omitempty"`
}

func New(stateFile, assets, origin string, status func(context.Context) (Status, error)) (http.Handler, error) {
	var proxyHost string
	if origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
			(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return nil, errors.New("Web 管理地址必须是 HTTPS 源地址。")
		}
		proxyHost = parsed.Host
	}
	index, err := os.ReadFile(filepath.Join(assets, "web.html"))
	if err != nil {
		return nil, errors.New("无法读取 Web 管理界面。")
	}
	credentials, err := openAuth(stateFile)
	if err != nil {
		return nil, err
	}
	admin := &webAdmin{auth: credentials, status: status, now: credentials.now, proxyHost: proxyHost}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.Dir(filepath.Join(assets, "assets")))))
	mux.HandleFunc("GET /api/auth/session", admin.getSession)
	mux.HandleFunc("POST /api/auth/login", admin.login)
	mux.HandleFunc("POST /api/auth/password", admin.changePassword)
	mux.HandleFunc("POST /api/auth/logout", admin.logout)
	mux.HandleFunc("GET /api/status", admin.getStatus)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHost(r) && (!secureRequest(r) || proxyHost == "" || !strings.EqualFold(r.Host, proxyHost)) {
			http.Error(w, "此 Web 管理地址未启用。", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		protected.ServeHTTP(w, r)
	}), nil
}

func isLocalHost(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	host = strings.Trim(host, "[]")
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func cookie(r *http.Request) string {
	value, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return value.Value
}

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, MaxAge: maxAge, Path: "/",
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteStrictMode,
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func readJSON(w http.ResponseWriter, r *http.Request, to any) bool {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "请求必须使用 JSON。"})
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(to) != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的登录请求。"})
		return false
	}
	return true
}

func (a *webAdmin) getSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.auth.session(cookie(r)))
}

func (a *webAdmin) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	token, mustChange, until, err := a.auth.login(input.Username, input.Password, isLocalHost(r))
	if err != nil {
		status := http.StatusUnauthorized
		body := map[string]any{"error": err.Error()}
		switch err {
		case errLocked:
			status = http.StatusTooManyRequests
			body["lockedUntil"] = until.UnixMilli()
			seconds := max(1, int((until.Sub(a.now())+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
		case errBootstrap:
			status = http.StatusForbidden
		case errStore:
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, body)
		return
	}
	a.auth.logout(cookie(r))
	setCookie(w, r, token, int(sessionLifetime/time.Second))
	writeJSON(w, http.StatusOK, sessionView{SignedIn: true, MustChange: mustChange})
}

func (a *webAdmin) changePassword(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	token, err := a.auth.changeInitialPassword(cookie(r), input.Password, isLocalHost(r))
	if err != nil {
		status := http.StatusBadRequest
		switch err {
		case errSession:
			status = http.StatusUnauthorized
		case errBootstrap:
			status = http.StatusForbidden
		case errStore:
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	setCookie(w, r, token, int(sessionLifetime/time.Second))
	writeJSON(w, http.StatusOK, sessionView{SignedIn: true})
}

func (a *webAdmin) logout(w http.ResponseWriter, r *http.Request) {
	a.auth.logout(cookie(r))
	setCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, sessionView{})
}

func (a *webAdmin) getStatus(w http.ResponseWriter, r *http.Request) {
	view := a.auth.session(cookie(r))
	if !view.SignedIn {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": errSession.Error()})
		return
	}
	if view.MustChange {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请先修改初始密码。"})
		return
	}
	status, err := a.status(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "节点状态暂不可用，请稍后重试。"})
		return
	}
	writeJSON(w, http.StatusOK, status)
}
