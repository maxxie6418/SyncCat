package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"
)

type folderMember struct {
	DeviceID  string `json:"deviceID"`
	Encrypted bool   `json:"encrypted,omitempty"`
}

func (f *folderMember) UnmarshalJSON(data []byte) error {
	var raw struct {
		DeviceID, EncryptionPassword string
		Encrypted                    bool
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	f.DeviceID, f.Encrypted = raw.DeviceID, raw.Encrypted || raw.EncryptionPassword != ""
	return nil
}

type Invitation struct {
	FolderID        string `json:"folderId"`
	DeviceID        string `json:"deviceId"`
	Label           string `json:"label"`
	RemoteEncrypted bool   `json:"remoteEncrypted,omitempty"`
	Encrypted       bool   `json:"encrypted,omitempty"`
	ReceivedAt      string `json:"receivedAt,omitempty"`
}

func (m *Manager) invitations(ctx context.Context) ([]Invitation, error) {
	var raw map[string]struct {
		OfferedBy map[string]struct {
			Label            string
			Time             time.Time
			ReceiveEncrypted bool
			RemoteEncrypted  bool
		}
	}
	if err := m.rest(ctx, "GET", "cluster/pending/folders", nil, &raw); err != nil {
		return nil, err
	}
	result := make([]Invitation, 0, len(raw))
	for id, folder := range raw {
		for device, offer := range folder.OfferedBy {
			label := offer.Label
			if label == "" {
				label = id
			}
			invite := Invitation{FolderID: id, DeviceID: device, Label: label, RemoteEncrypted: offer.RemoteEncrypted, Encrypted: offer.ReceiveEncrypted || offer.RemoteEncrypted}
			if !offer.Time.IsZero() {
				invite.ReceivedAt = offer.Time.UTC().Format(time.RFC3339Nano)
			}
			result = append(result, invite)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].FolderID == result[j].FolderID {
			return result[i].DeviceID < result[j].DeviceID
		}
		return result[i].FolderID < result[j].FolderID
	})
	return result, nil
}

func (d deviceConfig) rejected(id string) bool {
	return slices.ContainsFunc(d.IgnoredFolders, func(folder ignoredFolder) bool { return folder.ID == id })
}

var errOfferAbsent = errors.New("此邀请已撤回或尚未同步，请刷新后重试。")

func (m *Manager) currentInvitation(ctx context.Context, id string, device deviceConfig) (Invitation, error) {
	offers, err := m.invitations(ctx)
	if err != nil {
		return Invitation{}, err
	}
	for _, offer := range offers {
		if offer.FolderID == id && offer.DeviceID == device.ID && !device.rejected(id) {
			return offer, nil
		}
	}
	return Invitation{}, errOfferAbsent
}

func (m *Manager) registerFolder(ctx context.Context, id, path, label, mode string, members []folderMember) error {
	if _, err := ownedMarker(filepath.Join(path, spaceMarker), m.markerSignature()); err != nil {
		return err
	}
	var cfg map[string]any
	if err := m.rest(ctx, "GET", "config/defaults/folder", nil, &cfg); err != nil {
		return err
	}
	cfg["id"], cfg["path"], cfg["label"] = id, path, label
	cfg["paused"], cfg["type"], cfg["devices"] = true, mode, members
	cfg["markerName"] = pendingMarker
	if mode == "receiveencrypted" {
		cfg["ignorePerms"] = true
		cfg["ignoreDelete"] = false
		// Encrypted receivers own their standard .stfolder token and cannot use ignores.
		cfg["markerName"] = legacyMarker
		// Keep paused through registration so the first index exchange uses the new membership.
	}
	writeErr := m.rest(ctx, "POST", "config/folders", cfg, nil)
	var created Space
	if err := m.rest(ctx, "GET", "config/folders/"+url.PathEscape(id), nil, &created); err != nil {
		if writeErr != nil {
			return writeErr
		}
		return errMarkerPending
	}
	if mode == "receiveencrypted" && created.Mode == mode && created.Paused && created.MarkerName == legacyMarker && containsDir(path, created.Path) && containsDir(created.Path, path) {
		return m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]bool{"paused": false}, nil)
	}
	if !created.Paused || created.MarkerName != pendingMarker || created.Mode != mode || !containsDir(path, created.Path) || !containsDir(created.Path, path) {
		return errMarkerPending
	}
	return m.finishMarker(ctx, &created)
}

func (m *Manager) acceptInvitation(ctx context.Context, req Request, device deviceConfig) error {
	mode := req.Mode
	if mode == "" {
		mode = modeTwoWay
	}
	if !supportedMode(mode) && mode != "receiveencrypted" {
		return errSpaceMode
	}
	path, existing, err := m.invitationDestination(ctx, req, device.ID)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.MarkerName == pendingMarker {
			return m.finishMarker(ctx, existing)
		}
		return nil
	}
	connections, err := m.engineAPI.connections(ctx)
	if err != nil {
		return err
	}
	if !connections.Connections[device.ID].Connected {
		return errors.New("请等来源设备重新连接后确认邀请。")
	}
	offer, err := m.currentInvitation(ctx, req.ID, device)
	if err != nil {
		return err
	}
	if offer.RemoteEncrypted || offer.Encrypted != (mode == "receiveencrypted") {
		return errors.New("邀请加密方式不一致，请重新核对。")
	}
	if err := m.checkEmptyInvitationDirectory(path, req.Path); err != nil {
		return err
	}
	return m.registerFolder(ctx, offer.FolderID, path, offer.Label, mode, []folderMember{{DeviceID: m.device}, {DeviceID: device.ID}})
}

