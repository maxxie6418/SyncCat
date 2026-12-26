package connectivity

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"synccat/agent/internal/syncthing"
)

func testProbeIdentity(t *testing.T) (string, tls.Certificate) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	fp := syncthing.DeviceFingerprint(der)
	// Insert separator/check-digit slots for the test-only device IDs.
	var id string
	for i := 0; i < len(fp); i += 13 {
		id += string(fp[i:i+13]) + "A"
	}
	return id, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
}

func probeConfigs(t *testing.T, path, direction string) (ProbeConfig, ProbeConfig) {
	t.Helper()
	idA, certA := testProbeIdentity(t)
	idB, certB := testProbeIdentity(t)
	a := ProbeConfig{Initiator: true, SessionID: "isolated-session", Path: path, Direction: direction,
		MaxBytes: 1<<20 + 13, Duration: time.Second, LocalID: idA, PeerID: idB, Certificate: certA}
	if path == "lan-tcp" {
		a.LocalIP = netip.MustParseAddr("192.168.66.2")
		a.PeerIP = netip.MustParseAddr("192.168.66.3")
	}
	b := a
	b.Initiator, b.LocalID, b.PeerID, b.Certificate = false, idB, idA, certB
	b.LocalIP, b.PeerIP = a.PeerIP, a.LocalIP
	return a, b
}

type probeTestConn struct {
	net.Conn
	delay       time.Duration
	payload     chan struct{}
	local, peer net.Addr
}

func (c *probeTestConn) Write(buf []byte) (int, error) {
	if len(buf) > 4096 {
		select {
		case c.payload <- struct{}{}:
		default:
		}
		if c.delay > 0 {
			time.Sleep(c.delay)
		}
	}
	return c.Conn.Write(buf)
}
func (c *probeTestConn) LocalAddr() net.Addr  { return c.local }
func (c *probeTestConn) RemoteAddr() net.Addr { return c.peer }

// The production private-IP checks stay active. Only the OS sockets are
// replaced, using a loopback listener with a simulated physical IP pair.
type probeTestSockets struct {
	delay          time.Duration
	payload        chan struct{}
	listenerClosed atomic.Bool
	accepted       atomic.Bool
	wrongSource    bool
	blockDial      chan struct{}
}
type probeTestListener struct {
	net.Listener
	addr    netip.AddrPort
	sockets *probeTestSockets
}

func (l *probeTestListener) Addr() net.Addr { return net.TCPAddrFromAddrPort(l.addr) }
func (l *probeTestListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.sockets.accepted.Store(true)
	src := netip.MustParseAddrPort("192.168.66.2:40555")
	if l.sockets.wrongSource {
		src = netip.MustParseAddrPort("192.168.66.5:40555")
	}
	return &probeTestConn{c, l.sockets.delay, l.sockets.payload, l.Addr(), net.TCPAddrFromAddrPort(src)}, nil
}
func (l *probeTestListener) Close() error {
	err := l.Listener.Close()
	l.sockets.listenerClosed.Store(true)
	return err
}
func (s *probeTestSockets) listen(ctx context.Context, ip netip.Addr) (net.Listener, error) {
	if ip != netip.MustParseAddr("192.168.66.3") {
		return nil, errProbe
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return &probeTestListener{listener, netip.AddrPortFrom(ip, probeEndpoint(listener.Addr()).Port()), s}, nil
}
func (s *probeTestSockets) dial(ctx context.Context, ip netip.Addr, to netip.AddrPort) (net.Conn, error) {
	if s.blockDial != nil {
		close(s.blockDial)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if ip != netip.MustParseAddr("192.168.66.2") || to.Addr() != netip.MustParseAddr("192.168.66.3") {
		return nil, errProbe
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), to.Port()).String())
	if err != nil {
		return nil, err
	}
	return &probeTestConn{c, s.delay, s.payload, net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 40555)), net.TCPAddrFromAddrPort(to)}, nil
}

func probeTestControl(t *testing.T, a, b ProbeConfig, s *probeTestSockets, protocol string) (*tls.Conn, *tls.Conn) {
	t.Helper()
	x, y := net.Pipe()
	t.Cleanup(func() { x.Close(); y.Close() })
	makeConfig := func(c ProbeConfig) *tls.Config {
		return &tls.Config{Certificates: []tls.Certificate{c.Certificate}, MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, ClientAuth: tls.RequireAnyClientCert, NextProtos: []string{protocol}, SessionTicketsDisabled: true}
	}
	client := tls.Client(&probeTestConn{x, s.delay, s.payload, x.LocalAddr(), x.RemoteAddr()}, makeConfig(a))
	server := tls.Server(&probeTestConn{y, s.delay, s.payload, y.LocalAddr(), y.RemoteAddr()}, makeConfig(b))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.HandshakeContext(ctx) }()
	if err := errors.Join(client.HandshakeContext(ctx), <-done); err != nil {
		t.Fatal(err)
	}
	return client, server
}

