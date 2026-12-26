package syncthing

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"synccat/agent/internal/observe"
)

type Manager struct {
	priority       *priorityLease
	priorityLoaded bool
	engineAPI
	root, home, binary, expected, app string
	device, version                   string
	lastError                         string
	cmd                               *exec.Cmd
	done                              chan struct{}
	lock                              *os.File
	started                           time.Time
	engineMemoryBytes                 *int64
	dataPorts                         []string
	discovery                         map[string]discoveryHealth
	verified                          bool
	nativeSync, networkPrepared       bool
	nativePort                        uint16
	spaceRoot, nasSpaceRoot           string
	markerReviews                     map[string]markerReview
	folderIcon                        string
	iconReviews                       map[string]string
	queueSample                       queueSample
	peerProgress                      map[folderPeerKey]PeerProgress
	names                             deviceNames
	namesErr                          error
	pairingUntil                      time.Time
	scanCtx                           context.Context
	cancelScans                       context.CancelFunc
	scans                             map[string]*scanJob
	signals                           *liveSignals
	resourceUndo                      map[string]ResourceChange
	networkUndo                       map[string]networkHistory
	inviteNetworkChanged              chan struct{}
	tailnetPath                       func(device, address string) bool
	beforePeerRegistration            func(device string) error
}

func (m *Manager) SetTailnetPathProbe(probe func(device, address string) bool) { m.tailnetPath = probe }

// SetPeerRegistrationGuard lets the owner clear stale routing state before a
// new pairing, including devices added through an invitation.
func (m *Manager) SetPeerRegistrationGuard(guard func(device string) error) {
	m.beforePeerRegistration = guard
}

type engineAPI struct {
	address, key string
	client       *http.Client
}
type Snapshot struct {
	PeerSessions      bool                    `json:"peerSessions,omitempty"`
	PeerRequests      int                     `json:"peerRequests,omitempty"`
	ListenerChanged   int64                   `json:"listenerChanged,omitempty"`
	NASHostRoot       string                  `json:"nasHostRoot,omitempty"`
	VolumeHostRoot    string                  `json:"volumeHostRoot,omitempty"`
	VolumeName        string                  `json:"volumeName,omitempty"`
	AppVersion        string                  `json:"appVersion"`
	Expected          string                  `json:"expectedEngineVersion"`
	EngineVersion     string                  `json:"engineVersion"`
	State             string                  `json:"engineState"`
	Device            string                  `json:"deviceId"`
	DeviceName        string                  `json:"deviceName,omitempty"`
	NetworkState      string                  `json:"networkState,omitempty"`
	LocalInterfaces   []networkInterface      `json:"localInterfaces,omitempty"`
	DataPorts         []string                `json:"dataPorts,omitempty"`
	EngineStartedAt   string                  `json:"engineStartedAt,omitempty"`
	EngineMemoryBytes *int64                  `json:"engineMemoryBytes,omitempty"`
	EngineUsage       *observe.Usage          `json:"engineUsage,omitempty"`
	OnlineDeviceCount *int                    `json:"onlineDeviceCount,omitempty"`
	Traffic           *TransferTotals         `json:"traffic,omitempty"`
	ObservedAt        string                  `json:"observedAt"`
	Error             string                  `json:"error"`
	Spaces            []Space                 `json:"spaces"`
	NASStorage        bool                    `json:"nasStorage,omitempty"`
	TransferPaused    bool                    `json:"transferPaused,omitempty"`
	Devices           []Device                `json:"devices"`
	PendingDevices    []pendingDevice         `json:"pendingDevices"`
	PairingClosesAt   int64                   `json:"pairingClosesAt,omitempty"`
	Invitations       []Invitation            `json:"invitations"`
	Observation       *observe.Status         `json:"observation,omitempty"`
	TailnetVersion    string                  `json:"tailnetVersion,omitempty"`
	ActivityAvailable bool                    `json:"activityAvailable,omitempty"`
	ActivityRetention *observe.RetentionLimit `json:"activityRetention,omitempty"`
	ConfigDirectory   string                  `json:"configDirectory,omitempty"`
	DataDirectory     string                  `json:"dataDirectory,omitempty"`
}

type TransferTotals struct {
	At            string `json:"at"`
	InBytesTotal  int64  `json:"inBytesTotal"`
	OutBytesTotal int64  `json:"outBytesTotal"`
}

var (
	errUnavailable = errors.New("引擎尚未就绪，请刷新或重试启动。")
	errRejected    = errors.New("引擎未接受操作，请刷新状态后重试。")
	errIncomplete  = errors.New("引擎状态响应不完整。")
)