func (m *Manager) invitationDestination(ctx context.Context, req Request, peer string) (string, *Space, error) {
	path, err := m.allowedDir(req.Path)
	if err != nil {
		return "", nil, err
	}
	if err := m.checkArchiveOverlap(path); err != nil {
		return "", nil, err
	}
	spaces, err := m.spaces(ctx, false)
	if err != nil {
		return "", nil, err
	}
	for _, space := range spaces {
		existing := spaceDirectory(space)
		if space.ID == req.ID {
			if containsDir(path, existing) && containsDir(existing, path) &&
				slices.Contains(space.Members, folderMember{DeviceID: peer}) {
				if req.Mode != "" && space.Mode != req.Mode {
					return "", nil, errors.New("此空间已登记其他同步模式，请查看现有空间设置。")
				}
				return path, &space, nil
			}
			return "", nil, errors.New("该 Folder ID 已用于其他空间或共享关系。")
		}
		if overlap(path, existing) {
			return "", nil, errors.New("目录与已配置的同步空间重叠。")
		}
	}
	return path, nil, nil
}

func (m *Manager) checkEmptyInvitationDirectory(path, input string) error {
	dir, err := os.Open(path)
	if err != nil {
		return errors.New("无法读取接收目录，请重新选择。")
	}
	_, readErr := dir.Readdirnames(1)
	_ = dir.Close()
	if readErr != io.EOF {
		return errors.New("首次接收请选择空文件夹或新建文件夹。")
	}
	checkedPath, err := m.allowedDir(input)
	if err != nil || !containsDir(checkedPath, path) || !containsDir(path, checkedPath) {
		return errors.New("接收目录的位置发生变化，请重新选择。")
	}
	return nil
}

func (m *Manager) rejectInvitation(ctx context.Context, id string, device deviceConfig) error {
	if device.rejected(id) {
		return nil
	}
	offer, err := m.currentInvitation(ctx, id, device)
	if err != nil {
		return err
	}
	// The engine persists this per source device, unlike deleting a pending record.
	ignored := append(device.IgnoredFolders, ignoredFolder{ID: id, Label: offer.Label, Time: time.Now().UTC().Format(time.RFC3339Nano)})
	if err = m.rest(ctx, "PATCH", "config/devices/"+url.PathEscape(device.ID), map[string]any{"ignoredFolders": ignored}, nil); err != nil {
		return err
	}
	query := url.Values{"folder": {id}, "device": {device.ID}}
	_ = m.rest(ctx, "DELETE", "cluster/pending/folders?"+query.Encode(), nil, nil)
	return nil
}

func (m *Manager) changeSharing(ctx context.Context, folder, device string, share bool) error {
	return m.changeSharingKey(ctx, folder, device, share, "")
}
func (m *Manager) changeSharingKey(ctx context.Context, folder, device string, share bool, password string) error {
	endpoint := "config/folders/" + url.PathEscape(folder)
	var cfg struct {
		Type    string            `json:"type"`
		Devices []json.RawMessage `json:"devices"`
	}
	if err := m.rest(ctx, "GET", endpoint, nil, &cfg); err != nil {
		return err
	}
	if share && !supportedMode(cfg.Type) {
		return errSpaceMode
	}
	if share {
		space, err := m.find(ctx, folder)
		if err != nil {
			return err
		}
		if err := m.finishMarker(ctx, &space); err != nil {
			return err
		}
	}
	index := -1
	for i, raw := range cfg.Devices {
		var member folderMember
		if err := json.Unmarshal(raw, &member); err != nil {
			return errors.New("空间成员状态不可用，请刷新。")
		}
		if member.DeviceID == device {
			index = i
			break
		}
	}
	if password != "" && index >= 0 {
		return errors.New("目标已加入该空间，不能直接转换为密文副本。")
	}
	if share == (index >= 0) {
		return nil
	}
	if share {
		member, err := json.Marshal(struct {
			DeviceID string `json:"deviceID"`
			Password string `json:"encryptionPassword,omitempty"`
		}{device, password})
		if err != nil {
			return err
		}
		cfg.Devices = append(cfg.Devices, member)
	} else {
		cfg.Devices = slices.Delete(cfg.Devices, index, index+1)
	}
	if err := m.rest(ctx, "PATCH", endpoint, map[string]any{"devices": cfg.Devices}, nil); err != nil {
		return err
	}
	delete(m.peerProgress, folderPeerKey{folder: folder, device: device})
	return nil
}

func (m *Manager) peerAction(ctx context.Context, req Request) (Snapshot, error) {
	id, err := m.peerID(req.DeviceID)
	if err != nil {
		return Snapshot{}, err
	}
	switch req.Action {
	case "confirm_device":
		err = m.confirmDevice(ctx, req, id)
	case "add_device", "remove_device", "set_device_paused":
		err = m.changeDevice(ctx, req, id)
	default:
		if req.ID == "" {
			return Snapshot{}, errors.New("缺少同步空间标识。")
		}
		if req.Action == "stop_sharing" {
			err = m.changeSharing(ctx, req.ID, id, false)
			break
		}
		device, getErr := m.deviceConfig(ctx, id)
		if getErr != nil {
			return Snapshot{}, getErr
		}
		switch req.Action {
		case "share_space":
			err = m.changeSharing(ctx, req.ID, id, true)
		case "accept_space":
			err = m.acceptInvitation(ctx, req, device)
		case "reject_space":
			err = m.rejectInvitation(ctx, req.ID, device)
		}
	}
	if err != nil {
		return Snapshot{}, err
	}
	return m.Snapshot(ctx), nil
}
