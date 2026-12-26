package connectivity

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
	"unicode/utf8"

	"synccat/agent/internal/syncthing"
)

const (
	probeProtocol    = "synccat-probe/1"
	probeLANProtocol = "synccat-lan-probe/1"
	probeBytes       = 64 << 20
	probeTime        = 10 * time.Second
	probeSetup       = 5 * time.Second
	probeGrace       = 2 * time.Second
)

var errProbe = errors.New("测速未完成，请检查双方授权和连接后重试。")

// ProbeConfig is the intersection already authorized by the session layer.
// Direction and the two samples are always relative to the initiator.
type ProbeConfig struct {
	Initiator                  bool
	SessionID, LocalID, PeerID string
	Path, Direction            string
	MaxBytes                   int64
	Duration                   time.Duration
	Certificate                tls.Certificate
	LocalIP, PeerIP            netip.Addr
}

type ProbeReport struct {
	Path      string       `json:"path"`
	Direction string       `json:"direction"`
	LatencyMs float64      `json:"latencyMs"`
	Upload    *ProbeSample `json:"upload,omitempty"`
	Download  *ProbeSample `json:"download,omitempty"`
}

type ProbeSample struct {
	Bytes          int64   `json:"bytes"`
	ElapsedMs      float64 `json:"elapsedMs"`
	BytesPerSecond float64 `json:"bytesPerSecond"`
}

// RunProbe owns the dedicated TLS stream until it returns. Its caller must
// cancel ctx on pause, revocation, loss of pairing or a change of route.
func RunProbe(ctx context.Context, conn net.Conn, cfg ProbeConfig) (ProbeReport, error) {
	return runProbe(ctx, conn, cfg, tcpProbeNetwork{})
}

func runProbe(ctx context.Context, conn net.Conn, cfg ProbeConfig, network probeNetwork) (ProbeReport, error) {
	control, ok := conn.(*tls.Conn)
	if !ok || control == nil {
		if !ok && conn != nil {
			_ = conn.Close()
		}
		return ProbeReport{}, errProbe
	}
	// Underlying I/O must unblock even when a TLS write is outstanding.
	defer control.NetConn().Close()
	stop := context.AfterFunc(ctx, func() { _ = control.NetConn().Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return ProbeReport{}, err
	}
	result, err := cfg.execute(ctx, control, network)
	if ctx.Err() != nil {
		return ProbeReport{}, ctx.Err()
	}
	if err != nil {
		return ProbeReport{}, errProbe
	}
	return result, nil
}

func (cfg ProbeConfig) execute(ctx context.Context, control *tls.Conn, network probeNetwork) (ProbeReport, error) {
	state := control.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != probeProtocol ||
		len(state.PeerCertificates) != 1 || len(cfg.Certificate.Certificate) != 1 || cfg.Certificate.PrivateKey == nil ||
		!syncthing.CertificateMatchesDevice(cfg.Certificate.Certificate[0], cfg.LocalID) ||
		!syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, cfg.PeerID) ||
		syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, cfg.LocalID) ||
		len(cfg.SessionID) == 0 || len(cfg.SessionID) > 256 || !utf8.ValidString(cfg.SessionID) ||
		cfg.MaxBytes < 1 || cfg.MaxBytes > probeBytes || cfg.Duration < time.Millisecond || cfg.Duration > probeTime || cfg.Duration%time.Millisecond != 0 ||
		cfg.Direction != "upload" && cfg.Direction != "download" && cfg.Direction != "both" ||
		cfg.Path != "tailnet" && (cfg.Path != "lan-tcp" || !probeLANPair(cfg.LocalIP, cfg.PeerIP)) {
		return ProbeReport{}, errProbe
	}
	// Derive role-specific proofs from this TLS connection. Both parties
	// must agree on every negotiated option before sending any test data.
	from, to := cfg.LocalID, cfg.PeerID
	var src, dst netip.Addr
	if cfg.Path == "lan-tcp" {
		src, dst = cfg.LocalIP, cfg.PeerIP
	}
	if !cfg.Initiator {
		from, to = to, from
		src, dst = dst, src
	}
	plan, err := json.Marshal([]any{cfg.SessionID, from, to, cfg.Path, cfg.Direction, cfg.MaxBytes, cfg.Duration.Milliseconds(), src, dst})
	if err != nil {
		return ProbeReport{}, err
	}
	binding, err := state.ExportKeyingMaterial("EXPORTER-SyncCat-Probe-v1", plan, 64)
	if err != nil {
		return ProbeReport{}, err
	}
	if err = control.SetDeadline(time.Now().Add(probeSetup)); err != nil {
		return ProbeReport{}, err
	}
	if err = exchangeProof(control, binding, cfg.Initiator); err != nil {
		return ProbeReport{}, err
	}
	if cfg.Path == "lan-tcp" {
		return cfg.runLAN(ctx, control, network, binding)
	}
	return cfg.transfer(ctx, control)
}

func exchangeProof(conn net.Conn, proof []byte, initiator bool) error {
	check := func(want []byte) error {
		var got [32]byte
		if _, err := io.ReadFull(conn, got[:]); err != nil || subtle.ConstantTimeCompare(got[:], want) != 1 {
			return errProbe
		}
		return nil
	}
	if initiator {
		if _, err := conn.Write(proof[:32]); err != nil {
			return err
		}
		return check(proof[32:])
	}
	if err := check(proof[:32]); err != nil {
		return err
	}
	_, err := conn.Write(proof[32:])
	return err
}

// Measure one application round trip on the actual payload stream, then
// share the initiator's monotonic elapsed time in integer nanoseconds.
func probeLatency(conn net.Conn, initiator bool) (float64, error) {
	if err := conn.SetDeadline(time.Now().Add(probeSetup)); err != nil {
		return 0, err
	}
	var buf [8]byte
	if initiator {
		elapsed := probeStopwatch()
		if _, err := conn.Write([]byte{1}); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(conn, buf[:1]); err != nil || buf[0] != 2 {
			return 0, errProbe
		}
		binary.BigEndian.PutUint64(buf[:], uint64(elapsed()))
		if _, err := conn.Write(buf[:]); err != nil {
			return 0, err
		}
	} else {
		if _, err := io.ReadFull(conn, buf[:1]); err != nil || buf[0] != 1 {
			return 0, errProbe
		}
		if _, err := conn.Write([]byte{2}); err != nil {
			return 0, err
		}
		if _, err := io.ReadFull(conn, buf[:]); err != nil {
			return 0, err
		}
	}
	d := time.Duration(binary.BigEndian.Uint64(buf[:]))
	if d <= 0 || d > probeSetup {
		return 0, errProbe
	}
	return float64(d) / float64(time.Millisecond), nil
}

func (cfg ProbeConfig) transfer(ctx context.Context, conn net.Conn) (ProbeReport, error) {
	rtt, err := probeLatency(conn, cfg.Initiator)
	if err != nil {
		return ProbeReport{}, err
	}
	result := ProbeReport{Path: cfg.Path, Direction: cfg.Direction, LatencyMs: rtt}
	if cfg.Direction != "download" {
		result.Upload, err = cfg.measure(ctx, conn, cfg.Initiator)
		if err != nil {
			return ProbeReport{}, err
		}
	}
	if cfg.Direction != "upload" {
		result.Download, err = cfg.measure(ctx, conn, !cfg.Initiator)
		if err != nil {
			return ProbeReport{}, err
		}
	}
	return result, nil
}
