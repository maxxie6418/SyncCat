package webadmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"synccat/agent/internal/sharing"
	"synccat/agent/internal/syncthing"
	"synccat/agent/internal/tunnel"
)

type queuedControl struct {
	Request SharingRequest
	Until   time.Time
}
type SharingDesk struct {
	console  *Console
	nonces   map[string]string
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	tasks    sync.WaitGroup
	mu       sync.Mutex
	pending  map[string]queuedControl
	last     map[string]SharingResult
	local    map[string]sharing.MirrorStatus
	unlocked map[string]time.Time
	delivery map[string]string
	callback context.CancelFunc
}

func randomPeerID() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (c *Console) StartSharingDesk(ctx context.Context) *SharingDesk {
	work, cancel := context.WithCancel(ctx)
	d := &SharingDesk{console: c, nonces: make(map[string]string), ctx: work, cancel: cancel, wake: make(chan struct{}, 1), pending: map[string]queuedControl{}, last: map[string]SharingResult{}, local: map[string]sharing.MirrorStatus{}}
	d.unlocked = make(map[string]time.Time)
	d.delivery = make(map[string]string)
	d.loadRevocations()
	d.tasks.Go(d.run)
	return d
}
func (d *SharingDesk) Close() { d.cancel(); d.tasks.Wait() }
func (d *SharingDesk) refresh() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}
func deskKey(space, device string) string { return space + "\x00" + device }
func (d *SharingDesk) spaces(ctx context.Context) (result []syncthing.SharingSpace, e error) {
	e = d.console.sharingGate(ctx, func(check context.Context) error {
		var err error
		result, err = d.console.Manager.SharingSpaces(check)
		return err
	})
	return
}
func (d *SharingDesk) mirror(sp syncthing.SharingSpace, device string) sharing.Mirror {
	return sharing.Mirror{Space: sp.ID, Host: device, Marker: sp.Root, State: filepath.Join(d.console.State, "sharing-client")}
}
func (d *SharingDesk) sessionID(key string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.nonces == nil {
		d.nonces = map[string]string{}
	}
	if d.nonces[key] == "" {
		d.nonces[key] = randomPeerID()
	}
	return d.nonces[key]
}

// The local lock must work even while NAS connectivity is lost. A later
// reconnect uses a fresh nonce and cannot pick up the old administrator.
func (d *SharingDesk) lock(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.nonces, key)
	delete(d.unlocked, key)
	if d.pending[key].Request.Op == "share" {
		delete(d.pending, key)
	}
	if r, ok := d.last[key]; ok {
		r.Admin = false
		r.Directory, r.Expires, r.Read, r.Invalid = "", 0, []string{}, nil
		d.last[key] = r
	}
}

