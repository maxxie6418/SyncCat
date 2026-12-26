package tailnet

import (
	"context"
	"errors"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"time"

	"synccat/agent/internal/network"
	"tailscale.com/ipn/ipnstate"
)

const (
	failureWindow = 30 * time.Second
	returnWindow  = 60 * time.Second
	routeCooldown = 120 * time.Second
)

// The preference is opt-in. It travels with this binding only. A LAN pin
// owns exactly one address list, and its original is journaled before PATCH.
type routePreference struct {
	Mode      string    `json:"mode"`
	LAN       string    `json:"lan,omitempty"`
	Original  []string  `json:"original,omitempty"`
	TrialFrom string    `json:"trialFrom,omitempty"`
	Held      string    `json:"held,omitempty"`
	Changed   time.Time `json:"changed,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}
type routeMemory struct {
	last               time.Time
	sample             network.RouteSample
	failed, ready      time.Time
	failures           int
	state, reason      string
	verified, physical bool
}

// ObserveRouteChanges records the same channel codes as a manual selection.
// Neither the private endpoint nor the selected peer's original addresses
// are sent to the observer.
func (m *Manager) ObserveRouteChanges(change func(time.Time, string, string, bool, bool)) {
	m.onRoute = change
}

func (m *Manager) automaticRoute(ctx context.Context, engine RouteEngine, device, target string) error {
	if m.onRoute != nil {
		m.onRoute(time.Now(), device, target, false, false)
	}
	err := m.SetRoute(ctx, engine, device, target)
	if m.onRoute != nil {
		m.onRoute(time.Now(), device, target, true, err != nil)
	}
	return err
}

func validPreference(b binding) bool {
	p := b.Preference
	if p == nil {
		return true
	}
	switch p.Mode {
	case "lan-native", "lan-tailnet", "auto-native", "auto-tailnet":
	default:
		return false
	}
	if p.LAN != "" {
		ip, e := netip.ParseAddrPort(p.LAN)
		if e != nil || !ip.Addr().IsPrivate() || ip.Port() == 0 || !strings.HasPrefix(p.Mode, "lan-") {
			return false
		}
	}
	if len(p.Original) > 0 && (p.LAN == "" || b.Route != nil && (p.Mode != "lan-tailnet" || !slices.Equal(b.Route.Native, bridgeAddress(p.LAN)))) {
		return false
	}
	return (p.TrialFrom == "" || p.TrialFrom == "native" || p.TrialFrom == "tailnet") &&
		(p.Held == "" || p.Held == "native" || p.Held == "tailnet")
}

func (m *Manager) CanRetryNative(device string) bool {
	return m.bindingError == nil && m.bindings[device].Route == nil
}

func (m *Manager) describeStrategy(device string, b binding, out *DeviceNetwork) {
	mem := m.strategy[device]
	if runtime.GOOS == "windows" || b.Preference != nil {
		out.LANEvidence = "未知"
	}
	if b.Route == nil && mem != nil && mem.verified && time.Since(mem.last) < 20*time.Second {
		out.LANEvidence = "已核对物理网卡、引擎 TCP 连接及收发增量"
		out.LANVerified = true
	}
	if p := b.Preference; p != nil {
		out.Strategy = p.Mode
		out.StrategyState = "等待观测"
		out.StrategyReason = p.Reason
		if mem != nil {
			if mem.state != "" {
				out.StrategyState = mem.state
			}
			if mem.reason != "" {
				out.StrategyReason = mem.reason
			}
		}
	}
}

func (m *Manager) ConfigureRoute(ctx context.Context, engine RouteEngine, device, mode string) error {
	manual := mode == "native" || mode == "tailnet"
	entry, bound := m.activeBinding(device)
	var endpoint string
	if !manual {
		if !bound || !validPreference(binding{Preference: &routePreference{Mode: mode}}) {
			return errors.New("请先绑定对端并选择支持的连接策略。")
		}
		if strings.HasPrefix(mode, "lan-") && runtime.GOOS != "windows" {
			return errors.New("当前环境无法核对物理局域网路径。")
		}
		_, paused, err := engine.PeerRouting(ctx, device)
		if err != nil {
			return err
		}
		if paused {
			return errors.New("请先恢复设备后再设置自动策略。")
		}
		info, err := m.DeviceNetwork(ctx, device)
		if err != nil || !info.Bound {
			return errors.New("请核对当前 Tailnet 授权和绑定。")
		}
		if mode == "lan-tailnet" {
			provider, ok := engine.(network.RouteProvider)
			if !ok || !info.LANVerified {
				return errors.New("请先在原生通道确认局域网连接和流量。")
			}
			mem := m.strategy[device]
			s, err := provider.RouteSample(ctx, device, mem.sample.LocalTCP)
			if err != nil || !s.Shared || !s.Connected || s.Paused || s.LocalTCP == "" || s.LocalTCP != mem.sample.LocalTCP ||
				!s.Started.Equal(mem.sample.Started) || s.Bytes < mem.sample.Bytes {
				return errors.New("局域网连接已变化，请重新核对。")
			}
			endpoint = s.LocalTCP
		}
	}
	if bound && entry.Preference != nil {
		if err := m.releaseLAN(ctx, engine, device); err != nil {
			return err
		}
		entry = m.bindings[device]
		entry.Preference = nil
		if err := m.saveBinding(device, &entry); err != nil {
			return err
		}
		delete(m.strategy, device)
	}
	if manual {
		return m.SetRoute(ctx, engine, device, mode)
	}
	// The first LAN observation must come from an authenticated native
	// connection. Do not dial an IP learned from discovery as if it were proof.
	target := "native"
	if mode == "auto-tailnet" {
		target = "tailnet"
	}
	from := m.SelectedRoute(device)
	if from != target {
		if err := m.automaticRoute(ctx, engine, device, target); err != nil {
			return err
		}
	}
	entry = m.bindings[device]
	entry.Preference = &routePreference{Mode: mode, Reason: "已按用户选择启用，等待核对实际连接。"}
	entry.InvitePending = false
	if endpoint != "" {
		return m.pinLAN(ctx, engine, device, endpoint, entry)
	}
	if err := m.saveBinding(device, &entry); err != nil {
		if from != target {
			_ = m.automaticRoute(ctx, engine, device, from)
		}
		return err
	}
	return nil
}

// LAN routing only changes this peer's outgoing address list. It never
// disables discovery for another peer or treats inbound traffic as blocked.
func (m *Manager) pinLAN(ctx context.Context, engine RouteEngine, device, endpoint string, entry binding) error {
	if entry.Route != nil || entry.Preference == nil {
		return errPolicyBusy
	}
	p := *entry.Preference
	if len(p.Original) != 0 {
		return errPolicyBusy
	}
	original, paused, err := engine.PeerRouting(ctx, device)
	if err != nil || paused || len(original) == 0 {
		return errPolicyBusy
	}
	desired := bridgeAddress(endpoint)
	if !slices.Contains(original, "dynamic") && !slices.Contains(original, desired[0]) {
		return errors.New("固定地址未允许此局域网路径。")
	}
	p.LAN = endpoint
	p.Original = slices.Clone(original)
	entry.Preference = &p
	if !validPreference(entry) {
		return errPolicyBusy
	}
	if err = m.saveBinding(device, &entry); err != nil {
		return err
	}
	if err = engine.WritePeerRouting(ctx, device, desired, nil); err != nil {
		_ = m.releaseLAN(ctx, engine, device)
		return err
	}
	return nil
}

func (m *Manager) releaseLAN(ctx context.Context, engine RouteEngine, device string) error {
	entry := m.bindings[device]
	if entry.Preference == nil || len(entry.Preference.Original) == 0 {
		return nil
	}
	p := *entry.Preference
	// When Tailnet is the fallback, keep the pinned LAN endpoint as the
	// sole native restore target until the user explicitly leaves this mode.
	if entry.Route != nil {
		r := *entry.Route
		if !slices.Equal(r.Native, bridgeAddress(p.LAN)) {
			return errPolicyBusy
		}
		r.Native, p.Original = p.Original, nil
		entry.Route, entry.Preference = &r, nil
		return m.saveBinding(device, &entry)
	}
	addresses, _, err := engine.PeerRouting(ctx, device)
	if err != nil {
		return err
	}
	// A later manual/external edit takes precedence over an old journal.
	if slices.Equal(addresses, bridgeAddress(p.LAN)) {
		if err = engine.WritePeerRouting(ctx, device, p.Original, nil); err != nil {
			return err
		}
	}
	p.Original = nil
	entry.Preference = &p
	if p.Mode == "lan-tailnet" {
		entry.Preference = nil
	}
	return m.saveBinding(device, &entry)
}

var errPolicyBusy = errors.New("当前无法安全切换通道。")

func (m *Manager) updateStrategies(ctx context.Context, engine RouteEngine, peers []string) {
	observer, ok := engine.(network.RouteProvider)
	if !ok {
		return
	}
	now := time.Now()
	var status *ipnstate.Status
	var passive []string
	readStatus := false
	for device, entry := range m.bindings {
		if ctx.Err() != nil {
			return
		}
		if entry.Preference == nil && (runtime.GOOS != "windows" || entry.Route != nil) || m.autoBlocked[device] || !slices.Contains(peers, device) {
			continue
		}
		if entry.Route != nil && (entry.Route.Restore || entry.Route.Resume || entry.Route.Pending) {
			continue
		}
		if m.strategy == nil {
			m.strategy = make(map[string]*routeMemory)
		}
		mem := m.strategy[device]
		if mem == nil {
			mem = &routeMemory{}
			m.strategy[device] = mem
		}
		if now.Sub(mem.last) < 5*time.Second {
			continue
		}
		if entry.Preference == nil {
			passive = append(passive, device)
			continue
		}
		sample, err := observer.RouteSample(ctx, device, entry.Preference.LAN)
		if err != nil {
			*mem = routeMemory{last: now, state: "观测暂不可用"}
			continue
		}
		available := false
		if !readStatus {
			status, _ = m.peerStatus(ctx)
			readStatus = true
		}
		if status != nil {
			scope, active := scopeOf(status)
			peer := knownPeer(status, entry.Node)
			available = active && scope == entry.Scope && peer != nil && peer.Online
		}
		if ctx.Err() != nil {
			return
		}
		m.considerRoute(ctx, engine, device, sample, available, now)
	}
	if lan, ok := engine.(network.LANProvider); ok && len(passive) > 0 && ctx.Err() == nil {
		samples, err := lan.LANSamples(ctx, passive)
		for _, device := range passive {
			if err != nil {
				*m.strategy[device] = routeMemory{last: now}
				continue
			}
			m.strategy[device].observe(samples[device], now)
		}
	}
}

func (mem *routeMemory) reset(state string) {
	mem.state = state
	mem.failed, mem.ready = time.Time{}, time.Time{}
	mem.failures = 0
}

func routeConfirmed(sample network.RouteSample, route string) bool {
	if !sample.Connected {
		return false
	}
	if route == "tailnet" {
		return sample.Channel == "tailnet"
	}
	return sample.Channel == "tcp" || sample.Channel == "quic" || sample.Channel == "relay"
}

func (mem *routeMemory) observe(s network.RouteSample, now time.Time) {
	if now.Sub(mem.last) > 20*time.Second {
		*mem = routeMemory{}
	}
	previous := mem.sample
	mem.last, mem.sample = now, s
	sameConnection := !s.Paused && s.Connected && s.Channel == "tcp" && !s.Started.IsZero() && s.Started.Equal(previous.Started) &&
		s.PhysicalLocal == previous.PhysicalLocal && s.PhysicalPeer == previous.PhysicalPeer
	mem.verified = sameConnection && s.LocalTCP != "" && s.LocalTCP == previous.LocalTCP && (s.Bytes > previous.Bytes || mem.verified && s.Bytes == previous.Bytes)
	mem.physical = sameConnection && physicalPair(s) && (s.Bytes > previous.Bytes || mem.physical && s.Bytes == previous.Bytes)
}

func (m *Manager) considerRoute(ctx context.Context, engine RouteEngine, device string, s network.RouteSample, tailReady bool, now time.Time) {
	mem := m.strategy[device]
	entry := m.bindings[device]
	p := *entry.Preference
	current := m.SelectedRoute(device)
	mem.observe(s, now)
	if s.Paused || !s.Shared {
		mem.reset("设备已暂停或没有活动共享")
		mem.verified = false
		return
	}
	addresses, paused, err := engine.PeerRouting(ctx, device)
	if err != nil || paused {
		mem.reset("设备状态待核对")
		return
	}
	if entry.Route != nil && !entry.Route.owns(addresses) || entry.Route == nil && len(p.Original) > 0 && !slices.Equal(addresses, bridgeAddress(p.LAN)) {
		// The journal may have been written immediately before a crash.
		// Do not overwrite a newly supplied address or keep retrying it.
		entry.Preference = nil
		_ = m.saveBinding(device, &entry)
		delete(m.strategy, device)
		return
	}
	modeLAN := strings.HasPrefix(p.Mode, "lan-")
	pinned := current == "native" && len(p.Original) != 0
	nativeReady := s.NativeAvailable || routeConfirmed(s, "native")
	if entry.Route != nil {
		for _, addr := range entry.Route.Native {
			if addr != "dynamic" {
				nativeReady = true
			}
		}
	}
	if p.TrialFrom != "" {
		if routeConfirmed(s, current) && (!pinned || mem.verified && s.LocalTCP == p.LAN) {
			p.TrialFrom = ""
			p.Reason += "已核对实际连接。"
			entry.Preference = &p
			_ = m.saveBinding(device, &entry)
			mem.reset("已核对连接")
		} else if now.Sub(p.Changed) >= failureWindow {
			m.switchPolicy(ctx, engine, device, p.TrialFrom, "", "切换后未确认连接，恢复之前的通道。", true, now)
		} else {
			mem.reset("切换后核对中")
		}
		return
	}
	if p.Held != "" {
		// Repeatedly dialing a route based on the very same stale discovery
		// entry or peer status would interrupt a healthy fallback forever.
		ready := tailReady
		if p.Held == "native" {
			ready = nativeReady
			if modeLAN {
				ready = s.CandidateOnLink
			}
		}
		if ready {
			if s.Connected {
				mem.reset("等待首选通道状态变化")
				return
			}
			if now.Sub(p.Changed) < routeCooldown {
				mem.reset("切换冷却中")
				return
			}
		}
		p.Held = ""
		entry.Preference = &p
		_ = m.saveBinding(device, &entry)
	}
	if now.Sub(p.Changed) < routeCooldown {
		mem.reset("切换冷却中")
		return
	}
	if modeLAN && mem.verified && !pinned && current == "native" {
		if err := m.pinLAN(ctx, engine, device, s.LocalTCP, entry); err != nil {
			mem.reset("已保留原生地址")
			return
		}
		mem.reset("已优先使用局域网")
		return
	}
	preferred := strings.TrimPrefix(p.Mode, "auto-")
	if modeLAN {
		if pinned && s.LocalTCP == p.LAN && s.CandidateOnLink {
			mem.reset("已优先使用局域网")
			return
		}
		if !pinned && p.LAN != "" && s.CandidateOnLink && nativeReady {
			if mem.ready.IsZero() {
				mem.ready = now
			}
			if now.Sub(mem.ready) >= returnWindow {
				m.switchPolicy(ctx, engine, device, "native", p.LAN, "曾核对的局域网地址回到本地网段，尝试恢复。", false, now)
			} else {
				mem.state = "观察局域网恢复"
			}
			return
		}
		preferred = strings.TrimPrefix(p.Mode, "lan-")
		if !pinned && current == preferred {
			mem.reset("等待可核对的局域网连接")
			return
		}
		// A live physical socket still needs two samples to prove traffic.
		if s.LocalTCP != "" && !pinned {
			mem.reset("等待局域网流量证据")
			return
		}
	} else if current != preferred && (preferred == "tailnet" && tailReady || preferred == "native" && nativeReady) {
		if mem.ready.IsZero() {
			mem.ready = now
		}
		mem.state = "观察首选通道恢复"
		if now.Sub(mem.ready) >= returnWindow {
			m.switchPolicy(ctx, engine, device, preferred, "", "首选通道连续稳定，尝试回切。", false, now)
		}
		return
	}
	mem.ready = time.Time{}
	if !modeLAN && (s.Connected || !s.Pending) {
		mem.reset("按当前通道运行")
		if !s.Connected {
			mem.state = "暂无同步待办"
		}
		return
	}
	if mem.failed.IsZero() {
		mem.failed = now
	}
	mem.failures++
	mem.state = "观察连接中断"
	if mem.failures < 3 || now.Sub(mem.failed) < failureWindow {
		return
	}
	target := preferred
	if !modeLAN && current == preferred {
		target = "native"
		if current == "native" {
			target = "tailnet"
		}
	}
	if target == "tailnet" && !tailReady || !modeLAN && target == "native" && !nativeReady {
		mem.state = "等待备用通道"
		return
	}
	reason := "同步有待办且连接持续中断，尝试备用通道。"
	if modeLAN {
		reason = "未确认局域网连接，使用允许的备用路径。"
	}
	m.switchPolicy(ctx, engine, device, target, "", reason, false, now)
}

func (m *Manager) switchPolicy(ctx context.Context, engine RouteEngine, device, target, endpoint, reason string, rollback bool, now time.Time) {
	mem := m.strategy[device]
	from := m.SelectedRoute(device)
	mem.reset("切换中")
	mem.reason = ""
	if m.bindings[device].Preference.Mode != "lan-tailnet" {
		if err := m.releaseLAN(ctx, engine, device); err != nil {
			mem.reason = "无法恢复原生地址，暂缓切换。"
			return
		}
	}
	entry := m.bindings[device]
	p := *entry.Preference
	p.Changed, p.Reason = now, reason
	p.TrialFrom, p.Held = from, ""
	if rollback {
		p.TrialFrom = ""
		p.Held = from
	}
	entry.Preference = &p
	if m.saveBinding(device, &entry) != nil {
		mem.reason = "无法保存策略变更。"
		return
	}
	var err error
	if target != from {
		err = m.automaticRoute(ctx, engine, device, target)
	}
	if err == nil && endpoint != "" && len(p.Original) == 0 {
		err = m.pinLAN(ctx, engine, device, endpoint, m.bindings[device])
	}
	if err != nil {
		mem.reason = "通道切换失败，等待恢复。"
		if !rollback && ctx.Err() == nil {
			m.switchPolicy(ctx, engine, device, from, "", "通道设置失败，已请求恢复之前的通道。", true, now)
		}
	}
}
