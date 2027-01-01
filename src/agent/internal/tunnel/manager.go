package tunnel

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

func oauthRedirect(domain, direct string) string {
	if domain != "" && strings.HasPrefix(direct, "https://") {
		return "https://" + domain + "/cloudflare/callback"
	}
	return direct
}

func (m *Manager) validateBridge(domain string) bool {
	return domain == "" || m.hostAllowed(domain) && !strings.HasSuffix(domain, ".cloudflare.com") && domain != "cloudflare.com"
}

func (m *Manager) clientID() string {
	return cmp.Or(m.settings.ClientID, strings.TrimSpace(m.cfg.ClientID))
}

type Config struct {
	Dir         string
	Binary      string
	ClientID    string
	AdminOrigin string
	Public      http.Handler
	Scope       func(context.Context, string) context.Context
}
type Manager struct {
	mu         sync.Mutex
	cfg        Config
	ctx        context.Context
	settings   settings
	oauth      *setup
	client     *http.Client
	runtime    health
	checks     map[string]health
	generation uint64
	wake       chan struct{}
	probe      chan struct{}
	jobs       sync.WaitGroup
	closing    bool
}

type settings struct {
	Host, Secret, ClientID string
	AuthDomain             string
	Managed                *journal
	Domains                map[string]string
	Enabled                bool
	Partial                *journal
}
type setup struct {
	owner, clientID, state, verifier, redirect, direct, phase, problem string
	deadline                                                           time.Time
	zones                                                              []Zone
	preview                                                            *journal
	api                                                                cloud
	cancel                                                             context.CancelFunc
}

type Request struct {
	AuthDomain string `json:"authDomain,omitempty"`
	Space      string `json:"-"`
	Op         string `json:"op"`
	ClientID   string `json:"clientId,omitempty"`
	Host       string `json:"host,omitempty"`
	Token      string `json:"token,omitempty"`
	Zone       string `json:"zone,omitempty"`
	State      string `json:"state,omitempty"`
	Code       string `json:"code,omitempty"`
}

type Status struct {
	AuthDomain  string `json:"authDomain,omitempty"`
	checks      map[string]health
	Managed     bool              `json:"managed,omitempty"`
	Domains     map[string]string `json:"domains,omitempty"`
	Enabled     bool              `json:"enabled"`
	Configured  bool              `json:"configured"`
	Host        string            `json:"host,omitempty"`
	ClientID    string            `json:"clientId,omitempty"`
	Redirect    string            `json:"redirect,omitempty"`
	Ingress     string            `json:"ingress"`
	URL         string            `json:"url,omitempty"`
	Phase       string            `json:"phase,omitempty"`
	Problem     string            `json:"problem,omitempty"`
	Zones       []Zone            `json:"zones,omitempty"`
	PreviewHost string            `json:"previewHost,omitempty"`
	PreviewName string            `json:"previewName,omitempty"`
	Pending     string            `json:"pending,omitempty"`
	Steps       []string          `json:"steps,omitempty"`
	Running     bool              `json:"running"`
	Connected   bool              `json:"connected"`
	Reachable   bool              `json:"reachable"`
	Isolated    bool              `json:"isolated"`
	Checked     int64             `json:"checked,omitempty"`
	Notice      string            `json:"notice,omitempty"`
}
type health struct {
	running, connected, reachable, isolated bool
	checked                                 int64
	notice                                  string
}

