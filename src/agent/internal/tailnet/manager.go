package tailnet

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/logtail"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
)

// Manager owns one application node. The agent request loop serializes its calls.
type Manager struct {
	root    string
	server  *tsnet.Server
	client  *local.Client
	enabled bool
	problem string
}

type Status struct {
	Enabled            bool   `json:"enabled"`
	State              string `json:"state"`
	AuthorizationReady bool   `json:"authorizationReady,omitempty"`
	Node               string `json:"node,omitempty"`
	Address            string `json:"address,omitempty"`
	Problem            string `json:"problem,omitempty"`
}

func New(appData string) *Manager {
	return &Manager{root: filepath.Join(appData, "tailnet")}
}

func (m *Manager) enabledFile() string { return filepath.Join(m.root, "enabled") }

func (m *Manager) Restore() {
	if _, err := os.Stat(m.enabledFile()); errors.Is(err, os.ErrNotExist) {
		return
	} else if err != nil {
		m.problem = "无法读取 Tailnet 的启用设置。"
		return
	}
	m.enabled = true
	if err := m.start(); err != nil {
		m.problem = err.Error()
	}
}

func (m *Manager) start() error {
	if m.server != nil {
		return nil
	}
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return errors.New("无法准备 Tailnet 状态目录。")
	}
	// tsnet's internal authorization loop can log the link after Startup.
	logtail.Disable()
	configureControlProxy()
	server := &tsnet.Server{
		Dir:        m.root,
		Hostname:   "synccat",
		ControlURL: ipn.DefaultControlURL,
		Logf:       logger.Discard,
		UserLogf:   logger.Discard,
	}
	client, err := server.LocalClient()
	if err != nil {
		return errors.New("无法启动 Tailnet，请检查网络后重试。")
	}
	m.server, m.client = server, client
	m.problem = ""
	return nil
}

func (m *Manager) SetEnabled(ctx context.Context, enabled bool) error {
	if !enabled {
		if err := os.Remove(m.enabledFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("无法保存 Tailnet 的停用设置。")
		}
		m.Close()
		m.enabled = false
		m.problem = ""
		return nil
	}
	if m.client != nil && m.Status(ctx).State == "unavailable" {
		m.Close()
	}
	if err := m.start(); err != nil {
		m.problem = err.Error()
		return err
	}
	if err := os.WriteFile(m.enabledFile(), nil, 0600); err != nil {
		m.Close()
		m.problem = "无法保存 Tailnet 的启用设置。"
		return errors.New(m.problem)
	}
	m.enabled = true
	return nil
}

func (m *Manager) Status(ctx context.Context) Status {
	if m.client == nil {
		state := "off"
		if m.problem != "" {
			state = "unavailable"
		}
		return Status{Enabled: m.enabled, State: state, Problem: m.problem}
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	current, err := m.client.StatusWithoutPeers(ctx)
	if err != nil {
		return Status{Enabled: true, State: "unavailable", Problem: "无法读取 Tailnet 节点状态。"}
	}
	return displayStatus(current)
}

func displayStatus(current *ipnstate.Status) Status {
	status := Status{Enabled: true, State: "starting"}
	switch current.BackendState {
	case ipn.NeedsLogin.String():
		status.State = "needsLogin"
	case ipn.NeedsMachineAuth.String():
		status.State = "needsApproval"
	case ipn.Running.String():
		if len(current.TailscaleIPs) != 0 {
			status.State = "connected"
			status.Address = current.TailscaleIPs[0].String()
		}
	case ipn.Stopped.String():
		status.State = "unavailable"
	}
	if current.Self != nil {
		status.Node = strings.TrimSuffix(current.Self.DNSName, ".")
		if expiry := current.Self.KeyExpiry; expiry != nil && !expiry.IsZero() && expiry.Before(time.Now()) {
			status.State, status.Address = "expired", ""
		}
	}
	if status.State == "needsLogin" || status.State == "expired" {
		_, status.AuthorizationReady = validAuthorizationURL(current.AuthURL)
	}
	return status
}

// AuthorizationURL is only requested for an explicit browser action.
func (m *Manager) AuthorizationURL(ctx context.Context) (string, error) {
	if m.client == nil {
		return "", errors.New("请先启用 Tailnet。")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	current, err := m.client.StatusWithoutPeers(ctx)
	if err != nil {
		return "", errors.New("无法读取 Tailnet 授权状态。")
	}
	state := displayStatus(current).State
	if state == "connected" || state == "needsApproval" {
		return "", nil
	}
	if target, ok := validAuthorizationURL(current.AuthURL); ok {
		return target, nil
	}
	if current.AuthURL != "" {
		return "", errors.New("授权链接与官方 Tailscale 地址不匹配。")
	}
	if state == "needsLogin" || state == "expired" {
		if err := m.client.StartLoginInteractive(ctx); err != nil {
			return "", errors.New("无法请求新的授权链接，请稍后重试。")
		}
	}
	return "", nil
}

func validAuthorizationURL(value string) (string, bool) {
	target, err := url.Parse(value)
	if err != nil || target.Scheme != "https" || target.Host != "login.tailscale.com" || target.User != nil || !strings.HasPrefix(target.Path, "/a/") {
		return "", false
	}
	return target.String(), true
}

func (m *Manager) Close() {
	if m.server != nil {
		_ = m.server.Close()
		m.server, m.client = nil, nil
	}
}
