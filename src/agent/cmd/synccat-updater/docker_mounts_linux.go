//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os/exec"
	"strings"
	"time"
)

const updateMount = "/run/synccat-update"

type volumeBinding struct {
	Kind, Source string
	ReadOnly     bool
}

// Compare the proposed project with the running container before replacing it.
func (h *dockerHost) checkVolumeBindings(parent context.Context, version string) error {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	id, err := h.composeCommand(ctx, "", false, "ps", "--quiet", "synccat")
	if err != nil || len(strings.Fields(string(id))) != 1 {
		return errors.New("无法确认原项目的运行容器")
	}
	raw, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{json .Mounts}}", strings.TrimSpace(string(id))).Output()
	var mounts []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	if err != nil || json.Unmarshal(raw, &mounts) != nil {
		return errors.New("无法读取原项目的数据挂载")
	}
	existing := make(map[string]volumeBinding)
	for _, mount := range mounts {
		if mount.Destination == updateMount || (mount.Type != "volume" && mount.Type != "bind") {
			continue
		}
		source := mount.Source
		if mount.Type == "volume" {
			source = mount.Name
		}
		existing[mount.Destination] = volumeBinding{Kind: mount.Type, Source: source, ReadOnly: !mount.RW}
	}
	var config struct {
		Services map[string]struct {
			Volumes []struct {
				Type     string
				Source   string
				Target   string
				ReadOnly bool `json:"read_only"`
			}
		}
		Volumes map[string]struct{ Name string }
	}
	rendered, err := h.composeCommand(ctx, version, true, "config", "--format", "json")
	if err != nil || json.Unmarshal(rendered, &config) != nil {
		return errors.New("无法解析用于升级的 Compose 配置")
	}
	proposed := make(map[string]volumeBinding)
	for _, mount := range config.Services["synccat"].Volumes {
		if mount.Target == updateMount || (mount.Type != "volume" && mount.Type != "bind") {
			continue
		}
		source := mount.Source
		if mount.Type == "volume" {
			source = config.Volumes[source].Name
		}
		proposed[mount.Target] = volumeBinding{Kind: mount.Type, Source: source, ReadOnly: mount.ReadOnly}
	}
	if len(existing) == 0 || !maps.Equal(existing, proposed) {
		return errors.New("升级配置与现有数据挂载不一致，请核对原 Compose 文件")
	}
	return nil
}