func Open(ctx context.Context, c Config) (*Manager, error) {
	if c.Binary == "" {
		c.Binary = "/usr/local/bin/cloudflared"
	}
	if c.Dir == "" || c.Public == nil || os.MkdirAll(c.Dir, 0700) != nil {
		return nil, errStore
	}
	cleanRuntime(c.Dir)
	m := &Manager{cfg: c, ctx: ctx, wake: make(chan struct{}, 1), probe: make(chan struct{}, 1), client: defaultClient}
	b, err := os.ReadFile(filepath.Join(c.Dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil || json.Unmarshal(b, &m.settings) != nil {
		return nil, errStore
	}
	if !m.validateBridge(m.settings.AuthDomain) {
		m.settings.AuthDomain = ""
	}
	if m.settings.Enabled || m.settings.Host != "" {
		if m.settings.Host != "" && !m.hostAllowed(m.settings.Host) || !validRuntime(m.settings.Secret, "") {
			return nil, errStore
		}
	}
	return m, nil
}

func (m *Manager) hostAllowed(host string) bool {
	u, _ := url.Parse(m.cfg.AdminOrigin)
	return validHost(host) && (u == nil || !strings.EqualFold(host, u.Hostname()))
}
func (m *Manager) saveLocked(next settings) error {
	b, err := json.Marshal(next)
	if err != nil {
		return errStore
	}
	f, err := os.CreateTemp(m.cfg.Dir, ".settings-*")
	if err != nil {
		return errStore
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	syncErr := f.Sync()
	if f.Close() != nil || err != nil || syncErr != nil || os.Rename(f.Name(), filepath.Join(m.cfg.Dir, "state.json")) != nil {
		return errStore
	}
	restart := m.settings.Host != next.Host || m.settings.Secret != next.Secret || m.settings.Enabled != next.Enabled
	if !maps.Equal(m.settings.Domains, next.Domains) {
		m.checks = nil
		select {
		case m.probe <- struct{}{}:
		default:
		}
	}
	m.settings = next
	if restart {
		m.runtime = health{}
		m.checks = nil
		m.generation++
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	return nil
}
func (m *Manager) expireLocked() {
	if a := m.oauth; a != nil && !a.deadline.After(time.Now()) {
		if a.cancel != nil {
			a.cancel()
		}
		m.oauth = nil
	}
}
func (m *Manager) statusLocked(owner, redirect string) Status {
	cfg, r := m.settings, m.runtime
	out := Status{
		checks: m.checks, Host: cfg.Host, Configured: cfg.Secret != "", Managed: cfg.Managed != nil, Enabled: cfg.Enabled, Ingress: Origin,
		Connected: r.connected, Running: r.running, Reachable: r.reachable, Isolated: r.isolated, Checked: r.checked, Notice: r.notice,
	}
	if owner == "" {
		return out
	}
	out.Domains = cfg.Domains
	out.ClientID = m.clientID()
	out.AuthDomain = cfg.AuthDomain
	out.Redirect = oauthRedirect(cfg.AuthDomain, redirect)
	if j := cfg.Partial; j != nil {
		out.Pending = j.Host
		if j.Host == "" {
			out.Pending = j.Name
		}
		if j.ID != "" {
			out.Steps = append(out.Steps, "隧道")
		}
		if j.Route {
			out.Steps = append(out.Steps, "路由")
		}
		if j.DNS {
			out.Steps = append(out.Steps, "DNS")
		}
	}
	if a := m.oauth; a != nil && a.owner == owner {
		out.Phase, out.Zones, out.Problem = a.phase, a.zones, a.problem
		if a.preview != nil {
			out.PreviewHost, out.PreviewName = a.preview.Host, a.preview.Name
		}
	}
	return out
}

func (m *Manager) PublicStatus() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked("", "")
}

// Command is only called after verifying the admin session. owner binds
// the short-lived authorization to a particular browser or paired device.
func (m *Manager) Command(owner, redirect string, q Request) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	if m.closing || owner == "" {
		return Status{}, ErrAccess
	}
	a := m.oauth
	next := m.settings
	q.Host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(q.Host)), ".")
	if a != nil && a.owner != owner && q.Op != "status" && q.Op != "stop" && q.Op != "check" {
		if q.Op == "callback" {
			return Status{}, ErrAccess
		}
		return Status{}, errors.New("另一管理员会话正在配置，请稍后重试。")
	}
	switch q.Op {
	case "status":
	case "save-oauth":
		if a != nil && a.phase != "failed" {
			return Status{}, ErrAccess
		}
		domain := strings.TrimSpace(strings.ToLower(q.AuthDomain))
		domain = strings.TrimSuffix(strings.TrimPrefix(domain, "https://"), "/")
		if !m.validateBridge(domain) || domain == "" && strings.TrimSpace(q.AuthDomain) != "" {
			return Status{}, errors.New("请填写独立的授权站域名，不含端口、路径或参数。")
		}
		id := strings.TrimSpace(q.ClientID)
		if id != "" && !clientRE.MatchString(id) {
			return Status{}, errors.New("OAuth 客户端 ID 格式不正确。")
		}
		next.AuthDomain, next.ClientID = domain, id
		if err := m.saveLocked(next); err != nil {
			return Status{}, err
		}
	case "create-node":
		if a == nil || a.phase != "choose" || next.Secret != "" {
			return Status{}, ErrAccess
		}
		i := slices.IndexFunc(a.zones, func(z Zone) bool { return z.ID == q.Zone })
		if i < 0 {
			return Status{}, ErrInvalid
		}
		j := newJournal(a.zones[i], "")
		if next.Partial != nil {
			if next.Partial.Host != "" || next.Partial.Account != j.Account {
				return Status{}, errRoute
			}
			j = *next.Partial
		}
		next.Partial = &j
		next.ClientID = a.clientID
		if e := m.saveLocked(next); e != nil {
			return Status{}, e
		}
		m.createLocked(a, j)
	case "assign", "unassign", "publish":
		if e := m.domainLocked(a, q); e != nil {
			return Status{}, e
		}
	case "authorize":
		if a != nil && a.phase == "creating" {
			return Status{}, ErrAccess
		}
		q.ClientID = cmp.Or(strings.TrimSpace(q.ClientID), m.clientID())
		if !clientRE.MatchString(q.ClientID) || redirect == "" {
			return Status{}, errors.New("请填写已登记回调地址的 Cloudflare OAuth 客户端 ID。")
		}
		if a != nil && a.cancel != nil {
			a.cancel()
		}
		m.oauth = &setup{owner: owner, clientID: q.ClientID, direct: redirect, redirect: oauthRedirect(next.AuthDomain, redirect), state: token(), verifier: token(), phase: "authorizing", deadline: time.Now().Add(10 * time.Minute)}
		out := m.statusLocked(owner, redirect)
		out.Redirect = m.oauth.redirect
		out.URL = loginURL(q.ClientID, m.oauth.redirect, m.oauth.state, m.oauth.verifier)
		return out, nil
	case "bridge-callback":
		if a == nil || a.owner != owner || a.redirect == a.direct || a.direct != redirect || !strings.HasPrefix(redirect, "https://") {
			return Status{}, ErrAccess
		}
		if e := m.finishLocked(q.Code, q.State); e != nil {
			return Status{}, e
		}
	case "callback":
		if redirect != DesktopCallback || a == nil || a.owner != owner || a.redirect != DesktopCallback {
			return Status{}, ErrAccess
		}
		if e := m.finishLocked(q.Code, q.State); e != nil {
			return Status{}, e
		}
	case "check-domain", "create":
		if a == nil || a.owner != owner || a.phase != "choose" || a.api.access == "" {
			return Status{}, ErrAccess
		}
		i := slices.IndexFunc(a.zones, func(z Zone) bool { return z.ID == q.Zone })
		if i < 0 || !m.hostAllowed(q.Host) {
			return Status{}, ErrInvalid
		}
		z := a.zones[i]
		prefix, ok := strings.CutSuffix(q.Host, "."+z.Name)
		if !ok || !labelRE.MatchString(prefix) {
			return Status{}, ErrInvalid
		}
		j := newJournal(z, q.Host)
		if next.Partial != nil {
			old := *next.Partial
			if old.Account != j.Account || old.Zone != j.Zone || old.Host != j.Host {
				return Status{}, errors.New("存在其他未完成配置，请先继续或清除本机进度。")
			}
			j = old
		}
		if q.Op == "check-domain" {
			m.checkDomainLocked(a, j)
			break
		}
		if a.preview == nil || a.preview.Zone != z.ID || a.preview.Host != q.Host || a.preview.Account != z.Account.ID {
			return Status{}, errors.New("请先检查当前子域名。")
		}
		j = *a.preview
		next.Partial = &j
		next.ClientID = a.clientID
		if e := m.saveLocked(next); e != nil {
			return Status{}, e
		}
		m.createLocked(a, j)
	case "cancel", "stop":
		if a != nil && a.cancel != nil {
			a.cancel()
		}
		m.oauth = nil
		if q.Op == "stop" {
			next.Enabled = false
			if e := m.saveLocked(next); e != nil {
				return Status{}, e
			}
		}
	case "discard":
		if a != nil && (a.phase == "creating" || a.phase == "checking") {
			return Status{}, ErrAccess
		}
		if a != nil {
			a.preview = nil
			a.problem = ""
		}
		next.Partial = nil
		if e := m.saveLocked(next); e != nil {
			return Status{}, e
		}
	case "manual", "manual-node":
		if a != nil {
			return Status{}, errors.New("请先取消当前自动配置。")
		}
		if (q.Op == "manual" || q.Host != "") && !m.hostAllowed(q.Host) {
			return Status{}, errors.New("请填写专用公网域名，不含协议、路径或端口，且与管理域名分开。")
		}
		if !validRuntime(q.Token, "") {
			return Status{}, errors.New("隧道运行令牌格式无效，请在对应的受管隧道中重新复制 Tunnel token。")
		}
		if next.Secret != q.Token && len(next.Domains) > 0 {
			return Status{}, errors.New("请先解除空间域名，再替换隧道。")
		}
		next.Managed = nil
		next.Partial = nil
		next.Host, next.Secret, next.Enabled = q.Host, q.Token, true
		if e := m.saveLocked(next); e != nil {
			return Status{}, e
		}
	case "start":
		if next.Secret == "" {
			return Status{}, ErrInvalid
		}
		next.Enabled = true
		if e := m.saveLocked(next); e != nil {
			return Status{}, e
		}
	case "check":
		if !next.Enabled {
			return Status{}, ErrInvalid
		}
		select {
		case m.probe <- struct{}{}:
		default:
		}
	default:
		return Status{}, ErrInvalid
	}
	return m.statusLocked(owner, redirect), nil
}