func (d *SharingDesk) saveResult(q SharingRequest, r SharingResult) SharingResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := deskKey(q.Space, q.Device)
	// Never cache one-time codes, admin credentials or OAuth results.
	if q.Op == "login" && r.Admin {
		d.unlocked[key] = time.Now().Add(5 * time.Minute)
	}
	if !r.Admin {
		delete(d.unlocked, key)
	}
	if q.Op == "share" || q.Op == "revoke" {
		delete(d.delivery, key)
	}
	cached := r
	cached.Selected = ""
	cached.Entries, cached.History, cached.Trash, cached.Clients = nil, nil, nil, nil
	cached.Invitation, cached.LinkID, cached.TrashVersion = "", "", ""
	cached.Tunnel = tunnel.Status{Host: r.Tunnel.Host, Configured: r.Tunnel.Configured, Ingress: tunnel.Origin}
	d.last[key] = cached
	if local, ok := d.local[key]; ok {
		r.Local = &local
	}
	d.withDelivery(key, &r)
	return r
}
func (d *SharingDesk) offline(q SharingRequest) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := deskKey(q.Space, q.Device)
	cached, ok := d.last[key]
	if !ok {
		_, hasWork := d.local[key]
		_, hasRevoke := d.pending[key]
		if !hasWork && !hasRevoke {
			return nil, errSharingOffline
		}
		cached = SharingResult{View: sharing.View{Space: q.Space, Created: hasWork, Limit: sharing.DefaultLimit, LinkState: "off", Read: []string{}}, Device: q.Device}
	}
	if !d.unlocked[key].After(time.Now()) {
		cached.Admin = false
		cached.Directory, cached.Expires, cached.Read, cached.Invalid = "", 0, []string{}, nil
	}
	if q.Op == "share" || q.Op == "revoke" {
		if !cached.Admin || cached.Revision != q.Revision {
			return nil, sharing.ErrVerify
		}
		// A queued share password stays only in memory. An expired login requires
		// verification again before the host will commit the operation.
		if _, exists := d.pending[key]; exists {
			return nil, errors.New("仍有授权请求待确认，请先刷新。")
		}
		q.Username, q.AdminPassword, q.Tunnel = "", "", nil
		if q.Op == "revoke" {
			q.Command = sharing.Command{Space: q.Space, Op: q.Op, RequestID: q.RequestID, Revision: q.Revision}
		}
		job := queuedControl{Request: q}
		if q.Op == "share" {
			job.Until = time.Now().Add(10 * time.Minute)
		}
		delete(d.delivery, key)
		d.pending[key] = job
		if q.Op == "revoke" && d.storeRevocations() != nil {
			delete(d.pending, key)
			return nil, errors.New("待撤销请求未能保存，原链接可能仍有效。请在托管节点上撤销。")
		}
		d.refresh()
	} else if q.Op != "status" && q.Op != "logout" {
		return nil, errSharingOffline
	}
	cached.Offline = true
	if local, found := d.local[key]; found {
		cached.Local = &local
	}
	d.withDelivery(key, &cached)
	return cached, nil
}
func (d *SharingDesk) Control(ctx context.Context, q SharingRequest) (any, error) {
	if q.Space == "" || q.Device == "" || len(q.Space) > 256 || len(q.Device) > 100 {
		return nil, sharing.ErrInput
	}
	key := deskKey(q.Space, q.Device)
	if q.Op == "local-directories" {
		return d.localDirectories(ctx, q)
	}
	if q.Op == "open" {
		spaces, e := d.spaces(ctx)
		if e != nil {
			return nil, sharing.ErrDenied
		}
		for _, sp := range spaces {
			if sp.ID == q.Space && slices.Contains(sp.Peers, q.Device) {
				return d.mirror(sp, q.Device).Location()
			}
		}
		return nil, sharing.ErrDenied
	}
	if q.Op == "retry" {
		d.refresh()
		q.Op = "status"
	}
	if q.Op == "drop-pending" {
		d.mu.Lock()
		if !d.unlocked[key].After(time.Now()) {
			d.mu.Unlock()
			return nil, sharing.ErrVerify
		}
		e := d.dropLocked(key)
		d.mu.Unlock()
		if e != nil {
			return nil, e
		}
		q.Op = "status"
	}
	if q.Op == "share" {
		if !sharing.ValidPath(q.Path) {
			return nil, sharing.ErrPath
		}
		if q.Expected != "" && q.Expected != "local" {
			return nil, sharing.ErrInput
		}
		if q.Expected == "local" {
			var version string
			e := d.console.sharingGate(ctx, func(check context.Context) error {
				if !d.console.Manager.SharingMember(check, q.Space, q.Device) {
					return sharing.ErrDenied
				}
				name, err := d.console.localSpacePath(check, q.Space)
				if err != nil {
					return sharing.ErrPath
				}
				local, err := os.OpenRoot(name)
				if err != nil {
					return sharing.ErrPath
				}
				defer local.Close()
				if !sharing.MatchesDirectory(local, q.Space, q.Path, q.Pins[q.Path]) {
					return sharing.ErrChanged
				}
				version = d.console.Manager.ShareDirectoryVersion(check, q.Space, q.Path)
				return nil
			})
			if e != nil {
				return nil, e
			}
			if version == "" {
				return nil, errors.New("本机目录尚未完成索引，请扫描后再试。")
			}
			q.Expected = version
			q.Pins = nil
		}
	}
	if q.Op == "tunnel" && q.Tunnel != nil && q.Tunnel.Op == "callback" {
		return nil, sharing.ErrDenied
	}
	if !q.Inspect() {
		q.RequestID = randomPeerID()
		if q.Op == "share" {
			q.ID = sharing.PendingLink(q.RequestID, q.Space, q.Revision)
		}
	}
	client, e := d.connect(ctx, q.Space, q.Device)
	if q.Op == "logout" {
		d.lock(key)
	}
	if e != nil {
		if errors.Is(e, errSharingOffline) {
			return d.offline(q)
		}
		return nil, e
	}
	defer client.close()
	result, e := client.control(ctx, q)
	if e != nil {
		if errors.Is(e, errSharingOffline) {
			return d.offline(q)
		}
		return nil, e
	}
	if q.Op == "tunnel" && q.Tunnel != nil {
		if q.Tunnel.Op == "authorize" {
			if e = d.startCallback(q, result.Tunnel.URL); e != nil {
				q.Tunnel = &tunnel.Request{Op: "cancel"}
				_, _ = client.control(ctx, q)
				return nil, e
			}
		} else if q.Tunnel.Op == "cancel" || q.Tunnel.Op == "stop" {
			d.mu.Lock()
			if d.callback != nil {
				d.callback()
				d.callback = nil
			}
			d.mu.Unlock()
		}
	}
	result = d.saveResult(q, result)
	if !q.Inspect() || result.Pending != "" || result.Created && d.needsSync(key) {
		d.refresh()
	}
	return result, nil
}
func (d *SharingDesk) needsSync(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, found := d.local[key]
	return !found
}
func (d *SharingDesk) startCallback(q SharingRequest, address string) error {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.Host != "dash.cloudflare.com" || u.Path != "/oauth2/auth" || u.User != nil || u.Query().Get("redirect_uri") != tunnel.DesktopCallback || u.Query().Get("state") == "" {
		return sharing.ErrDenied
	}
	local, _ := url.Parse(tunnel.DesktopCallback)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.callback != nil {
		d.callback()
	}
	listener, e := net.Listen("tcp4", local.Host)
	if e != nil {
		return errors.New("无法监听授权回调端口 53684，请检查端口占用。")
	}
	work, cancel := context.WithTimeout(d.ctx, 10*time.Minute)
	d.callback = cancel
	var once sync.Once
	srv := &http.Server{ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != "GET" || r.URL.Path != local.Path || r.Host != local.Host || r.URL.Query().Get("state") != u.Query().Get("state") {
			http.NotFound(w, r)
			return
		}
		handled := false
		once.Do(func() {
			handled = true
			check, stop := context.WithTimeout(work, 15*time.Second)
			defer stop()
			request := SharingRequest{Device: q.Device, Command: sharing.Command{Op: "tunnel", Space: q.Space}, Tunnel: &tunnel.Request{Op: "callback", State: r.URL.Query().Get("state"), Code: r.URL.Query().Get("code")}}
			var e error
			if q.Device == "" {
				h, release := d.console.host()
				defer release()
				if h == nil {
					e = sharing.ErrDenied
				} else {
					_, e = h.tunnel.Command("desktop", tunnel.DesktopCallback, *request.Tunnel)
				}
			} else {
				client, err := d.connect(check, q.Space, q.Device)
				e = err
				if e == nil {
					defer client.close()
					_, e = client.control(check, request)
				}
			}
			if e != nil {
				http.Error(w, "授权未完成，请返回 SyncCat 重新授权。", 400)
			} else {
				_, _ = w.Write([]byte("已收到授权，请关闭此页并返回 SyncCat。"))
			}
			_ = http.NewResponseController(w).Flush()
			cancel()
		})
		if !handled {
			http.NotFound(w, r)
		}
	})
	d.tasks.Go(func() {
		defer cancel()
		stop := context.AfterFunc(work, func() { _ = srv.Close() })
		defer stop()
		_ = srv.Serve(listener)
	})
	return nil
}

