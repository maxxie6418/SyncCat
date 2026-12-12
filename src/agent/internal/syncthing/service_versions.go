package syncthing

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"
)

type Versioning struct {
	Type             string            `json:"type"`
	FSPath           string            `json:"fsPath"`
	FSType           string            `json:"fsType,omitempty"`
	CleanupIntervalS int               `json:"cleanupIntervalS"`
	Params           map[string]string `json:"params"`
}

type VersionSettings struct {
	Count    int  `json:"count"`
	Days     int  `json:"days"`
	Editable bool `json:"editable"`
}

type FileVersion struct {
	VersionTime time.Time `json:"versionTime"`
	ModTime     time.Time `json:"modTime"`
	Size        int64     `json:"size"`
}

func (m *Manager) Versioning(ctx context.Context, id string) (Versioning, error) {
	var folder struct {
		Versioning Versioning `json:"versioning"`
	}
	err := m.rest(ctx, "GET", "config/folders/"+url.PathEscape(id), nil, &folder)
	return folder.Versioning, err
}

func (m *Manager) SetSimpleVersioning(ctx context.Context, id string, count int) error {
	return m.setSimpleVersioning(ctx, id, count, nil)
}

func (m *Manager) SpaceVersionSettings(ctx context.Context, id string, update *VersionSettings) (VersionSettings, error) {
	if update != nil {
		if err := m.setSimpleVersioning(ctx, id, update.Count, &update.Days); err != nil {
			return VersionSettings{}, err
		}
	}
	policy, err := m.Versioning(ctx, id)
	view := VersionSettings{Editable: policy.CanEdit()}
	if policy.Type == "simple" {
		var parseErr error
		view.Count, parseErr = strconv.Atoi(policy.Params["keep"])
		if parseErr != nil {
			view.Count = 5
		}
		view.Days, _ = strconv.Atoi(policy.Params["cleanoutDays"])
	}
	return view, err
}

// CanEdit reports whether SyncCat can adjust the existing versioning policy.
func (v Versioning) CanEdit() bool {
	return v.FSPath == "" && (v.FSType == "" || v.FSType == "basic") && (v.Type == "" || v.Type == "simple")
}

func (m *Manager) setSimpleVersioning(ctx context.Context, id string, count int, days *int) error {
	if count < 0 || count > 1000 {
		return errors.New("版本数量必须为 0 到 1000。")
	}
	if days != nil && (*days < 0 || *days > 36500 || (count == 0 && *days != 0)) {
		return errors.New("版本保留天数须为 0 到 36500。停用时请将天数设为 0。")
	}
	versioning, err := m.Versioning(ctx, id)
	if err != nil {
		return err
	}
	if !versioning.CanEdit() {
		return errors.New("此空间使用已有的自定义版本策略。")
	}
	if count == 0 {
		versioning.Type = ""
		versioning.Params = nil
	} else {
		if versioning.Params == nil {
			versioning.Params = make(map[string]string)
		}
		versioning.Type = "simple"
		versioning.Params["keep"] = strconv.Itoa(count)
		if days != nil {
			versioning.Params["cleanoutDays"] = strconv.Itoa(*days)
		}
	}
	return m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]any{"versioning": versioning}, nil)
}

func (m *Manager) FileVersions(ctx context.Context, id string) (map[string][]FileVersion, error) {
	var result map[string][]FileVersion
	err := m.rest(ctx, "GET", "folder/versions?folder="+url.QueryEscape(id), nil, &result)
	return result, err
}