type probeTestResult struct {
	r   ProbeReport
	err error
}

func probeTestRun(t *testing.T, a, b ProbeConfig, s *probeTestSockets) ProbeReport {
	t.Helper()
	client, server := probeTestControl(t, a, b, s, probeProtocol)
	done := make(chan probeTestResult, 1)
	go func() { r, e := runProbe(t.Context(), server, b, s); done <- probeTestResult{r, e} }()
	got, err := runProbe(t.Context(), client, a, s)
	remote := <-done
	if err != nil || remote.err != nil || !reflect.DeepEqual(got, remote.r) || got.Path != a.Path || got.Direction != a.Direction || got.LatencyMs <= 0 {
		t.Fatalf("report mismatch: %+v %v / %+v %v", got, err, remote.r, remote.err)
	}
	if a.Path == "lan-tcp" && (!s.accepted.Load() || !s.listenerClosed.Load()) {
		t.Fatal("missing connection or leaked listener")
	}
	if (got.Upload == nil) != (a.Direction == "download") || (got.Download == nil) != (a.Direction == "upload") {
		t.Fatal("wrong direction")
	}
	for _, sample := range []*ProbeSample{got.Upload, got.Download} {
		if sample == nil {
			continue
		}
		if sample.Bytes <= 0 || sample.Bytes > a.MaxBytes || sample.ElapsedMs <= 0 || sample.ElapsedMs > float64(a.Duration.Milliseconds()) || sample.BytesPerSecond <= 0 {
			t.Fatal("invalid sample", sample)
		}
		t.Logf("path=%s rtt=%.4fms sample=%+v", a.Path, got.LatencyMs, *sample)
	}
	return got
}

func TestProbeAgreement(t *testing.T) {
	for _, path := range []string{"tailnet", "lan-tcp"} {
		for _, dir := range []string{"upload", "download", "both"} {
			t.Run(path+"-"+dir, func(t *testing.T) {
				a, b := probeConfigs(t, path, dir)
				got := probeTestRun(t, a, b, &probeTestSockets{})
				if got.Upload != nil && got.Upload.Bytes != a.MaxBytes || got.Download != nil && got.Download.Bytes != a.MaxBytes {
					t.Fatal("wrong byte cap")
				}
			})
		}
	}
}

// The entire exchange can complete inside one Windows system clock tick.
// It still needs a measured RTT and a valid, matching receiver receipt.
func TestProbeShortSample(t *testing.T) {
	a, b := probeConfigs(t, "tailnet", "both")
	a.MaxBytes, b.MaxBytes = 1, 1
	report := probeTestRun(t, a, b, &probeTestSockets{})
	if report.Upload.Bytes != 1 || report.Download.Bytes != 1 {
		t.Fatal("short transfer was not accounted for")
	}
}

func TestProbeTimeBoundAndFraming(t *testing.T) {
	for _, path := range []string{"tailnet", "lan-tcp"} {
		a, b := probeConfigs(t, path, "both")
		a.MaxBytes, b.MaxBytes = probeBytes, probeBytes
		a.Duration, b.Duration = 100*time.Millisecond, 100*time.Millisecond
		report := probeTestRun(t, a, b, &probeTestSockets{delay: 3 * time.Millisecond})
		if report.Upload.Bytes >= probeBytes || report.Download.Bytes >= probeBytes {
			t.Fatal("rate fixture did not reach deadline")
		}
	}
}

func TestProbeInvalidPlan(t *testing.T) {
	for _, change := range []func(*ProbeConfig){
		func(p *ProbeConfig) { p.Path = "quic" }, func(p *ProbeConfig) { p.Path = "relay" }, func(p *ProbeConfig) { p.SessionID = "" },
		func(p *ProbeConfig) { p.Direction = "all" }, func(p *ProbeConfig) { p.LocalID = p.PeerID }, func(p *ProbeConfig) { p.PeerID = p.LocalID },
		func(p *ProbeConfig) { p.MaxBytes = 0 }, func(p *ProbeConfig) { p.MaxBytes = probeBytes + 1 }, func(p *ProbeConfig) { p.Duration = probeTime + time.Millisecond },
		func(p *ProbeConfig) { p.Duration = 0 }, func(p *ProbeConfig) { p.Duration = time.Nanosecond }, func(p *ProbeConfig) { p.Certificate = tls.Certificate{} },
	} {
		a, b := probeConfigs(t, "tailnet", "both")
		x, _ := probeTestControl(t, a, b, &probeTestSockets{}, probeProtocol)
		change(&a)
		if _, err := RunProbe(t.Context(), x, a); err == nil {
			t.Fatal("invalid plan accepted")
		}
	}
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "203.0.113.8", "100.64.0.1", "::", "::1", "::ffff:192.168.66.2", "169.254.1.1", "192.168.66.3", "fd7a:115c:a1e0::1"} {
		if probeLANPair(netip.MustParseAddr(ip), netip.MustParseAddr("192.168.66.3")) {
			t.Fatal("accepted unsafe address", ip)
		}
	}
	a, b := probeConfigs(t, "tailnet", "both")
	x, _ := probeTestControl(t, a, b, &probeTestSockets{}, "synccat-other/1")
	if _, err := RunProbe(t.Context(), x, a); err == nil {
		t.Fatal("wrong ALPN accepted")
	}
	left, right := net.Pipe()
	defer right.Close()
	if _, err := RunProbe(t.Context(), left, a); err == nil {
		t.Fatal("accepted unauthenticated stream")
	}
}

