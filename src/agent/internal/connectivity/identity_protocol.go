package connectivity

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"synccat/agent/internal/syncthing"
)

const (
	identityProtocol = "synccat-identity/1"
	identityTimeout  = 5 * time.Second
)

var errIdentity = errors.New("无法确认对端设备身份。")

// Both peers verify the other side of the same TLS session against the
// devices they already know. No new pairing, API credentials or space data
// are ever accepted over this channel.
type identityProof struct {
	Node    string `json:"node"`
	Target  string `json:"target"`
	Network string `json:"network"`
}

type deviceProfile struct {
	Name string `json:"name"`
}

func (p deviceProfile) valid() bool {
	return p.Name != "" && p.Name == strings.TrimSpace(p.Name) && utf8.ValidString(p.Name) &&
		utf8.RuneCountInString(p.Name) <= 80 && strings.IndexFunc(p.Name, unicode.IsControl) < 0
}

type identitySession struct {
	cert tls.Certificate
	// An empty node permits a first association, never a replacement.
	paired map[string]string
	proof  identityProof
}

// One bounded JSON line per message. Reject malformed bytes before the JSON
// decoder has a chance to substitute a different character in a device name.
func readIdentity(in *bufio.Reader, destination any) error {
	line, err := in.ReadSlice('\n')
	if err != nil || !utf8.Valid(line) {
		return errIdentity
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if decoder.Decode(destination) != nil || decoder.Decode(new(any)) != io.EOF {
		return errIdentity
	}
	return nil
}

func (s identitySession) exchange(ctx context.Context, raw net.Conn, incoming bool,
	authorize func(device string) (deviceProfile, error), accept func(device string, profile deviceProfile) error) error {
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if err := raw.SetDeadline(time.Now().Add(identityTimeout)); err != nil {
		return err
	}
	if s.proof.Node == "" || s.proof.Target == "" || s.proof.Node == s.proof.Target || s.proof.Network == "" {
		return errIdentity
	}
	var peer string
	cfg := &tls.Config{
		Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS13,
		NextProtos: []string{identityProtocol}, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if state.NegotiatedProtocol != identityProtocol || len(state.PeerCertificates) != 1 {
				return errIdentity
			}
			fingerprint := syncthing.DeviceFingerprint(state.PeerCertificates[0].Raw)
			for id, node := range s.paired {
				if (node == "" || node == s.proof.Target) && fingerprint.Matches(id) {
					peer = id
					return nil
				}
			}
			return errIdentity
		},
	}
	var conn *tls.Conn
	if incoming {
		cfg.ClientAuth = tls.RequireAnyClientCert
		conn = tls.Server(raw, cfg)
	} else {
		// The paired Device ID pins the exact self-signed leaf in VerifyConnection.
		cfg.InsecureSkipVerify = true
		conn = tls.Client(raw, cfg)
	}
	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}
	if peer == "" {
		return errIdentity
	}
	// Validate both stable IDs inside the authenticated channel. A connection
	// forwarded by a different Tailnet node must never produce a binding.
	in := bufio.NewReaderSize(io.LimitReader(conn, 4096), 2048)
	out := json.NewEncoder(conn)
	sendReceive := func(send, receive any) error {
		if incoming {
			if err := readIdentity(in, receive); err != nil {
				return err
			}
			return out.Encode(send)
		}
		if err := out.Encode(send); err != nil {
			return err
		}
		return readIdentity(in, receive)
	}
	var proof identityProof
	if err := sendReceive(s.proof, &proof); err != nil {
		return err
	}
	if proof.Target != s.proof.Node || proof.Node != s.proof.Target || proof.Network != s.proof.Network {
		return errIdentity
	}
	local, err := authorize(peer)
	if err != nil || !local.valid() {
		return errIdentity
	}
	var profile deviceProfile
	if err := sendReceive(local, &profile); err != nil {
		return err
	}
	if !profile.valid() {
		return errIdentity
	}
	return accept(peer, profile)
}
