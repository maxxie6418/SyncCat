package syncthing

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"time"
)

type diskLimit struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
}

var errPolicyChanged = errors.New("当前策略与打开时不同，请重新打开核对。")

func (m *Manager) folderPolicy(ctx context.Context, space Space, change *PolicyChange) (any, error) {
	endpoint := "config/folders/" + url.PathEscape(space.ID)
	var config struct {
		Order, BlockPullOrder, CopyRangeMethod string
		MinDiskFree                            diskLimit
	}
	if err := m.rest(ctx, "GET", endpoint, nil, &config); err != nil {
		return nil, err
	}
	disk := strconv.FormatFloat(config.MinDiskFree.Value, 'f', -1, 64) + config.MinDiskFree.Unit
	values := map[string]string{"order": config.Order, "blockPullOrder": config.BlockPullOrder, "copyRangeMethod": config.CopyRangeMethod, "minDiskFree": disk}
	if change != nil {
		key, value := change.Key, change.Value
		if values[key] != change.Previous {
			return nil, errPolicyChanged
		}
		var patch any = value
		switch key {
		case "order":
			if space.Mode == "sendonly" || !slices.Contains([]string{"random", "alphabetic", "smallestFirst", "largestFirst", "oldestFirst", "newestFirst"}, value) {
				return nil, errNative
			}
		case "blockPullOrder":
			if space.Mode == "sendonly" || !slices.Contains([]string{"standard", "random", "inOrder"}, value) {
				return nil, errNative
			}
		case "copyRangeMethod":
			// Let the engine select supported methods, including its fallback.
			if space.Mode == "sendonly" || !slices.Contains([]string{"standard", "all"}, value) || !slices.Contains([]string{"standard", "all"}, config.CopyRangeMethod) {
				return nil, errNative
			}
		case "minDiskFree":
			if len(value) < 2 {
				return nil, errNative
			}
			unit := value[len(value)-1:]
			n, e := strconv.Atoi(value[:len(value)-1])
			if e != nil || n < 1 || unit != "%" && unit != "G" || unit == "%" && n > 99 || unit == "G" && n > 1000000 || strconv.Itoa(n)+unit != value {
				return nil, errNative
			}
			patch = diskLimit{float64(n), unit}
		default:
			return nil, errNative
		}
		if value != change.Previous {
			if err := m.rest(ctx, "PATCH", endpoint, map[string]any{key: patch}, nil); err != nil {
				return nil, err
			}
			updated, err := m.folderPolicy(ctx, space, nil)
			if err != nil {
				return nil, err
			}
			if updated.(map[string]any)["values"].(map[string]string)[key] != value {
				return nil, errPolicyChanged
			}
			return updated, nil
		}
	}
	out := map[string]any{"values": values}
	if dir, e := m.allowedDir(space.Path); e == nil && containsDir(dir, space.Path) && containsDir(space.Path, dir) {
		if free, total, ok := volumeSpace(dir); ok {
			out["free"] = free
			out["total"] = total
		}
	}
	return out, nil
}

func (m *Manager) peerInfo(ctx context.Context, id string, change *PolicyChange) (any, error) {
	endpoint := "config/devices/" + url.PathEscape(id)
	var cfg struct{ DeviceID, Compression string }
	if err := m.rest(ctx, "GET", endpoint, nil, &cfg); err != nil || cfg.DeviceID != id {
		return nil, errDeviceAbsent
	}
	if change != nil {
		if change.Key != "compression" || !slices.Contains([]string{"metadata", "always", "never"}, change.Value) {
			return nil, errNative
		}
		if change.Previous != cfg.Compression {
			return nil, errPolicyChanged
		}
		if err := m.rest(ctx, "PATCH", endpoint, map[string]string{"compression": change.Value}, nil); err != nil {
			return nil, err
		}
		if err := m.rest(ctx, "GET", endpoint, nil, &cfg); err != nil || cfg.Compression != change.Value {
			return nil, errPolicyChanged
		}
	}
	out := map[string]any{"values": map[string]string{"compression": cfg.Compression}}
	var stats map[string]struct{ LastSeen time.Time }
	if m.rest(ctx, "GET", "stats/device", nil, &stats) == nil && stats[id].LastSeen.Unix() > 0 {
		out["lastSeen"] = stats[id].LastSeen
	}
	return out, nil
}
