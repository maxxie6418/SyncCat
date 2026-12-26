package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"tailscale.com/atomicfile"
)

// The engine has no per-space preemption API. A single-use grant admits a
// second receiver only when there are exactly two contenders and the user
// chose one concurrent folder. Never pause a folder or touch a transfer cap.
type priorityLease struct {
	Target string
	Other  string
	Until  time.Time
}

var errPriority = errors.New("无法核对本次优先接收的并发设置，请检查节点资源策略。")

func (m *Manager) priorityPath() string { return filepath.Join(m.root, "priority-lease.json") }

// Records read from disk belong to an interrupted session. Even if the
// deadline is in the future we must undo them, never renew automatically.
func (m *Manager) loadPriority() error {
	if m.priorityLoaded {
		return nil
	}
	raw, err := os.ReadFile(m.priorityPath())
	if !errors.Is(err, os.ErrNotExist) {
		var grant priorityLease
		if err != nil || json.Unmarshal(raw, &grant) != nil || grant.Target == "" || grant.Other == "" || grant.Target == grant.Other || grant.Until.IsZero() {
			return errPriority
		}
		grant.Until = time.Time{}
		m.priority = &grant
	}
	m.priorityLoaded = true
	return nil
}

func (m *Manager) slots(ctx context.Context) (int, error) {
	var result struct {
		Limit *int `json:"maxFolderConcurrency"`
	}
	if m.rest(ctx, "GET", "config/options", nil, &result) != nil || result.Limit == nil {
		return 0, errPriority
	}
	return *result.Limit, nil
}

func (m *Manager) setSlots(ctx context.Context, n int) error {
	if m.rest(ctx, "PATCH", "config/options", map[string]int{"maxFolderConcurrency": n}, nil) != nil {
		return errPriority
	}
	if got, err := m.slots(ctx); err != nil || got != n {
		return errPriority
	}
	return nil
}

func (m *Manager) releasePriority(ctx context.Context) error {
	if err := m.loadPriority(); err != nil {
		return err
	}
	if m.priority == nil {
		return nil
	}
	m.priority.Until = time.Time{}
	value, err := m.slots(ctx)
	if err != nil {
		return err
	}
	// A subsequent manual change always wins.
	if value == 2 {
		if err = m.setSlots(ctx, 1); err != nil {
			return err
		}
	}
	if err = os.Remove(m.priorityPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errPriority
	}
	m.priority = nil
	return nil
}

func priorityPair(spaces []Space, target string) string {
	var found bool
	var other string
	for _, s := range spaces {
		if s.Paused || s.MarkerName == pendingMarker || s.Mode == "sendonly" {
			continue
		}
		if s.Issue != "" || s.State == "" || s.State == "unknown" || s.State == "error" {
			return ""
		}
		if s.needItems <= 0 {
			continue
		}
		if s.Mode == "receiveencrypted" {
			return ""
		}
		if s.ID == target {
			found = true
			continue
		}
		if other != "" {
			return ""
		}
		other = s.ID
	}
	if !found {
		return ""
	}
	return other
}

func (m *Manager) requestPriority(ctx context.Context, id string, cancel bool) (bool, error) {
	if err := m.loadPriority(); err != nil {
		return false, err
	}
	if cancel {
		if m.priority != nil && m.priority.Target != id {
			return false, errNative
		}
		return true, m.releasePriority(ctx)
	}
	if m.priority != nil {
		return false, errors.New("已有空间正在优先接收或等待还原并发设置。")
	}
	spaces, err := m.spaces(ctx, true)
	if err != nil {
		return false, err
	}
	other := priorityPair(spaces, id)
	if other == "" {
		return false, errors.New("请在本机恰有两个可接收空间同时等待同步时使用。")
	}
	value, err := m.slots(ctx)
	if err != nil {
		return false, err
	}
	if value != 1 {
		return false, errors.New("仅在节点并发数设为 1 时可临时增加接收名额。已保留当前配置。")
	}
	lease := &priorityLease{Target: id, Other: other, Until: time.Now().Add(30 * time.Second)}
	data, err := json.Marshal(lease)
	if err != nil || atomicfile.WriteFile(m.priorityPath(), data, 0600) != nil {
		return false, errPriority
	}
	m.priority = lease
	if err = m.setSlots(ctx, 2); err != nil {
		return false, errors.Join(err, m.releasePriority(ctx))
	}
	return true, nil
}

// Invoked on the existing serialized maintenance loop, including when the
// desktop WebView is closed. A failed restoration leaves the journal for retry.
func (m *Manager) MaintainPriority(ctx context.Context) error {
	if err := m.loadPriority(); err != nil {
		return err
	}
	lease := m.priority
	if lease == nil {
		return nil
	}
	if until := time.Until(lease.Until); until > 0 && until <= 30*time.Second {
		spaces, err := m.spaces(ctx, true)
		if slots, e := m.slots(ctx); e == nil && slots == 2 && err == nil && priorityPair(spaces, lease.Target) == lease.Other {
			return nil
		}
	}
	return m.releasePriority(ctx)
}
