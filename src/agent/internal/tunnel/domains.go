package tunnel

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

// Domains is host -> space. Never mutate a map already returned to a caller.
func (m *Manager) domainLocked(a *setup, q Request) error {
	cfg := m.settings
	if q.Space == "" || cfg.Secret == "" {
		return errors.New("请先在服务节点的系统设置中接入 Tunnel。")
	}
	if a != nil && (a.phase == "creating" || a.phase == "checking") {
		return ErrAccess
	}
	if !m.hostAllowed(q.Host) {
		return ErrInvalid
	}
	cfg.Domains = maps.Clone(cfg.Domains)
	if cfg.Domains == nil {
		cfg.Domains = map[string]string{}
	}
	if q.Op == "unassign" {
		if cfg.Domains[q.Host] != q.Space {
			return ErrAccess
		}
		delete(cfg.Domains, q.Host)
		return m.saveLocked(cfg)
	}
	for host, space := range cfg.Domains {
		if host == q.Host || space == q.Space {
			return errors.New("域名或空间已有绑定，请先解除原分配。")
		}
	}
	if q.Op == "assign" {
		cfg.Domains[q.Host] = q.Space
		return m.saveLocked(cfg)
	}
	if cfg.Managed == nil || a == nil || a.phase != "choose" || a.api.access == "" {
		return errors.New("请在节点设置中登录 Cloudflare 后重试。")
	}
	j := *cfg.Managed
	z := slices.IndexFunc(a.zones, func(z Zone) bool {
		return z.ID == q.Zone && z.Account.ID == j.Account && strings.HasSuffix(q.Host, "."+z.Name) && labelRE.MatchString(strings.TrimSuffix(q.Host, "."+z.Name))
	})
	if z < 0 {
		return ErrInvalid
	}
	j.Host, j.Zone = q.Host, q.Zone
	ctx, cancel := context.WithTimeout(m.ctx, time.Minute)
	a.cancel, a.phase, a.problem = cancel, "creating", ""
	api := a.api
	m.jobs.Go(func() {
		defer cancel()
		e := api.publish(ctx, j)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.oauth != a {
			return
		}
		a.phase = "choose"
		if e == nil {
			cfg.Domains[q.Host] = q.Space
			e = m.saveLocked(cfg)
		}
		if e != nil {
			a.problem = e.Error()
		}
	})
	return nil
}

// Only add to a SyncCat-created tunnel. Keep unrelated provider settings intact
// and refuse wildcard, path-specific or foreign routes.
func (c cloud) publish(ctx context.Context, j journal) error {
	if !uuidRE.MatchString(j.ID) || !idRE.MatchString(j.Account) || !idRE.MatchString(j.Zone) || !validHost(j.Host) {
		return ErrInvalid
	}
	exists, e := c.checkDNS(ctx, j)
	if e != nil {
		return e
	}
	path := "/accounts/" + j.Account + "/cfd_tunnel/" + j.ID + "/configurations"
	var active struct {
		Config map[string]any `json:"config"`
	}
	if _, e = c.api(ctx, "GET", path, nil, &active); e != nil && !errors.Is(e, errMissing) {
		return e
	}
	cfg := active.Config
	if cfg == nil {
		cfg = map[string]any{}
	}
	routes, ok := cfg["ingress"].([]any)
	if !ok && cfg["ingress"] != nil {
		return errRoute
	}
	found := false
	for i, item := range routes {
		r, ok := item.(map[string]any)
		if !ok {
			return errRoute
		}
		if i == len(routes)-1 {
			if r["service"] != "http_status:404" || r["hostname"] != nil || r["path"] != nil {
				return errRoute
			}
			continue
		}
		host, _ := r["hostname"].(string)
		if !validHost(host) || r["service"] != Origin || r["path"] != nil {
			return errRoute
		}
		if host == j.Host {
			found = true
		}
	}
	if !found {
		if len(routes) == 0 {
			routes = []any{ingress{Service: "http_status:404"}}
		}
		cfg["ingress"] = slices.Insert(routes, len(routes)-1, any(ingress{Host: j.Host, Service: Origin}))
		if _, e = c.api(ctx, "PUT", path, map[string]any{"config": cfg}, nil); e != nil {
			return e
		}
	}
	if !exists {
		exists, e = c.checkDNS(ctx, j)
		if e != nil {
			return e
		}
		if !exists {
			_, e = c.api(ctx, "POST", "/zones/"+j.Zone+"/dns_records", map[string]any{"name": j.Host, "type": "CNAME", "content": j.ID + ".cfargotunnel.com", "proxied": true, "ttl": 1}, nil)
		}
	}
	return e
}

func (s Status) ForSpace(space string) Status {
	s.Host = ""
	for host, id := range s.Domains {
		if id == space {
			s.Host = host
			break
		}
	}
	if h, ok := s.checks[s.Host]; ok && s.Connected {
		s.Reachable, s.Isolated, s.Checked = h.reachable, h.isolated, h.checked
		s.Notice = ""
	}
	s.Domains = nil
	return s
}
