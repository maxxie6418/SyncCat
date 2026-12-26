package tailnet

import (
	"context"
	"errors"
	"slices"
)

type peerWriter interface {
	WritePeerRouting(context.Context, string, []string, *bool) error
}

type RouteEngine interface {
	peerWriter
	PeerRouting(context.Context, string) ([]string, bool, error)
	BridgeTargets(context.Context) (string, []string, error)
}

func bridgeAddress(endpoint string) []string { return []string{"tcp://" + endpoint} }

func (m *Manager) SetRoute(ctx context.Context, engine RouteEngine, device, target string) error {
	if target != "native" && target != "tailnet" {
		return errors.New("请选择原生通道或 Tailnet 通道。")
	}
	if m.bindingError != nil {
		return m.bindingError
	}
	addresses, paused, err := engine.PeerRouting(ctx, device)
	if err != nil {
		return err
	}
	entry, found := m.activeBinding(device)
	if !found {
		if target == "native" {
			return nil
		}
		return errors.New("请先绑定对端的 Tailnet 节点。")
	}
	if target == "native" && entry.Route != nil {
		// Persist the explicit selection with the restore journal in one write.
		return m.restoreNative(ctx, engine, device, entry, addresses, paused, true)
	}
	// An explicit selection takes ownership from an earlier invitation,
	// even when the requested native route already matches the engine.
	if entry.InvitePending {
		entry.InvitePending = false
		if err := m.saveBinding(device, &entry); err != nil {
			return err
		}
	}
	if target == "native" {
		return nil
	}
	return m.selectTailnet(ctx, engine, device, entry, addresses, paused)
}

func (m *Manager) selectTailnet(ctx context.Context, engine RouteEngine, device string, entry binding, addresses []string, paused bool) error {
	engineAddress, peers, err := engine.BridgeTargets(ctx)
	if err != nil {
		return err
	}
	if err := m.RefreshBridge(ctx, engineAddress, peers); err != nil {
		return err
	}
	return m.applyTailnet(ctx, engine, device, entry, addresses, paused, true)
}

func (m *Manager) applyTailnet(ctx context.Context, engine peerWriter, device string, entry binding, addresses []string, paused, explicit bool) error {
	var selected route
	if entry.Route != nil {
		selected = *entry.Route
	}
	if !selected.owns(addresses) {
		if entry.Preference != nil && len(entry.Preference.Original) != 0 && !slices.Equal(addresses, bridgeAddress(entry.Preference.LAN)) {
			return errors.New("局域网地址已由外部修改，请先核对连接策略。")
		}
		if !explicit {
			if selected.Resume {
				return errors.New("设备地址已由外部修改。")
			}
			return nil // An external edit takes precedence over the saved route.
		}
		selected.Native = slices.Clone(addresses)
	}
	if len(selected.Native) == 0 {
		selected.Native = []string{"dynamic"}
	}
	endpoint, err := m.openOutgoing(ctx, device, selected.Endpoint)
	if err != nil {
		return err
	}
	if endpoint != selected.Endpoint {
		if selected.Previous == "" || !slices.Equal(addresses, bridgeAddress(selected.Previous)) {
			selected.Previous = selected.Endpoint
		}
		selected.Endpoint = endpoint
	}
	desired := bridgeAddress(endpoint)
	selected.Restore = false
	if explicit || !slices.Equal(addresses, desired) {
		selected.Resume = selected.Resume || !paused
	}
	if entry.Route != nil && !explicit && slices.Equal(addresses, desired) && !selected.Pending && !selected.Resume && selected.Previous == "" {
		return nil
	}
	selected.Pending = true
	entry.Route = &selected
	if err := m.saveBinding(device, &entry); err != nil {
		return err
	}
	if err := applyPeerConfig(ctx, engine, device, addresses, desired, paused, selected.Resume, explicit); err != nil {
		return err
	}
	// The pending journal is still live if the final save fails.
	settled := selected
	settled.Resume, settled.Previous, settled.Pending = false, "", false
	entry.Route, entry.InvitePending = &settled, false
	return m.saveBinding(device, &entry)
}