func TestProbeRefusalAndCancel(t *testing.T) {
	for _, path := range []string{"tailnet", "lan-tcp"} {
		for _, reason := range []string{"session", "limit", "direction", "client", "server", "source", "dial", "offline"} {
			if path != "lan-tcp" && (reason == "source" || reason == "dial") {
				continue
			}
			t.Run(path+"-"+reason, func(t *testing.T) {
				a, b := probeConfigs(t, path, "both")
				sockets := &probeTestSockets{delay: 3 * time.Millisecond, payload: make(chan struct{}, 1)}
				x, y := probeTestControl(t, a, b, sockets, probeProtocol)
				ctxA, cancelA := context.WithCancel(t.Context())
				ctxB, cancelB := context.WithCancel(t.Context())
				defer cancelA()
				defer cancelB()
				switch reason {
				case "session":
					b.SessionID = "other-session"
				case "limit":
					b.MaxBytes--
				case "direction":
					b.Direction = "download"
				case "source":
					sockets.wrongSource = true
				case "dial":
					sockets.blockDial = make(chan struct{})
				}
				done := make(chan error, 2)
				go func() { _, err := runProbe(ctxA, x, a, sockets); done <- err }()
				go func() { _, err := runProbe(ctxB, y, b, sockets); done <- err }()
				if reason == "client" || reason == "server" || reason == "dial" || reason == "offline" {
					select {
					case <-sockets.payload:
						if reason == "offline" {
							_ = x.NetConn().Close()
						} else if reason == "client" {
							cancelA()
						} else {
							cancelB()
						}
					case <-sockets.blockDial:
						cancelB()
					case <-time.After(2 * time.Second):
						t.Fatal("missing transfer")
					}
				}
				for range 2 {
					select {
					case err := <-done:
						if err == nil {
							t.Fatal("failed probe reported success")
						}
					case <-time.After(time.Second):
						t.Fatal("stuck transfer")
					}
				}
				if path == "lan-tcp" && (reason == "dial" || reason == "source" || reason == "client" || reason == "server" || reason == "offline") && !sockets.listenerClosed.Load() {
					t.Fatal("LAN listener leaked")
				}
			})
		}
	}
}

func TestProbeBogusReceipt(t *testing.T) {
	x, y := net.Pipe()
	defer x.Close()
	defer y.Close()
	go func() {
		_, _ = y.Write([]byte{probeReady})
		_, _ = io.ReadFull(y, make([]byte, 5))
		var ack [16]byte
		binary.BigEndian.PutUint64(ack[:8], 4)
		binary.BigEndian.PutUint64(ack[8:], 100)
		_, _ = y.Write(ack[:])
	}()
	cfg := ProbeConfig{MaxBytes: 3, Duration: time.Second}
	if result, err := cfg.measure(t.Context(), x, true); err == nil || result != nil {
		t.Fatal("accepted count beyond transmitted payload")
	}
}

func TestProbeLANBinding(t *testing.T) {
	for _, reason := range []string{"control", "peer"} {
		t.Run(reason, func(t *testing.T) {
			a, b := probeConfigs(t, "lan-tcp", "both")
			x, y := net.Pipe()
			defer x.Close()
			defer y.Close()
			proof := make([]byte, 64)
			other := make([]byte, 64)
			if reason == "control" {
				other[0] = 1
			} else {
				_, b.Certificate = testProbeIdentity(t)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := b.lanTLS(ctx, y, other)
				y.Close()
				done <- err
			}()
			_, err := a.lanTLS(ctx, x, proof)
			x.Close()
			if remote := <-done; err == nil || remote == nil {
				t.Fatal("accepted wrong LAN identity or another control session")
			}
		})
	}
}
