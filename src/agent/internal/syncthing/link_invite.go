package syncthing

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base32"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CertificateMatchesDevice compares the certificate fingerprint used by Syncthing.
func CertificateMatchesDevice(certificate []byte, device string) bool {
	return DeviceFingerprint(certificate).Matches(device)
}

type Fingerprint string

// DeviceFingerprint hashes a presented certificate once even when several
// paired devices could be eligible for an initial association.
func DeviceFingerprint(certificate []byte) Fingerprint {
	fingerprint := sha256.Sum256(certificate)
	return Fingerprint(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(fingerprint[:]))
}

func (f Fingerprint) Matches(device string) bool {
	canonical, err := normalizeDeviceID(device)
	if err != nil {
		return false
	}
	id := strings.ReplaceAll(canonical, "-", "")
	return id[0:13]+id[14:27]+id[28:41]+id[42:55] == string(f)
}

func (m *Manager) InviteIdentity(ctx context.Context) (string, tls.Certificate, error) {
	if state, _ := m.status(ctx); state != "ready" {
		return "", tls.Certificate{}, errUnavailable
	}
	pair, err := m.IdentityCertificate()
	if err != nil {
		return "", tls.Certificate{}, err
	}
	return m.device, pair, nil
}

// IdentityCertificate requires a successful Health or status check under the
// same manager gate. Cached results are valid only for this engine generation.
func (m *Manager) IdentityCertificate() (tls.Certificate, error) {
	if !m.verified || m.cmd == nil {
		return tls.Certificate{}, errUnavailable
	}
	select {
	case <-m.done:
		return tls.Certificate{}, errUnavailable
	default:
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(m.home, "cert.pem"), filepath.Join(m.home, "key.pem"))
	if err != nil || len(pair.Certificate) != 1 || !CertificateMatchesDevice(pair.Certificate[0], m.device) {
		return tls.Certificate{}, errors.New("无法核验本机同步设备证书。")
	}
	return pair, nil
}

func (m *Manager) InviteSpace(ctx context.Context, id string) (Space, uint16, error) {
	if state, _ := m.status(ctx); state != "ready" {
		return Space{}, 0, errUnavailable
	}
	if err := m.prepareNetwork(ctx); err != nil {
		return Space{}, 0, err
	}
	space, err := m.find(ctx, id)
	if err != nil {
		return Space{}, 0, err
	}
	if !supportedMode(space.Mode) || space.MarkerName == pendingMarker {
		return Space{}, 0, errors.New("此空间目前无法生成邀请。")
	}
	if m.nativePort != 0 {
		return space, m.nativePort, nil
	}
	var options struct {
		ListenAddresses []string
	}
	if err := m.rest(ctx, "GET", "config/options", nil, &options); err != nil {
		return Space{}, 0, err
	}
	for _, address := range options.ListenAddresses {
		parsed, err := url.Parse(address)
		if err != nil || parsed.Scheme != "tcp" {
			continue
		}
		if port, err := strconv.ParseUint(parsed.Port(), 10, 16); err == nil && port != 0 {
			return space, uint16(port), nil
		}
	}
	return space, 0, nil
}

func (m *Manager) ensureInvitationDevice(ctx context.Context, peer string, addresses []string) (bool, error) {
	device, err := m.deviceConfig(ctx, peer)
	if err == nil {
		if device.Paused {
			return false, errors.New("此设备已暂停，请先恢复。")
		}
		return false, nil
	}
	if !errors.Is(err, errDeviceAbsent) {
		return false, err
	}
	if err := m.changeDevice(ctx, Request{Action: "add_device"}, peer); err != nil {
		return false, err
	}
	if len(addresses) != 0 {
		if err := m.WritePeerRouting(ctx, peer, addresses, nil); err != nil {
			m.undoInvitationDevice(ctx, peer)
			return false, err
		}
	}
	return true, nil
}

func (m *Manager) undoInvitationDevice(ctx context.Context, device string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = m.changeDevice(cleanup, Request{Action: "remove_device"}, device)
}

func (m *Manager) AuthorizeLinkInvite(ctx context.Context, folder, device, mode string) (bool, error) {
	space, _, err := m.InviteSpace(ctx, folder)
	if err != nil {
		return false, err
	}
	if mode == modeTwoWay && space.Mode != modeTwoWay {
		return false, errors.New("发出邀请后空间同步模式已改变，请重新生成链接。")
	}
	peer, err := m.peerID(device)
	if err != nil {
		return false, err
	}
	added, err := m.ensureInvitationDevice(ctx, peer, nil)
	if err != nil {
		return false, err
	}
	if err := m.changeSharing(ctx, folder, peer, true); err != nil {
		if added {
			m.undoInvitationDevice(ctx, peer)
		}
		return false, err
	}
	return added, nil
}

// LinkShareActive only checks the original grant. A binding retry must never
// add back a device or folder membership that the user has removed.
func (m *Manager) LinkShareActive(ctx context.Context, folder, device, mode string) (bool, error) {
	space, err := m.find(ctx, folder)
	if errors.Is(err, errSpaceAbsent) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !supportedMode(space.Mode) || space.MarkerName == pendingMarker || mode == modeTwoWay && space.Mode != modeTwoWay {
		return false, nil
	}
	if !slices.Contains(space.Members, folderMember{DeviceID: device}) {
		return false, nil
	}
	_, err = m.deviceConfig(ctx, device)
	if errors.Is(err, errDeviceAbsent) {
		return false, nil
	}
	return err == nil, err
}

func (m *Manager) CheckLinkDestination(ctx context.Context, req Request) (string, error) {
	if state, _ := m.status(ctx); state != "ready" {
		return "", errUnavailable
	}
	if req.Mode != modeTwoWay && req.Mode != modeReceive {
		return "", errSpaceMode
	}
	peer, err := m.peerID(req.DeviceID)
	if err != nil {
		return "", err
	}
	path, existing, err := m.invitationDestination(ctx, req, peer)
	if err == nil && existing == nil {
		err = m.checkEmptyInvitationDirectory(path, req.Path)
	}
	return path, err
}

func (m *Manager) JoinLinkSpace(ctx context.Context, req Request, addresses []string) (bool, error) {
	path, err := m.CheckLinkDestination(ctx, req)
	if err != nil {
		return false, err
	}
	if err = m.prepareNetwork(ctx); err != nil {
		return false, err
	}
	peer, _ := m.peerID(req.DeviceID)
	_, existing, err := m.invitationDestination(ctx, req, peer)
	if err != nil {
		return false, err
	}
	if existing != nil {
		if existing.MarkerName == pendingMarker {
			return false, m.finishMarker(ctx, existing)
		}
		return false, nil
	}
	added, err := m.ensureInvitationDevice(ctx, peer, addresses)
	if err != nil {
		return false, err
	}
	if err = m.registerFolder(ctx, req.ID, path, req.Label, req.Mode, []folderMember{{DeviceID: m.device}, {DeviceID: peer}}); err != nil {
		if added {
			// Keep a device if the folder was already recorded or the state is uncertain.
			check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_, folderErr := m.find(check, req.ID)
			cancel()
			if errors.Is(folderErr, errSpaceAbsent) {
				m.undoInvitationDevice(ctx, peer)
			}
		}
		return false, err
	}
	return added, nil
}
