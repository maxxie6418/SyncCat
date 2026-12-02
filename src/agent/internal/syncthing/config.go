package syncthing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type guiConfig struct {
	Enabled  bool   `xml:"enabled,attr"`
	TLS      bool   `xml:"tls,attr"`
	Address  string `xml:"address"`
	User     string `xml:"user"`
	Password string `xml:"password"`
	APIKey   string `xml:"apikey"`
}
type options struct {
	Listen       string `xml:"listenAddress"`
	Local        bool   `xml:"localAnnounceEnabled"`
	Global       bool   `xml:"globalAnnounceEnabled"`
	NAT          bool   `xml:"natEnabled"`
	Relays       bool   `xml:"relaysEnabled"`
	Upgrades     int    `xml:"autoUpgradeIntervalH"`
	Usage        int    `xml:"urAccepted"`
	CrashReports bool   `xml:"crashReportingEnabled"`
	Browser      bool   `xml:"startBrowser"`
}
type initialConfig struct {
	XMLName xml.Name `xml:"configuration"`
	Version int      `xml:"version,attr"`
	Device  struct {
		ID string `xml:"id,attr"`
	} `xml:"device"`
	GUI     guiConfig `xml:"gui"`
	Options options   `xml:"options"`
}

func randomToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.binary, args...)
	// A user's STGUIADDRESS, STGUIAPIKEY or STCONFDIR must never redirect this instance.
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "ST") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	quiet(cmd)
	return cmd
}

func freeAddress() (string, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := l.Addr().String()
	return addr, l.Close()
}

func (m *Manager) prepare(ctx context.Context) error {
	marker := filepath.Join(m.home, "synccat-owned")
	owner, err := os.ReadFile(marker)
	if err == nil && string(owner) == "1\n" {
		return nil
	}
	if _, err = os.Lstat(m.home); !errors.Is(err, os.ErrNotExist) {
		return errors.New("引擎目录已有未知内容，请检查应用数据目录。")
	}

	stage, err := os.MkdirTemp(m.root, ".bootstrap-")
	if err != nil {
		return errors.New("无法创建独立引擎目录。")
	}
	// Only this freshly created private staging directory can be removed.
	defer os.RemoveAll(stage)
	password, err := randomToken(32)
	if err != nil {
		return errors.New("无法初始化引擎凭据。")
	}
	t, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	generate := m.command(t, "generate", "--home", stage, "--no-port-probing", "--gui-user", "synccat", "--gui-password", "-")
	generate.Stdin = strings.NewReader(password + "\n")
	if err = generate.Run(); err != nil {
		return errors.New("官方引擎无法生成独立配置。")
	}
	path := filepath.Join(stage, "config.xml")
	data, err := os.ReadFile(path)
	var cfg initialConfig
	if err != nil || xml.Unmarshal(data, &cfg) != nil || cfg.Device.ID == "" || cfg.GUI.APIKey == "" || cfg.GUI.Password == "" || cfg.Version == 0 {
		return errors.New("生成的引擎配置不完整。")
	}
	// Build a fresh local-only profile before the first serve. No generated folder is imported.
	cfg.GUI.Enabled = true
	cfg.GUI.TLS = true
	cfg.GUI.Address = "127.0.0.1:0"
	cfg.Options = options{Listen: "tcp://127.0.0.1:0", Usage: -1}
	data, err = xml.MarshalIndent(cfg, "", "    ")
	if err != nil || os.WriteFile(path, data, 0600) != nil || os.WriteFile(filepath.Join(stage, "synccat-owned"), []byte("1\n"), 0600) != nil || os.Rename(stage, m.home) != nil {
		return errors.New("无法保存独立引擎配置。")
	}
	return nil
}
