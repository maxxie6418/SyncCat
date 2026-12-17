package tailnet

import (
	"context"
	"net/netip"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/tailcfg"
)

const (
	presenceRequestWindow = 20 * time.Second
	presenceCooldown      = 10 * time.Second
	presenceResultTTL     = 30 * time.Second
	presenceBatchTimeout  = 6 * time.Second
	presencePingTimeout   = 2 * time.Second
	presenceConcurrency   = 4
)

type presenceTarget struct {
	scope   nodeScope
	node    string
	address netip.Addr
}

type presenceProbe struct {
	target presenceTarget
	result chan string
	state  string
}

// The manager's request loop owns the batch state. Workers hold only a client,
// an address and their result channel, so a slow probe cannot hold up snapshots.
type presenceProbes struct {
	requestedUntil time.Time
	startedAt      time.Time
	cancel         context.CancelFunc
	entries        map[string]*presenceProbe
}

func (m *Manager) RequestPresenceProbe() {
	now := time.Now()
	if now.Sub(m.presence.startedAt) >= presenceCooldown {
		m.presence.requestedUntil = now.Add(presenceRequestWindow)
	}
}

func (p *presenceProbes) clear() {
	if p.cancel != nil {
		p.cancel()
	}
	*p = presenceProbes{}
}

func (p *presenceProbes) start(now time.Time, client *local.Client, targets map[string]presenceTarget) {
	if !now.Before(p.requestedUntil) || len(targets) == 0 {
		return
	}
	p.clear()
	p.startedAt = now
	p.entries = make(map[string]*presenceProbe, len(targets))
	ctx, cancel := context.WithTimeout(context.Background(), presenceBatchTimeout)
	p.cancel = cancel
	jobs := make(chan *presenceProbe, len(targets))
	for device, target := range targets {
		probe := &presenceProbe{target: target, result: make(chan string, 1), state: "checking"}
		p.entries[device] = probe
		jobs <- probe
	}
	close(jobs)
	for range min(presenceConcurrency, len(targets)) {
		go func() {
			for probe := range jobs {
				if ctx.Err() != nil {
					probe.result <- ""
					continue
				}
				pingCtx, stop := context.WithTimeout(ctx, presencePingTimeout)
				reply, err := client.Ping(pingCtx, probe.target.address, tailcfg.PingTSMP)
				stop()
				if err == nil && reply != nil && reply.Err == "" {
					probe.result <- "reachable"
				} else {
					probe.result <- "unconfirmed"
				}
			}
		}()
	}
}

func (p *presenceProbes) status(now time.Time, device string, target presenceTarget) string {
	probe := p.entries[device]
	if probe == nil || probe.target != target || now.Sub(p.startedAt) >= presenceResultTTL {
		return ""
	}
	select {
	case probe.state = <-probe.result:
	default:
	}
	return probe.state
}

// Probe only the bound identity from the current authorized Tailnet.
func (m *Manager) ProbeDevice(ctx context.Context, info DeviceNetwork) string {
	if !info.Bound || !info.Authorized || m.client == nil {
		return "unavailable"
	}
	for _, peer := range info.Peers {
		if peer.ID != info.Node {
			continue
		}
		address, err := netip.ParseAddr(peer.Address)
		if err != nil {
			return "unavailable"
		}
		bounded, cancel := context.WithTimeout(ctx, presencePingTimeout)
		defer cancel()
		reply, err := m.client.Ping(bounded, address, tailcfg.PingTSMP)
		if err == nil && reply != nil && reply.Err == "" {
			return "reachable"
		}
		return "unconfirmed"
	}
	return "unavailable"
}