func New(binary, root, app, expected string) (*Manager, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(binary) {
		return nil, errors.New("引擎及数据目录必须使用绝对路径。")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, errors.New("应用数据目录不可写。")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, errors.New("应用数据目录不可用。")
	}
	lock, err := os.OpenFile(filepath.Join(root, "synccat-agent.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, errors.New("无法打开应用数据目录锁。")
	}
	if err = lockFile(lock); err != nil {
		lock.Close()
		return nil, errors.New("已有管理进程使用此应用数据目录。")
	}
	return &Manager{binary: binary, root: root, home: filepath.Join(root, "managed-engine"), app: app, expected: expected, lock: lock,
		nativeSync: true, peerProgress: make(map[folderPeerKey]PeerProgress)}, nil
}

// NewService confines folder registration to the service's data mount and uses a stable sync port.
func NewService(binary, state, spaces, app, expected string, port uint16) (*Manager, error) {
	if port == 0 || !filepath.IsAbs(spaces) {
		return nil, errors.New("服务节点需要绝对空间目录和固定同步端口。")
	}
	spaceRoot, err := filepath.EvalSymlinks(spaces)
	if err != nil {
		return nil, errors.New("空间数据目录不可用。")
	}
	info, err := os.Stat(spaceRoot)
	if err != nil || !info.IsDir() || filepath.Dir(spaceRoot) == spaceRoot {
		return nil, errors.New("空间数据目录必须是独立目录。")
	}
	m, err := New(binary, state, app, expected)
	if err != nil {
		return nil, err
	}
	if overlap(m.root, spaceRoot) {
		m.Close()
		return nil, errors.New("空间数据目录与应用状态目录重叠。")
	}
	m.nativePort, m.spaceRoot = port, spaceRoot
	return m, nil
}

// Start returns after spawning. Snapshot verifies the responding engine before exposing any business action.
func (m *Manager) Start(ctx context.Context) error {
	m.stop()
	m.lastError = ""
	m.markerReviews = make(map[string]markerReview)
	m.iconReviews = make(map[string]string)
	if err := m.launch(ctx); err != nil {
		m.lastError = err.Error()
		return err
	}
	return nil
}

// Done closes when the currently managed process exits. Call after a successful Start.
func (m *Manager) Done() <-chan struct{} { return m.done }

func (m *Manager) Health(ctx context.Context) error {
	state, reason := m.status(ctx)
	if state != "ready" {
		if reason != "" {
			return errors.New(reason)
		}
		return errUnavailable
	}
	return m.prepareNetwork(ctx)
}
func (m *Manager) probe(ctx context.Context, args ...string) ([]byte, error) {
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return m.command(probe, args...).Output()
}
func (m *Manager) launch(ctx context.Context) error {
	out, err := m.probe(ctx, "--version")
	if err != nil {
		return errors.New("找不到或无法运行随包官方引擎，请检查安装。")
	}
	version := strings.Fields(string(out))
	if len(version) < 2 || version[1] != m.expected {
		return errors.New("官方引擎版本与应用锁定版本不一致。")
	}
	if err = m.prepare(ctx); err != nil {
		return err
	}
	id, err := m.probe(ctx, "device-id", "--home", m.home)
	if err != nil || len(strings.TrimSpace(string(id))) != 63 {
		return errors.New("无法核实本机引擎证书身份。")
	}
	m.device = strings.TrimSpace(string(id))
	data, err := os.ReadFile(filepath.Join(m.home, "config.xml"))
	var cfg struct {
		GUI guiConfig `xml:"gui"`
	}
	if err != nil || xml.Unmarshal(data, &cfg) != nil || cfg.GUI.APIKey == "" || cfg.GUI.User == "" || cfg.GUI.Password == "" {
		return errors.New("独立引擎配置或授权信息不可用。")
	}
	m.key = cfg.GUI.APIKey
	m.address, err = freeAddress()
	if err != nil {
		return errors.New("无法分配本地引擎管理端口。")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Syncthing creates its own GUI certificate. Pin the exact leaf before sending any HTTP headers.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			cert, err := os.ReadFile(filepath.Join(m.home, "https-cert.pem"))
			block, _ := pem.Decode(cert)
			if err != nil || block == nil || len(state.PeerCertificates) == 0 || !bytes.Equal(block.Bytes, state.PeerCertificates[0].Raw) {
				return errors.New("引擎证书不匹配。")
			}
			return nil
		},
	}}
	m.client = &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// This pinned engine supports STMONITORED for its single inner process. Go owns restart and cleanup.
	cmd := m.command(context.Background(), "serve", "--home", m.home, "--no-browser", "--no-upgrade", "--no-restart", "--log-file=-", "--gui-address=https://"+m.address)
	cmd.Env = append(cmd.Env, "STMONITORED=yes")
	if err = cmd.Start(); err != nil {
		return errors.New("无法启动本机同步引擎。")
	}
	m.cmd = cmd
	m.scanCtx, m.cancelScans = context.WithCancel(context.Background())
	m.scans = make(map[string]*scanJob)
	m.signals = newSignals()
	done := make(chan struct{})
	m.done = done
	m.started = time.Now()
	go func() { _ = cmd.Wait(); close(done) }()
	return nil
}