func (d *SharingDesk) run() {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-timer.C:
		case <-d.wake:
		}
		d.retryPending()
		if d.scan() {
			timer.Reset(12 * time.Second)
		} else {
			timer.Reset(time.Minute)
		}
	}
}
func (d *SharingDesk) retryPending() {
	d.mu.Lock()
	jobs := make([]queuedControl, 0, len(d.pending))
	for key, job := range d.pending {
		if !job.Until.IsZero() && !job.Until.After(time.Now()) {
			delete(d.pending, key)
			d.delivery[key] = "授权等待超过 10 分钟，已停止重试。请核对托管节点状态后重新创建。"
			continue
		}
		if d.unlocked[key].After(time.Now()) {
			jobs = append(jobs, job)
		}
	}
	d.mu.Unlock()
	for _, job := range jobs {
		if d.ctx.Err() != nil {
			return
		}
		q := job.Request
		key := deskKey(q.Space, q.Device)
		ctx, cancel := context.WithTimeout(d.ctx, 12*time.Second)
		client, e := d.connect(ctx, q.Space, q.Device)
		if e == nil {
			d.mu.Lock()
			current := d.pending[key].Request.RequestID == q.RequestID
			d.mu.Unlock()
			if current {
				result, err := client.control(ctx, q)
				d.mu.Lock()
				if d.pending[key].Request.RequestID == q.RequestID {
					switch {
					case err == nil:
						if d.dropLocked(key) != nil {
							d.delivery[key] = "节点已受理，请核对并清除本机重试记录。"
						}
					case errors.Is(err, sharing.ErrVerify):
						delete(d.unlocked, key)
					case errors.Is(err, sharing.ErrConflict), errors.Is(err, sharing.ErrDenied):
						_ = d.dropLocked(key)
						d.delivery[key] = "权限或共享配置已变化，已停止重试。请核对当前链接。"
					case !errors.Is(err, errSharingOffline):
						d.delivery[key] = "托管节点尚未接受请求，请核对配置或取消重试。"
					}
				}
				d.mu.Unlock()
				if err == nil {
					d.saveResult(q, result)
				}
			}
			client.close()
		}
		cancel()
	}
}
func (d *SharingDesk) scan() bool {
	spaces, e := d.spaces(d.ctx)
	if e != nil {
		return false
	}
	active := false
	for _, sp := range spaces {
		if d.ctx.Err() != nil {
			return false
		}
		if sp.Root == "" {
			d.mu.Lock()
			for _, peer := range sp.Peers {
				d.local[deskKey(sp.ID, peer)] = sharing.MirrorStatus{State: "blocked", Message: "尚未确认本机 .syncCat 的归属或忽略规则，请先核对空间目录和忽略设置。"}
			}
			d.mu.Unlock()
			continue
		}
		pinned, e := d.mirror(sp, "").BoundHost()
		if e != nil {
			d.mu.Lock()
			for _, peer := range sp.Peers {
				d.local[deskKey(sp.ID, peer)] = sharing.MirrorStatus{State: "blocked", Message: "本机 AI 文件索引不可用，已暂停回传。请保留所有改稿。"}
			}
			d.mu.Unlock()
			continue
		}
		for _, peer := range sp.Peers {
			if pinned != "" && pinned != peer {
				continue
			}
			key := deskKey(sp.ID, peer)
			ctx, cancel := context.WithTimeout(d.ctx, 12*time.Second)
			client, e := d.connect(ctx, sp.ID, peer)
			var manifest sharing.Manifest
			if e == nil {
				manifest, e = client.Manifest(ctx)
			}
			cancel()
			if e != nil || !manifest.Ready {
				if client != nil {
					client.close()
				}
				if pinned == peer {
					d.mu.Lock()
					st := d.local[key]
					st.State = "pending"
					if st.Root == "" {
						st.Root = filepath.Join(sp.Root, sharing.WorkFolder)
					}
					st.Message = "等待托管节点确认，本机改稿已保留。"
					d.local[key] = st
					d.mu.Unlock()
					active = true
				}
				continue
			}
			mirror := d.mirror(sp, peer)
			d.mu.Lock()
			prev := d.local[key]
			prev.State = "syncing"
			d.local[key] = prev
			d.mu.Unlock()
			status := mirror.Sync(d.ctx, client, manifest)
			client.close()
			d.mu.Lock()
			d.local[key] = status
			d.mu.Unlock()
			active = true
			break
		}
	}
	return active
}

// Used by the private desktop directory picker. The server independently
// verifies its own grant before it can expose even one file.
func (d *SharingDesk) localDirectories(ctx context.Context, q SharingRequest) (sharing.View, error) {
	var root *os.Root
	e := d.console.sharingGate(ctx, func(check context.Context) error {
		if !d.console.Manager.SharingMember(check, q.Space, q.Device) {
			return sharing.ErrDenied
		}
		name, err := d.console.localSpacePath(check, q.Space)
		if err != nil {
			return sharing.ErrPath
		}
		root, err = os.OpenRoot(name)
		if err != nil {
			return sharing.ErrPath
		}
		return nil
	})
	if e != nil {
		return sharing.View{}, e
	}
	defer root.Close()
	return sharing.DirectoryView(root, q.Space, q.Path)
}
