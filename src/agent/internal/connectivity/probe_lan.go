package connectivity

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"time"

	"synccat/agent/internal/syncthing"
)

// The session layer supplies addresses verified against physical interfaces.
// Never widen a failed bind to all interfaces or use a host from the wire.
func probePrivateIP(a netip.Addr) bool {
	return a.IsPrivate() && !a.Is4In6() && a.Zone() == "" && !netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(a)
}

func probeLANPair(local, peer netip.Addr) bool {
	return local != peer && local.BitLen() == peer.BitLen() && probePrivateIP(local) && probePrivateIP(peer)
}

type probeNetwork interface {
	listen(context.Context, netip.Addr) (net.Listener, error)
	dial(context.Context, netip.Addr, netip.AddrPort) (net.Conn, error)
}
type tcpProbeNetwork struct{}

func (tcpProbeNetwork) listen(ctx context.Context, ip netip.Addr) (net.Listener, error) {
	if !probePrivateIP(ip) {
		return nil, errProbe
	}
	return (&net.ListenConfig{}).Listen(ctx, "tcp", netip.AddrPortFrom(ip, 0).String())
}
func (tcpProbeNetwork) dial(ctx context.Context, ip netip.Addr, addr netip.AddrPort) (net.Conn, error) {
	if !probeLANPair(ip, addr.Addr()) || addr.Port() < 1024 {
		return nil, errProbe
	}
	dialer := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 0))}
	return dialer.DialContext(ctx, "tcp", addr.String())
}

func probeEndpoint(addr net.Addr) netip.AddrPort {
	if a, ok := addr.(*net.TCPAddr); ok && a != nil {
		return netip.AddrPortFrom(a.AddrPort().Addr().Unmap(), a.AddrPort().Port())
	}
	return netip.AddrPort{}
}

func (cfg ProbeConfig) runLAN(parent context.Context, control *tls.Conn, network probeNetwork, binding []byte) (ProbeReport, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	setup, finishSetup := context.WithTimeout(ctx, probeSetup)
	defer finishSetup()
	var listener net.Listener
	var port [2]byte
	if cfg.Initiator {
		if _, err := io.ReadFull(control, port[:]); err != nil {
			return ProbeReport{}, err
		}
	} else {
		var err error
		listener, err = network.listen(setup, cfg.LocalIP)
		if err != nil {
			return ProbeReport{}, err
		}
		defer listener.Close()
		endpoint := probeEndpoint(listener.Addr())
		if endpoint.Addr() != cfg.LocalIP {
			return ProbeReport{}, errProbe
		}
		binary.BigEndian.PutUint16(port[:], endpoint.Port())
		if _, err = control.Write(port[:]); err != nil {
			return ProbeReport{}, err
		}
	}
	target := netip.AddrPortFrom(cfg.PeerIP, binary.BigEndian.Uint16(port[:]))
	if target.Port() < 1024 {
		return ProbeReport{}, errProbe
	}

	// Keep the authenticated control channel alive. Loss of authorization,
	// EOF or a protocol error interrupts accept, dial, TLS and active I/O.
	if err := control.SetDeadline(time.Now().Add(2 * (cfg.Duration + probeGrace + probeSetup))); err != nil {
		return ProbeReport{}, err
	}
	finished := make(chan error, 1)
	go func() {
		err := expectProbeByte(control, probeFinished)
		if err != nil {
			cancel()
		}
		finished <- err
	}()
	var raw net.Conn
	var err error
	if cfg.Initiator {
		raw, err = network.dial(setup, cfg.LocalIP, target)
	} else {
		stop := context.AfterFunc(setup, func() { _ = listener.Close() })
		raw, err = listener.Accept()
		stop()
		_ = listener.Close()
	}
	if err != nil {
		return ProbeReport{}, err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	peer := probeEndpoint(raw.RemoteAddr())
	if probeEndpoint(raw.LocalAddr()).Addr() != cfg.LocalIP || peer.Addr() != cfg.PeerIP ||
		cfg.Initiator && peer != target {
		return ProbeReport{}, errProbe
	}
	stream, err := cfg.lanTLS(setup, raw, binding)
	if err != nil {
		return ProbeReport{}, err
	}
	finishSetup()
	result, err := cfg.transfer(ctx, stream)
	if err != nil {
		return ProbeReport{}, err
	}
	if err = control.SetDeadline(time.Now().Add(probeGrace)); err != nil {
		return ProbeReport{}, err
	}
	if _, err = control.Write([]byte{probeFinished}); err != nil {
		return ProbeReport{}, err
	}
	if err = <-finished; err != nil {
		return ProbeReport{}, err
	}
	return result, ctx.Err()
}

func (cfg ProbeConfig) lanTLS(ctx context.Context, raw net.Conn, binding []byte) (*tls.Conn, error) {
	config := &tls.Config{
		Certificates: []tls.Certificate{cfg.Certificate},
		MinVersion:   tls.VersionTLS13, NextProtos: []string{probeLANProtocol}, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != probeLANProtocol || len(state.PeerCertificates) != 1 ||
				!syncthing.CertificateMatchesDevice(state.PeerCertificates[0].Raw, cfg.PeerID) {
				return errProbe
			}
			return nil
		},
	}
	var stream *tls.Conn
	if cfg.Initiator {
		// The paired Device ID pins the exact self-signed certificate.
		config.InsecureSkipVerify = true
		stream = tls.Client(raw, config)
	} else {
		config.ClientAuth = tls.RequireAnyClientCert
		stream = tls.Server(raw, config)
	}
	deadline, _ := ctx.Deadline()
	if err := stream.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if err := stream.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	state := stream.ConnectionState()
	proof, err := state.ExportKeyingMaterial("EXPORTER-SyncCat-LAN-Probe-v1", binding, 64)
	if err != nil {
		return nil, err
	}
	if err = exchangeProof(stream, proof, cfg.Initiator); err != nil {
		return nil, err
	}
	return stream, nil
}
