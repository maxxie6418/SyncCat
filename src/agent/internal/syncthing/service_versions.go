package syncthing

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"
)

type Versioning struct {
	Type   string            `json:"type"`
	FSPath string            `json:"fsPath"`
	Params map[string]string `json:"params"`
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
	if count < 0 || count > 1000 {
		return errors.New("版本数量必须为 0 到 1000。")
	}
	versioning, err := m.Versioning(ctx, id)
	if err != nil {
		return err
	}
	if versioning.FSPath != "" || (versioning.Type != "" && versioning.Type != "simple") {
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
	}
	return m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]any{"versioning": versioning}, nil)
}

func (m *Manager) FileVersions(ctx context.Context, id string) (map[string][]FileVersion, error) {
	var result map[string][]FileVersion
	err := m.rest(ctx, "GET", "folder/versions?folder="+url.QueryEscape(id), nil, &result)
	return result, err
}