func (m engineAPI) rest(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+m.address+"/rest/"+path, reader)
	if err != nil {
		return errUnavailable
	}
	req.Header.Set("X-API-Key", m.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := m.client.Do(req)
	if err != nil {
		return errUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errRejected
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out); err != nil {
		return errIncomplete
	}
	return nil
}
func (m *Manager) status(ctx context.Context) (state, reason string) {
	if m.cmd == nil {
		return "unavailable", m.lastError
	}
	select {
	case <-m.done:
		return "unavailable", "引擎已退出，可重试启动。"
	default:
	}
	statusCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var status struct {
		MyID                    string
		Alloc                   *int64
		ConnectionServiceStatus map[string]dataListener
		DiscoveryStatus         map[string]discoveryHealth
	}
	if err := m.rest(statusCtx, "GET", "system/status", nil, &status); err != nil {
		if !m.verified && time.Since(m.started) < 20*time.Second {
			return "starting", ""
		}
		return "unavailable", "本机引擎未响应，可重试启动。"
	}
	if status.MyID != m.device {
		m.verified = false
		return "unavailable", "本机引擎身份校验失败。"
	}
	if !m.verified {
		var info struct{ Version string }
		if m.rest(statusCtx, "GET", "system/version", nil, &info) != nil || info.Version != m.expected {
			return "unavailable", "本机引擎版本核验失败。"
		}
		m.version = info.Version
		m.verified = true
	}
	m.engineMemoryBytes = status.Alloc
	m.discovery = status.DiscoveryStatus
	m.dataPorts = listeningDataPorts(status.ConnectionServiceStatus)
	return "ready", ""
}
func (m *Manager) Snapshot(ctx context.Context) Snapshot {
	m.queueSample = queueSample{}
	sampled := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	state, reason := m.status(ctx)
	if state == "ready" {
		if err := m.prepareNetwork(ctx); err != nil {
			state, reason = "unavailable", "无法启用原生同步配置，请重启引擎后重试。"
		}
	}
	result := Snapshot{AppVersion: m.app, Expected: m.expected, EngineVersion: m.version, State: state, Error: reason, Spaces: []Space{}, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	result.NASStorage = m.nasSpaceRoot != ""
	result.DeviceName, _ = os.Hostname()
	if m.pairingOpen() {
		result.PairingClosesAt = m.pairingUntil.UnixMilli()
		if state == "ready" {
			result.PendingDevices, _ = m.pendingDevices(ctx)
		}
	}
	if state == "ready" {
		result.Device = m.device
		result.EngineStartedAt = m.started.UTC().Format(time.RFC3339Nano)
		result.LocalInterfaces, result.NetworkState = localNetwork(m.discovery)
		result.DataPorts = m.dataPorts
		spaces, err := m.spaces(ctx, true)
		if err != nil {
			result.State = "unavailable"
			result.Error = err.Error()
		} else {
			if err := m.loadPriority(); err != nil {
				result.Error = err.Error()
			} else if m.priority != nil {
				for i := range spaces {
					if spaces[i].ID == m.priority.Target {
						spaces[i].PriorityUntil = m.priority.Until.UnixMilli()
						if m.priority.Until.IsZero() {
							result.Error = errPriority.Error()
						}
					}
				}
			} else {
				for i := range spaces {
					if spaces[i].needItems <= 0 {
						continue
					}
					other := priorityPair(spaces, spaces[i].ID)
					if other == "" {
						continue
					}
					if slots, err := m.slots(ctx); err == nil && slots == 1 {
						for j := range spaces {
							spaces[j].PriorityCandidate = j == i || spaces[j].ID == other
						}
					}
					break
				}
			}
			result.Spaces = spaces
			result.TransferPaused = m.transferPaused(spaces)
			result.EngineMemoryBytes = m.engineMemoryBytes
			m.observePeers(ctx, m.engineAPI, &result)
			m.signals.decorate(&result)
			m.queueSample = newQueueSample(sampled, spaces)
			if m.namesErr != nil {
				result.Error = m.namesErr.Error()
			}
		}
	}
	return result
}

func (m *Manager) ComponentVersions() (app, engine string) {
	return m.app, m.expected
}

func (m *Manager) LocalDirectories() (config, data string) { return m.home, m.root }
func (m *Manager) stop() {
	if m.priority != nil && m.cmd != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = m.releasePriority(ctx)
		cancel()
	}
	m.priority = nil
	m.priorityLoaded = false
	m.pairingUntil = time.Time{}
	if m.cancelScans != nil {
		m.cancelScans()
		m.cancelScans = nil
		m.scans = nil
	}
	if m.cmd != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if state, _ := m.status(ctx); state == "ready" {
			_ = m.rest(ctx, "POST", "system/shutdown", nil, nil)
		}
		cancel()
		select {
		case <-m.done:
		case <-time.After(2 * time.Second):
			_ = m.cmd.Process.Kill()
			<-m.done
		}
	}
	if m.client != nil {
		m.client.CloseIdleConnections()
	}
	m.cmd = nil
	m.client = nil
	m.verified = false
	m.networkPrepared = false
	m.queueSample = queueSample{}
	m.names, m.namesErr = deviceNames{}, nil
	m.device = ""
	m.version = ""
	m.key = ""
}
func (m *Manager) Close() { m.stop(); _ = m.lock.Close() }