func (r route) owns(addresses []string) bool {
	return slices.Equal(addresses, r.Native) || r.Endpoint != "" && slices.Equal(addresses, bridgeAddress(r.Endpoint)) ||
		r.Previous != "" && slices.Equal(addresses, bridgeAddress(r.Previous))
}

func (m *Manager) restoreNative(ctx context.Context, engine peerWriter, device string, entry binding, addresses []string, paused, explicit bool) error {
	selected := *entry.Route
	desired := addresses
	if selected.owns(addresses) {
		desired = selected.Native
	}
	selected.Restore = true
	entry.InvitePending = false
	selected.Resume = selected.Resume || !paused && !slices.Equal(addresses, desired)
	entry.Route = &selected
	if err := m.saveBinding(device, &entry); err != nil {
		return err
	}
	if err := applyPeerConfig(ctx, engine, device, addresses, desired, paused, selected.Resume, explicit); err != nil {
		return err
	}
	m.closeOutgoing(device)
	entry.Route = nil
	return m.saveBinding(device, &entry)
}

// Temporary pauses are journaled before either write. A restart completes the
// transaction without changing a device that was already paused by its user.
func applyPeerConfig(ctx context.Context, engine peerWriter, device string, from, to []string, paused, resume, retry bool) error {
	different := !slices.Equal(from, to)
	if resume && !paused && (different || retry) {
		hold := true
		if err := engine.WritePeerRouting(ctx, device, nil, &hold); err != nil {
			return err
		}
		paused = true
	}
	var nextPause *bool
	if resume && paused {
		run := false
		nextPause = &run
	}
	if different || nextPause != nil {
		return engine.WritePeerRouting(ctx, device, to, nextPause)
	}
	return nil
}

func (m *Manager) MaintainRoutes(ctx context.Context, engine RouteEngine) {
	if len(m.bindings) == 0 {
		return
	}
	endpoint, peers, err := engine.BridgeTargets(ctx)
	if err != nil {
		return
	}
	networkReady := m.RefreshBridge(ctx, endpoint, peers) == nil && m.server != nil
	defer m.updateStrategies(ctx, engine, peers)
	for device, entry := range m.bindings {
		if entry.Route == nil || !slices.Contains(peers, device) {
			continue
		}
		// The regular path leaves a live, settled route alone.
		if entry.Route.Previous == "" && !entry.Route.Restore && !entry.Route.Resume && !entry.Route.Pending && m.outbound[device] != nil {
			continue
		}
		if m.server == nil && !entry.Route.Restore && !entry.Route.Resume {
			continue
		}
		addresses, paused, err := engine.PeerRouting(ctx, device)
		if err != nil {
			continue
		}
		if entry.Route.Restore {
			_ = m.restoreNative(ctx, engine, device, entry, addresses, paused, false)
			continue
		}
		if networkReady && m.applyTailnet(ctx, engine, device, entry, addresses, paused, false) == nil {
			continue
		}
		if entry.Route.Resume {
			// Also finish an interrupted temporary pause when Tailnet is offline.
			if paused {
				resume := false
				if engine.WritePeerRouting(ctx, device, nil, &resume) != nil {
					continue
				}
			}
			recovered := *entry.Route
			recovered.Resume = false
			entry.Route = &recovered
			if m.saveBinding(device, &entry) != nil {
				continue
			}
		}
	}
}

// PreserveUserPause prevents recovery of a temporary route pause from undoing
// a pause that the user has since explicitly requested.
func (m *Manager) PreserveUserPause(device string) error {
	m.revokeSessions(device)
	entry := m.bindings[device]
	if entry.Route == nil || !entry.Route.Resume {
		return nil
	}
	selected := *entry.Route
	selected.Resume = false
	entry.Route = &selected
	return m.saveBinding(device, &entry)
}
