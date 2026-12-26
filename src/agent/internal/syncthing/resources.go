package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/url"
)

type ResourceValues map[string]float64

type ResourceChange struct {
	Previous ResourceValues `json:"previous"`
	Next     ResourceValues `json:"next"`
}

type ResourceSettings struct {
	ReadOnly bool           `json:"readOnly,omitempty"`
	Current  ResourceValues `json:"current"`
	Undo     ResourceValues `json:"undo,omitempty"`
}

var folderLimits = map[string]int{"fsWatcherDelayS": 3600, "fsWatcherTimeoutS": 86400, "copiers": 32, "hashers": 32, "pullerMaxPendingKiB": 1048576}
var nodeLimits = map[string]int{"maxFolderConcurrency": 64}

func validResources(values ResourceValues, limits map[string]int) bool {
	if len(values) != len(limits) {
		return false
	}
	for key, maxValue := range limits {
		v, ok := values[key]
		if !ok || math.IsNaN(v) || v < 0 || v > float64(maxValue) {
			return false
		}
		if key != "fsWatcherDelayS" && key != "fsWatcherTimeoutS" && v != math.Trunc(v) {
			return false
		}
	}
	if _, folder := values["copiers"]; folder {
		delay, timeout, pending := values["fsWatcherDelayS"], values["fsWatcherTimeoutS"], values["pullerMaxPendingKiB"]
		if delay < 1 || (timeout != 0 && timeout < delay) || (pending != 0 && pending < 16384) {
			return false
		}
	}
	return true
}

// Access is serialized by the same manager gate as space edits. Never return
// unrelated fields from the engine configuration to either client.
func (m *Manager) resourceSettings(ctx context.Context, id string, change *ResourceChange) (ResourceSettings, error) {
	var result ResourceSettings
	if id == "" && change != nil {
		if err := m.loadPriority(); err != nil {
			return result, err
		}
		if m.priority != nil {
			if err := m.releasePriority(ctx); err != nil {
				return result, err
			}
			return result, errors.New("本次优先接收已结束，请重新打开节点资源策略后核对。")
		}
	}
	endpoint, limits := "config/options", nodeLimits
	if id != "" {
		endpoint, limits = "config/folders/"+url.PathEscape(id), folderLimits
	}
	read := func() (ResourceValues, error) {
		var raw map[string]json.RawMessage
		if err := m.rest(ctx, "GET", endpoint, nil, &raw); err != nil {
			return nil, err
		}
		values := ResourceValues{}
		for name := range limits {
			var n *float64
			if json.Unmarshal(raw[name], &n) != nil || n == nil {
				return nil, errors.New("当前引擎未提供完整资源参数。")
			}
			values[name] = *n
		}
		return values, nil
	}
	current, err := read()
	if err != nil {
		return result, err
	}
	undo := m.resourceUndo[id]
	if change != nil {
		if !maps.Equal(change.Previous, current) {
			return result, errors.New("资源设置已变化，请重新打开后核对。")
		}
		restoring := maps.Equal(undo.Next, current) && maps.Equal(undo.Previous, change.Next) && len(undo.Previous) > 0
		if !restoring && !validResources(change.Next, limits) {
			return result, errors.New("请核对资源参数范围、监听等待时间和待处理额度。")
		}
		if !maps.Equal(change.Next, current) {
			if m.resourceUndo == nil {
				m.resourceUndo = make(map[string]ResourceChange)
			}
			prior := undo
			undo = ResourceChange{maps.Clone(current), maps.Clone(change.Next)}
			// Keep recovery possible even if an applied PATCH times out.
			m.resourceUndo[id] = undo
			if err = m.rest(ctx, "PATCH", endpoint, change.Next, nil); err != nil {
				// A rejected request should not erase the last successful undo.
				if latest, e := read(); e == nil && maps.Equal(latest, current) {
					m.resourceUndo[id] = prior
				}
				return result, err
			}
			current, err = read()
			if err != nil {
				return result, err
			}
			if !maps.Equal(current, change.Next) {
				undo.Next = maps.Clone(current)
				m.resourceUndo[id] = undo
				return result, errors.New("引擎返回的参数与提交值不同，请重新打开核对。")
			}
		}
	}
	result.Current = current
	if maps.Equal(undo.Next, current) {
		result.Undo = maps.Clone(undo.Previous)
	}
	return result, nil
}
