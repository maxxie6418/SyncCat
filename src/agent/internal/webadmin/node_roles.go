package webadmin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"synccat/agent/internal/sharing"
	"synccat/agent/internal/tunnel"
)

type RoleRequest struct {
	Op       string `json:"op"`
	Target   string `json:"target"`
	Ticket   string `json:"ticket"`
	Accepted bool   `json:"accepted"`
	Username string `json:"username"`
	Password string `json:"password"`
}
type RoleView struct {
	sharing.Impact
	Role         string `json:"role"`
	Tunnel       bool   `json:"tunnel"`
	Ticket       string `json:"ticket,omitempty"`
	Problem      string `json:"problem,omitempty"`
	NeedsAccount bool   `json:"needsAccount,omitempty"`
}
type preview struct {
	view           RoleView
	at             time.Time
	ticket, target string
}
type NodeRoles struct {
	mu           sync.RWMutex
	c            *Console
	ctx          context.Context
	origin, path string
	desktop      bool
	credentials  *auth
	host         *SharingHost
	cancel       context.CancelFunc
	done         chan struct{}
	previews     map[string]preview
	problem      string
	now          func() time.Time
}

var errRole = errors.New("节点身份切换失败，请检查私有存储和端口后重试。")

func (c *Console) InitRoles(ctx context.Context, origin string, desktop bool) {
	c.Roles = &NodeRoles{c: c, ctx: ctx, origin: origin, path: filepath.Join(c.State, "node-role"), desktop: desktop, previews: map[string]preview{}, now: time.Now}
}
func (c *Console) host() (*SharingHost, func()) {
	if c.Roles == nil {
		return c.Sharing, func() {}
	}
	c.Roles.mu.RLock()
	return c.Roles.host, c.Roles.mu.RUnlock
}
func (n *NodeRoles) save(role string) error {
	f, e := os.CreateTemp(n.c.State, ".role-*")
	if e != nil {
		return errRole
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(role)
	syncErr := f.Sync()
	if f.Close() != nil || e != nil || syncErr != nil || os.Rename(f.Name(), n.path) != nil {
		return errRole
	}
	return nil
}
func (n *NodeRoles) Restore() {
	n.mu.Lock()
	defer n.mu.Unlock()
	b, e := os.ReadFile(n.path)
	if errors.Is(e, os.ErrNotExist) || e == nil && string(b) == "normal" {
		return
	}
	if e != nil || string(b) != "service" && string(b) != "closing" {
		n.problem = "身份记录不可读，已暂停托管。请检查节点私有目录。"
		return
	}
	if string(b) == "closing" {
		if n.finishClose() != nil {
			n.problem = "关闭未完成，请重试。"
		}
	} else if n.start(true, RoleRequest{}) != nil {
		n.problem = "服务启动失败，请检查端口和存储，重启后重试。"
	}
}
func (n *NodeRoles) account() string { return filepath.Join(n.c.State, "hosting-admin.json") }
func (n *NodeRoles) start(restore bool, q RoleRequest) error {
	if n.ctx.Err() != nil {
		return errRole
	}
	if os.Getenv("SYNCCAT_SHARING_LAN") == "1" {
		l, e := net.Listen("tcp4", ":"+sharingPeerPort)
		if e != nil {
			return errRole
		}
		l.Close()
	}
	ctx, cancel := context.WithCancel(n.ctx)
	var h *SharingHost
	if n.c.openHost(ctx, n.origin, &h) != nil {
		cancel()
		return errRole
	}
	ok := false
	defer func() {
		if !ok {
			cancel()
			h.Close()
		}
	}()
	// A first opt-in must never publish a development installation's grants.
	if !restore && (h.tunnel.Disable() != nil || h.store.RevokeHost() != nil) {
		return errRole
	}
	if n.desktop {
		value, e := rand.Int(rand.Reader, big.NewInt(1000000))
		if e != nil {
			return errRole
		}
		code := fmt.Sprintf("%06d", value)
		a, e := openAuth(n.account(), code)
		if e != nil {
			return errRole
		}
		if a.state.MustChange {
			if restore {
				return errRole
			}
			id, _, e := a.activate(code, q.Username, q.Password)
			if e != nil {
				return e
			}
			a.logout(id)
		}
		h.credentials = a
	} else {
		h.credentials = n.credentials
	}
	if h.credentials == nil {
		return errRole
	}
	if !restore && n.save("service") != nil {
		return errRole
	}
	ok = true
	n.host = h
	n.cancel = cancel
	n.done = make(chan struct{})
	n.problem = ""
	go func(done chan struct{}) { defer close(done); h.Run(ctx) }(n.done)
	return nil
}
func (n *NodeRoles) stop() {
	if n.host != nil {
		n.cancel()
		<-n.done
		n.host.Close()
		n.host = nil
	}
}
func (n *NodeRoles) Close() { n.mu.Lock(); defer n.mu.Unlock(); n.stop() }
func (n *NodeRoles) finishClose() error {
	n.stop()
	var h *SharingHost
	if n.c.openHost(n.ctx, n.origin, &h) != nil {
		return errRole
	}
	defer h.Close()
	if h.tunnel.Disable() != nil || h.store.RevokeHost() != nil || n.save("normal") != nil {
		return errRole
	}
	n.problem = ""
	return nil
}
func (n *NodeRoles) view() (RoleView, error) {
	v := RoleView{Role: "normal", Problem: n.problem, Impact: sharing.Impact{Spaces: []string{}}}
	if n.desktop {
		v.NeedsAccount, _ = NeedsActivation(n.account())
	}
	if n.host != nil {
		v.Role = "service"
		var e error
		v.Impact, e = n.host.store.Impact()
		if e != nil {
			return v, errRole
		}
		status := n.host.tunnel.PublicStatus()
		v.Tunnel = status.Enabled
		v.Fingerprint += ":" + status.Host
	} else if n.problem != "" {
		v.Role = "blocked"
	}
	return v, nil
}
func (n *NodeRoles) control(owner string, q RoleRequest) (RoleView, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	v, e := n.view()
	if e != nil || q.Op == "status" {
		return v, e
	}
	if q.Op == "retry" && v.Role == "blocked" {
		data, e := os.ReadFile(n.path)
		if e != nil || string(data) != "closing" || n.finishClose() != nil {
			return v, errRole
		}
		return n.view()
	}
	if owner == "" || !(v.Role == "normal" && q.Target == "service" || v.Role == "service" && q.Target == "normal") {
		return v, sharing.ErrDenied
	}
	now := n.now()
	if q.Op == "preview" {
		for key, p := range n.previews {
			if now.Sub(p.at) > 5*time.Minute {
				delete(n.previews, key)
			}
		}
		token := randomPeerID()
		n.previews[owner] = preview{v, now, token, q.Target}
		v.Ticket = token
		return v, nil
	}
	p, found := n.previews[owner]
	if q.Op != "commit" || !found || q.Ticket != p.ticket || q.Target != p.target || !q.Accepted || now.Sub(p.at) < 3*time.Second {
		return v, sharing.ErrDenied
	}
	delete(n.previews, owner)
	if now.Sub(p.at) > 5*time.Minute || !reflect.DeepEqual(v, p.view) {
		return v, errors.New("影响范围已变化或确认已过期，请重新确认。")
	}
	clear(n.previews)
	if q.Target == "service" {
		e = n.start(false, q)
	} else if e = n.save("closing"); e == nil {
		n.problem = "关闭未完成，请重试。"
		e = n.finishClose()
	}
	if e != nil {
		return v, e
	}
	return n.view()
}
func (n *NodeRoles) httpRole(w http.ResponseWriter, r *http.Request) {
	var q RoleRequest
	if !readJSON(w, r, &q) {
		return
	}
	v, e := n.control(ownerKey(cookie(r)), q)
	if e != nil {
		consoleError(w, 409, e)
		return
	}
	writeJSON(w, 200, v)
}
func (c *Console) DesktopSharing(ctx context.Context, d *SharingDesk, q SharingRequest) (any, error) {
	if q.Op == "node-role" && q.Role != nil {
		return c.Roles.control("desktop", *q.Role)
	}
	if q.Role != nil {
		return nil, sharing.ErrDenied
	}
	if q.Device != "" {
		return d.Control(ctx, q)
	}
	h, release := c.host()
	defer release()
	if h == nil || q.Tunnel != nil && q.Tunnel.Op == "callback" {
		return nil, sharing.ErrDenied
	}
	var v SharingResult
	var e error
	if q.Op == "node-tunnel" && q.Tunnel != nil {
		v, e = h.nodeTunnel(*q.Tunnel, "desktop", tunnel.DesktopCallback)
	} else {
		v, e = h.handle(ctx, q, "desktop", tunnel.DesktopCallback)
	}
	if e == nil && q.Tunnel != nil && q.Tunnel.Op == "authorize" {
		e = d.startCallback(q, v.Tunnel.URL)
		if e != nil {
			_, _ = h.tunnel.Command("desktop", tunnel.DesktopCallback, tunnel.Request{Op: "cancel"})
		}
	}
	return v, e
}

// Use a separate peer nonce per local Web session. Never forward its cookie.
func (n *NodeRoles) remote(w http.ResponseWriter, r *http.Request, q SharingRequest, session string, verified bool) {
	if q.Role != nil {
		consoleError(w, 403, sharing.ErrDenied)
		return
	}
	if !verified && q.Op != "status" && q.Op != "logout" {
		consoleError(w, 428, sharing.ErrVerify)
		return
	}
	if q.Tunnel != nil && (q.Tunnel.Op == "authorize" || q.Tunnel.Op == "callback") {
		consoleError(w, 403, sharing.ErrDenied)
		return
	}
	d := SharingDesk{console: n.c, nonces: map[string]string{deskKey(q.Space, q.Device): ownerKey(session + ":" + q.Device + ":" + q.Space)[:43]}}
	client, e := d.connect(r.Context(), q.Space, q.Device)
	if e != nil {
		consoleError(w, 503, errSharingOffline)
		return
	}
	defer client.close()
	if !verified && q.Op != "logout" {
		client.nonce = randomPeerID()
	}
	if q.Op == "open" || q.Op == "local-directories" {
		consoleError(w, 403, sharing.ErrDenied)
		return
	}
	v, e := client.control(r.Context(), q)
	sharingResponse(w, v, e)
}
