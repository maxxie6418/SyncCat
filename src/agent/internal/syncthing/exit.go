package syncthing

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type ExitObservation struct {
	Channel           string    `json:"channel"`
	Target            string    `json:"target"`
	TargetIP          string    `json:"targetIp,omitempty"`
	Executable        string    `json:"executable"`
	PID               int       `json:"pid"`
	ObservedAt        time.Time `json:"observedAt"`
	ConnectionStarted time.Time `json:"connectionStarted"`
	TCP               bool      `json:"tcpSocketMatched"`
	ProxyTCP          bool      `json:"proxySocketMatched"`
	RouteInterface    string    `json:"routeInterface,omitempty"`
	SystemProxy       *bool     `json:"systemProxy,omitempty"`
	ExplicitProxy     string    `json:"explicitProxy,omitempty"`
	Exit              string    `json:"exit"`
	TailnetTransport  string    `json:"tailnetTransport,omitempty"`
	TailnetRegion     string    `json:"tailnetRegion,omitempty"`
}

func (result *ExitObservation) AddTailnetPath(ctx context.Context, transport, endpoint, region string) {
	result.TailnetTransport, result.Target, result.TailnetRegion = transport, endpoint, region
	if target, err := netip.ParseAddrPort(endpoint); err == nil {
		result.TargetIP = target.Addr().Unmap().String()
		observed := checkHostRoute(ctx, result.PID, target)
		result.RouteInterface, result.SystemProxy = observed.Interface, observed.SystemProxy
	}
}

type hostRoute struct {
	Interface   string `json:"interface"`
	TCP         bool   `json:"tcp"`
	SystemProxy *bool  `json:"systemProxy"`
}

// Only return the endpoint. Proxy credentials, user info and URL parameters remain in the environment.
func proxyEndpoint(env []string) (hostPort string) {
	var configured string
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if key == "ALL_PROXY" {
			configured = value
			break
		}
		if strings.EqualFold(key, "all_proxy") {
			configured = value
		}
	}
	parsed, err := url.Parse(configured)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	port := parsed.Port()
	switch parsed.Scheme {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	case "socks5", "socks5h":
		if port == "" {
			port = "1080"
		}
	default:
		return ""
	}
	return net.JoinHostPort(parsed.Hostname(), port)
}

func matchesProxy(target netip.AddrPort, endpoint string) bool {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || port != strconv.Itoa(int(target.Port())) {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return target.Addr().Unmap().IsLoopback()
	}
	proxy, err := netip.ParseAddr(host)
	return err == nil && proxy.Unmap() == target.Addr().Unmap()
}

func literalProxy(endpoint string) (netip.AddrPort, bool) {
	if strings.HasPrefix(endpoint, "localhost:") {
		endpoint = "127.0.0.1:" + strings.TrimPrefix(endpoint, "localhost:")
	}
	addr, err := netip.ParseAddrPort(endpoint)
	if err != nil {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(addr.Addr().Unmap().WithZone(""), addr.Port()), true
}

func noDirectProxyFallback(env []string) bool {
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "ALL_PROXY_NO_FALLBACK") {
			return value == "1"
		}
	}
	return false
}

func (m *Manager) observeExit(ctx context.Context, id string) (ExitObservation, error) {
	peer, err := m.peerID(id)
	if err != nil {
		return ExitObservation{}, err
	}
	connections, err := m.engineAPI.connections(ctx)
	if err != nil {
		return ExitObservation{}, err
	}
	device := connections.Connections[peer]
	if !device.Connected {
		return ExitObservation{}, errors.New("设备尚未连接，请在传输期间重新核对。")
	}
	connection := device.mainConnection()
	if m.devicePath(peer, connection.Address, connection.Type) == "tailnet" {
		executable, _ := os.Executable()
		return ExitObservation{
			Channel: "tailnet", Executable: executable, PID: os.Getpid(),
			ObservedAt: time.Now().UTC(), ConnectionStarted: connection.StartedAt, Exit: "unknown",
		}, nil
	}
	env := m.cmd.Environ()
	result := ExitObservation{
		Channel: connectionPath(connection.Type), Target: connection.Address, Executable: m.binary,
		PID: m.cmd.Process.Pid, ObservedAt: time.Now().UTC(), ConnectionStarted: connection.StartedAt,
		ExplicitProxy: proxyEndpoint(env), Exit: "unknown",
	}
	addr, err := netip.ParseAddrPort(connection.Address)
	if err != nil {
		return result, nil
	}
	ip := addr.Addr().Unmap().WithZone("")
	addr = netip.AddrPortFrom(ip, addr.Port())
	result.TargetIP = ip.String()
	host := checkHostRoute(ctx, result.PID, addr)
	if proxy, ok := literalProxy(result.ExplicitProxy); ok && result.Channel == "tcp" && strings.HasSuffix(connection.Type, "-client") {
		proxyRoute := host
		if proxy != addr {
			proxyRoute = checkHostRoute(ctx, result.PID, proxy)
		}
		result.ProxyTCP = proxyRoute.TCP
		// Strict ALL_PROXY also covers connectors whose reported remote address is the
		// logical destination while the operating system sees the proxy socket.
		if proxyRoute.TCP && (matchesProxy(addr, result.ExplicitProxy) || (noDirectProxyFallback(env) && !host.TCP)) {
			result.Exit = "explicit-proxy"
			host.Interface = proxyRoute.Interface
		}
	}
	current, err := m.engineAPI.connections(ctx)
	if err != nil {
		return ExitObservation{}, err
	}
	currentDevice := current.Connections[peer]
	confirmed := currentDevice.mainConnection()
	if !currentDevice.Connected || confirmed.Address != connection.Address || confirmed.Type != connection.Type || !confirmed.StartedAt.Equal(connection.StartedAt) {
		return ExitObservation{}, errors.New("核对期间连接已变化，请重新核对。")
	}
	result.RouteInterface, result.SystemProxy, result.TCP = host.Interface, host.SystemProxy, host.TCP
	if result.Exit == "unknown" && host.TCP && result.Channel != "quic" && ip.IsLoopback() && result.ExplicitProxy == "" {
		result.Exit = "loopback"
	}
	return result, nil
}
