package syncthing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type recoveryFile struct {
	Version  int    `json:"version"`
	Folder   string `json:"folderID"`
	Password string `json:"password"`
}

var errRecovery = errors.New("无法读取或验证恢复文件。请使用此空间的原始离线凭据。")

func readRecovery(path string) (recoveryFile, error) {
	var key recoveryFile
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return key, errRecovery
	}
	file, e := os.Open(path)
	if e != nil {
		return key, errRecovery
	}
	defer file.Close()
	data, e := io.ReadAll(io.LimitReader(file, 4097))
	if e != nil || len(data) > 4096 || json.Unmarshal(data, &key) != nil || key.Version != 1 || len(key.Password) < 20 || key.Folder == "" || strings.ContainsAny(key.Folder, "/\\\x00") {
		return recoveryFile{}, errRecovery
	}
	return key, nil
}

// Trusted desktop only. The recovery secret never enters a snapshot or WebView.
func (m *Manager) ReplicaKey(ctx context.Context, q Request) (any, error) {
	if m.spaceRoot != "" || q.ID == "" || !filepath.IsAbs(q.Path) {
		return nil, errRecovery
	}
	sp, e := m.find(ctx, q.ID)
	if e != nil || !supportedMode(sp.Mode) || sp.MarkerName == pendingMarker {
		return nil, errSpaceMode
	}
	var cfg struct {
		Devices []struct{ DeviceID, EncryptionPassword string }
	}
	endpoint := "config/folders/" + url.PathEscape(q.ID)
	if e = m.rest(ctx, "GET", endpoint, nil, &cfg); e != nil {
		return nil, e
	}
	if q.Sub == "share" {
		id, e := m.peerID(q.DeviceID)
		if e != nil || id != q.DeviceID {
			return nil, errRecovery
		}
		if _, e = m.deviceConfig(ctx, id); e != nil {
			return nil, e
		}
		for _, peer := range cfg.Devices {
			if peer.DeviceID == id {
				return nil, errors.New("目标已加入该空间，不能直接转换为密文副本。")
			}
		}
	}
	vault := filepath.Join(m.root, fmt.Sprintf("replica-%x.bin", sha256.Sum256([]byte(q.ID))))
	key, e := readReplicaSecret(vault)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, errRecovery
	}
	for _, p := range cfg.Devices {
		if p.EncryptionPassword != "" {
			if key != "" && key != p.EncryptionPassword {
				return nil, errors.New("空间已有不同的加密凭据，已停止操作。")
			}
			key = p.EncryptionPassword
		}
	}
	if q.Sub == "export" || q.Sub == "share" {
		dir, e := filepath.EvalSymlinks(filepath.Dir(q.Path))
		if e != nil || containsDir(m.root, dir) {
			return nil, errRecovery
		}
		all, e := m.spaces(ctx, false)
		if e != nil {
			return nil, e
		}
		for _, s := range all {
			if containsDir(s.Path, dir) {
				return nil, errors.New("恢复文件必须离线保存到所有同步空间之外。")
			}
		}
		if key == "" {
			key = rand.Text() + rand.Text()
		}
		if e = saveReplicaSecret(vault, key); e != nil {
			return nil, errRecovery
		}
		f, e := os.OpenFile(filepath.Join(dir, filepath.Base(q.Path)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, errors.New("请在同步目录外选择新文件，已有文件不会被覆盖。")
		}
		e = json.NewEncoder(f).Encode(recoveryFile{1, q.ID, key})
		if e == nil {
			e = f.Sync()
		}
		if closeErr := f.Close(); e != nil || closeErr != nil {
			_ = os.Remove(f.Name())
			return nil, errRecovery
		}
	} else if q.Sub != "verify" {
		return nil, errRecovery
	}
	copy, e := readRecovery(q.Path)
	if e != nil || copy.Folder != q.ID || key == "" || subtle.ConstantTimeCompare([]byte(copy.Password), []byte(key)) != 1 {
		return nil, errRecovery
	}
	if q.Sub == "share" {
		if e = m.changeSharingKey(ctx, q.ID, q.DeviceID, true, key); e != nil {
			return nil, e
		}
		cfg.Devices = nil
		if e = m.rest(ctx, "GET", endpoint, nil, &cfg); e != nil {
			return nil, e
		}
		for _, peer := range cfg.Devices {
			if peer.DeviceID == q.DeviceID && peer.EncryptionPassword == key {
				return true, nil
			}
		}
		return nil, errRecovery
	}
	return true, nil
}
