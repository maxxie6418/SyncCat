package syncthing

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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
	Archive *string `json:"archive,omitempty"`
	HasNAS  bool    `json:"hasNAS,omitempty"`

	Strategy string `json:"strategy,omitempty"`
	Previous string `json:"previous,omitempty"`
	Count    int    `json:"count"`
	Days     int    `json:"days"`
	Editable bool   `json:"editable"`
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
	if update != nil && update.Strategy != "" {
		policy, err := m.Versioning(ctx, id)
		if err != nil {
			return VersionSettings{}, err
		}
		choice, known := m.archiveChoice(id, policy)
		if !known || policy.revision() != update.Previous {
			return VersionSettings{}, errPolicyChanged
		}
		if update.Archive != nil {
			choice = *update.Archive
		}
		reviewed := *update
		policy.FSPath = ""
		reviewed.Previous = policy.revision()
		if err = applyStrategy(&policy, reviewed); err != nil {
			return VersionSettings{}, err
		}
		policy.FSPath, err = m.archiveLocation(ctx, id, choice, true)
		if err != nil {
			return VersionSettings{}, err
		}
		latest, e := m.Versioning(ctx, id)
		if e != nil || latest.revision() != update.Previous {
			return VersionSettings{}, errPolicyChanged
		}
		if err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]any{"versioning": policy}, nil); err != nil {
			return VersionSettings{}, err
		}
	} else if update != nil {
		if err := m.setSimpleVersioning(ctx, id, update.Count, &update.Days); err != nil {
			return VersionSettings{}, err
		}
	}
	policy, err := m.Versioning(ctx, id)
	choice, known := m.archiveChoice(id, policy)
	verified := policy
	verified.FSPath = ""
	view := VersionSettings{Archive: &choice, HasNAS: m.nasSpaceRoot != "", Editable: err == nil && known && verified.managedStrategy(), Strategy: policy.strategyName(), Previous: policy.revision()}
	if policy.Type == "staggered" {
		seconds, e := strconv.Atoi(policy.Params["maxAge"])
		if e != nil {
			seconds = 31536000
		}
		view.Days = seconds / 86400
		if seconds%86400 != 0 {
			view.Editable = false
		}
	}
	if policy.Type == "trashcan" {
		view.Days, _ = strconv.Atoi(policy.Params["cleanoutDays"])
	}
	if policy.Type == "simple" {
		var parseErr error
		view.Count, parseErr = strconv.Atoi(policy.Params["keep"])
		if parseErr != nil {
			view.Count = 5
		}
		view.Days, _ = strconv.Atoi(policy.Params["cleanoutDays"])
	}
	if err == nil && update != nil && update.Strategy != "" && (view.Strategy != update.Strategy || view.Count != update.Count || view.Days != update.Days || !known || update.Archive != nil && *update.Archive != choice) {
		return VersionSettings{}, errPolicyChanged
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

func (v Versioning) revision() string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func (v Versioning) strategyName() string {
	switch v.Type {
	case "":
		return "off"
	case "simple", "trashcan", "staggered", "external":
		return v.Type
	}
	return "custom"
}
func (v Versioning) managedStrategy() bool {
	return v.CanEdit() || v.FSPath == "" && (v.FSType == "" || v.FSType == "basic") && (v.Type == "staggered" || v.Type == "trashcan")
}
func applyStrategy(v *Versioning, s VersionSettings) error {
	if !v.managedStrategy() || s.Previous != v.revision() {
		return errPolicyChanged
	}
	if s.Days < 0 || s.Days > 36500 || s.Count < 0 || s.Count > 1000 || s.Strategy != "simple" && s.Count != 0 {
		return errNative
	}
	if v.Type != s.Strategy || v.Params == nil {
		v.Params = map[string]string{}
	}
	v.Type = s.Strategy
	switch s.Strategy {
	case "off":
		if s.Days != 0 {
			return errNative
		}
		v.Type = ""
		v.Params = nil
	case "simple":
		if s.Count == 0 {
			return errNative
		}
		v.Params["keep"] = strconv.Itoa(s.Count)
		v.Params["cleanoutDays"] = strconv.Itoa(s.Days)
	case "staggered":
		if s.Days == 0 {
			return errNative
		}
		v.Params["maxAge"] = strconv.FormatInt(int64(s.Days)*86400, 10)
	case "trashcan":
		v.Params["cleanoutDays"] = strconv.Itoa(s.Days)
	default:
		return errNative
	}
	return nil
}
