package tunnel

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	originAddr  = "127.0.0.1:17681"
	metricsAddr = "127.0.0.1:17683"
)

func (m *Manager) Run(ctx context.Context) {
	defer func() {
		m.mu.Lock()
		m.closing = true
		if m.oauth != nil && m.oauth.cancel != nil {
			m.oauth.cancel()
		}
		m.oauth = nil
		m.mu.Unlock()
		m.jobs.Wait()
	}()
	expire := time.NewTicker(30 * time.Second)
	defer expire.Stop()
	var cancel context.CancelFunc
	var done chan struct{}
	var current uint64
	refresh := func() {
		m.mu.Lock()
		cfg, gen := m.settings, m.generation
		m.mu.Unlock()
		if done != nil && gen == current {
			return
		}
		if cancel != nil {
			cancel()
			<-done
			done = nil
			cancel = nil
		}
		if !cfg.Enabled {
			return
		}
		current = gen
		var work context.Context
		work, cancel = context.WithCancel(ctx)
		done = make(chan struct{})
		go func(done chan struct{}) { defer close(done); m.serve(work, gen, cfg) }(done)
	}
	refresh()
	for {
		select {
		case <-ctx.Done():
			if cancel != nil {
				cancel()
				<-done
			}
			return
		case <-m.wake:
			refresh()
		case <-expire.C:
			m.mu.Lock()
			m.expireLocked()
			m.mu.Unlock()
		}
	}
}
func (m *Manager) update(gen uint64, h health) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if gen == m.generation {
		m.runtime = h
	}
}
func (m *Manager) serve(ctx context.Context, gen uint64, cfg settings) {
	for ctx.Err() == nil {
		reason := m.once(ctx, gen, cfg)
		if ctx.Err() != nil {
			return
		}
		m.update(gen, health{notice: reason})
		select {
		case <-ctx.Done():
			return
		case <-m.probe:
		case <-time.After(20 * time.Second):
		}
	}
}
func (m *Manager) ingress(gen uint64, host, proof string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		current := m.generation == gen && m.settings.Enabled
		space := m.settings.Domains[strings.ToLower(r.Host)]
		bound := space != "" || host != "" && strings.EqualFold(r.Host, host) && m.cfg.Scope == nil
		m.mu.Unlock()
		if !current || !bound || r.Header.Get("X-Forwarded-Proto") != "https" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/.well-known/synccat-share" && r.Method == "GET" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-SyncCat-Instance", proof)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if m.cfg.Scope != nil {
			r = r.WithContext(m.cfg.Scope(r.Context(), space))
		}
		m.cfg.Public.ServeHTTP(w, r)
	})
}

func (m *Manager) once(ctx context.Context, gen uint64, cfg settings) string {
	l, e := net.Listen("tcp4", originAddr)
	if e != nil {
		return "专用分享端口不可用，请检查 17681 端口。"
	}
	defer l.Close()
	// A fresh, unpredictable marker proves the public hostname actually
	// reaches this instance, even if DNS points at another SyncCat server.
	proof := token()
	h := m.ingress(gen, cfg.Host, proof)
	work, stop := context.WithCancel(ctx)
	defer stop()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 3 * time.Minute, WriteTimeout: 4 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0), BaseContext: func(net.Listener) context.Context { return work }}
	serving := make(chan error, 1)
	go func() { serving <- srv.Serve(l) }()
	defer srv.Close()
	f, e := os.CreateTemp(m.cfg.Dir, ".run-*")
	if e != nil {
		return "无法准备隧道运行凭据。"
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(cfg.Secret)
	if f.Close() != nil || e != nil {
		return "无法准备隧道运行凭据。"
	}
	cmd := exec.CommandContext(work, m.cfg.Binary, "tunnel", "--no-autoupdate", "--metrics", metricsAddr, "run", "--token-file", f.Name())
	configureCommand(cmd)
	cmd.Dir = m.cfg.Dir
	cmd.Env = []string{"HOME=" + m.cfg.Dir, "PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if cmd.Start() != nil {
		return "连接程序不可用，请检查镜像中的 cloudflared。"
	}
	child := make(chan struct{})
	go func() { _ = cmd.Wait(); close(child) }()
	defer func() { stop(); <-child }()
	hstate := health{running: true, notice: "正在连接 Cloudflare。"}
	m.update(gen, hstate)
	poll := time.NewTicker(5 * time.Second)
	defer poll.Stop()
	for {
		force := false
		select {
		case <-serving:
			return "外部入口已停止，正在重试。"
		case <-child:
			return "连接程序已退出，请检查隧道凭据和网络，稍后自动重试。"
		case <-work.Done():
			return ""
		case <-poll.C:
		case <-m.probe:
			force = true
		}
		was := hstate.connected
		hstate.connected = ready(work)
		if !hstate.connected {
			hstate = health{running: true, notice: "隧道未连接，请核对凭据、出站网络和 17683 端口。"}
		} else if force || !was || time.Since(time.UnixMilli(hstate.checked)) > time.Minute {
			if cfg.Host == "" {
				m.mu.Lock()
				domains := m.settings.Domains
				m.mu.Unlock()
				checks := map[string]health{}
				for domain := range domains {
					if work.Err() != nil {
						return ""
					}
					reachable, isolated := inspect(work, domain, proof)
					checks[domain] = health{reachable: reachable, isolated: isolated, checked: time.Now().UnixMilli()}
				}
				m.mu.Lock()
				if m.generation == gen {
					m.checks = checks
				}
				m.mu.Unlock()
				hstate.checked = time.Now().UnixMilli()
				hstate.notice = "隧道已连接，可在空间中分配域名。"
				m.update(gen, hstate)
				continue
			}
			hstate.reachable, hstate.isolated = inspect(work, cfg.Host, proof)
			hstate.checked = time.Now().UnixMilli()
			switch {
			case !hstate.reachable:
				hstate.notice = "隧道已连接，域名尚未到达本机。请核对 DNS、HTTPS 和路由。"
			case !hstate.isolated:
				hstate.notice = "入口隔离检查未通过，请检查域名路由。"
			default:
				hstate.notice = ""
			}
		}
		m.update(gen, hstate)
	}
}

func ready(ctx context.Context) bool {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 2 * time.Second, CheckRedirect: noRedirect}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+metricsAddr+"/ready", nil)
	res, e := client.Do(req)
	if e != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// Never follow redirects, proxy settings or a DNS rebind into a private
// service. The external check carries neither cookies nor credentials.
func externalDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil || port != "443" {
		return nil, ErrInvalid
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return nil, ErrInvalid
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			continue
		}
		var d net.Dialer
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, ErrInvalid
}
func inspect(ctx context.Context, host, proof string) (bool, bool) {
	check, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	transport := &http.Transport{DialContext: externalDial}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: noRedirect, Timeout: 5 * time.Second}
	get := func(path string, status int, marker bool) bool {
		req, e := http.NewRequestWithContext(check, "GET", "https://"+host+path, nil)
		if e != nil {
			return false
		}
		resp, e := client.Do(req)
		if e != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == status && (!marker || resp.Header.Get("X-SyncCat-Instance") == proof)
	}
	if !get("/.well-known/synccat-share", 204, true) {
		return false, false
	}
	return true, get("/mcp", 401, false) && get("/api/status", 404, false) && get("/api/console/workspace", 404, false)
}

func cleanRuntime(dir string) {
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if !f.IsDir() && (strings.HasPrefix(f.Name(), ".run-") || strings.HasPrefix(f.Name(), ".settings-")) {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}