func (m *Manager) finishLocked(code, state string) error {
	a := m.oauth
	if a == nil || a.phase != "authorizing" || subtle.ConstantTimeCompare([]byte(a.state), []byte(state)) != 1 {
		return ErrAccess
	}
	a.state = ""
	if code == "" || len(code) > 4096 {
		a.phase = "failed"
		a.problem = "授权已取消或未完成。"
		return ErrAccess
	}
	a.phase = "exchanging"
	ctx, cancel := context.WithTimeout(m.ctx, 45*time.Second)
	a.cancel = cancel
	m.jobs.Go(func() {
		defer cancel()
		c := cloud{client: m.client}
		var zones []Zone
		e := c.exchange(ctx, a.clientID, a.redirect, code, a.verifier)
		if e == nil {
			zones, e = c.zones(ctx)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.oauth != a {
			return
		}
		a.verifier = ""
		if e != nil {
			a.phase = "failed"
			a.problem = e.Error()
			return
		}
		a.api, a.zones, a.phase = c, zones, "choose"
	})
	return nil
}

// No create/update call may run until the administrator has reviewed the
// exact checked name. DNS is checked again at each point of mutation.
func (m *Manager) checkDomainLocked(a *setup, j journal) {
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	a.phase, a.problem, a.cancel, a.preview = "checking", "", cancel, nil
	api := a.api
	m.jobs.Go(func() {
		defer cancel()
		_, e := api.checkDNS(ctx, j)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.oauth != a {
			return
		}
		a.phase = "choose"
		if e == nil {
			a.preview = &j
			return
		}
		a.problem = e.Error()
		if errors.Is(e, ErrAccess) {
			a.phase = "failed"
			a.api = cloud{}
		}
	})
}

func (m *Manager) createLocked(a *setup, j journal) {
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	a.phase, a.problem, a.cancel = "creating", "", cancel
	api := a.api
	m.jobs.Go(func() {
		defer cancel()
		secret, e := api.provision(ctx, j, func(progress journal) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.oauth != a || ctx.Err() != nil {
				return ErrAccess
			}
			cfg := m.settings
			cfg.Partial = &progress
			return m.saveLocked(cfg)
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.oauth != a {
			return
		}
		if e == nil {
			next := settings{Host: j.Host, AuthDomain: m.settings.AuthDomain, ClientID: a.clientID, Secret: secret, Enabled: true}
			if j.Host == "" {
				next.Managed = m.settings.Partial
			}
			e = m.saveLocked(next)
		}
		if e == nil {
			if j.Host == "" {
				a.phase = "choose"
				a.preview = nil
			} else {
				m.oauth = nil
			}
			return
		}
		a.phase = "choose"
		a.preview = nil
		a.problem = e.Error()
		if errors.Is(e, ErrAccess) {
			a.phase = "failed"
			a.api = cloud{}
		}
	})
}

func WebCallback(origin string) string { return validateCallback(origin) }
func (m *Manager) Callback(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// This endpoint has no other privilege. Strict cookies need not survive
	// the redirect. Only the initiating authenticated session can confirm.
	if m.closing || m.oauth == nil || m.oauth.redirect == DesktopCallback || m.oauth.redirect != m.oauth.direct || m.finishLocked(r.URL.Query().Get("code"), r.URL.Query().Get("state")) != nil {
		http.Error(w, "此授权请求已取消或失效，请返回 SyncCat。", http.StatusBadRequest)
		return
	}
	_, _ = w.Write([]byte("已收到 Cloudflare 授权，请关闭此页并返回 SyncCat 选择域名。"))
}

func (m *Manager) Disable() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.settings.Enabled {
		return nil
	}
	next := m.settings
	next.Enabled = false
	return m.saveLocked(next)
}
