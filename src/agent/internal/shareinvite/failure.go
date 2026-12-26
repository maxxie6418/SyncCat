package shareinvite

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"runtime"
	"syscall"
)

// Failure is local UI metadata. Neither raw errors nor information from the
// invitation or response bodies may cross this boundary.
type Failure struct {
	Stage   string `json:"stage"`
	Reason  string `json:"reason"`
	Channel string `json:"channel"`
}

type receiveFailure struct {
	error
	detail Failure
}

func (f *receiveFailure) Unwrap() error { return f.error }

// FailureDetails returns a copy only for annotated receive-side errors.
func FailureDetails(err error) *Failure {
	var f *receiveFailure
	if !errors.As(err, &f) {
		return nil
	}
	d := f.detail
	return &d
}

func failed(err error, channel, stage, reason string) error {
	if err == nil {
		return nil
	}
	switch channel {
	case channelST, channelTS, channelLAN, channelHTTPS:
	case "":
		channel = "legacy"
	default:
		channel = "unknown"
	}
	switch stage {
	case "link", "connect", "verify", "destination", "claim", "local_join", "bind":
	default:
		return err
	}
	switch reason {
	case "invalid_link", "invalid_pin", "expired", "wrong_pin", "limited", "used", "proof", "preview_required",
		"busy", "engine", "session", "publish", "timeout", "dns", "refused", "unreachable", "network", "tls",
		"tailnet", "response", "sender", "directory", "identity", "registration", "binding", "ended":
		return &receiveFailure{err, Failure{Stage: stage, Reason: reason, Channel: channel}}
	default:
		return err
	}
}

// Discard transport data at the same boundary as before. Only the category
// survives wrapping by net/http, including its URL-bearing errors.
func networkReason(err error) string {
	if d := FailureDetails(err); d != nil {
		return d.Reason
	}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var timeout net.Error
	var code syscall.Errno
	// Windows sockets return WSA codes, not the portable errno constants.
	if runtime.GOOS == "windows" && errors.As(err, &code) {
		switch code {
		case 10060:
			return "timeout"
		case 10061:
			return "refused"
		case 10051, 10065:
			return "unreachable"
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.ETIMEDOUT), errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "unreachable"
	case errors.As(err, &cert), errors.As(err, &record):
		return "tls"
	case errors.Is(err, errProof):
		return "proof"
	}
	return "network"
}

// Both transports use the same existing sender replies. An attempted claim
// may have succeeded even when the reply was lost, so keep its stage distinct.
func (r remoteInvite) exchangeFailure(action string, err error) error {
	if err == nil {
		return nil
	}
	stage, reason := "verify", "network"
	if d := FailureDetails(err); d != nil {
		if action != "claim" {
			return err
		}
		reason = d.Reason
	} else {
		switch {
		case errors.Is(err, errExpired):
			reason = "expired"
		case errors.Is(err, errPassword):
			reason = "wrong_pin"
		case errors.Is(err, errLimited):
			reason = "limited"
		case errors.Is(err, errUsed):
			reason = "used"
		case errors.Is(err, errProof):
			reason = "proof"
		default:
			stage = "connect"
		}
	}
	if action == "claim" {
		stage = "claim"
	}
	return failed(err, r.link.Channel, stage, reason)
}
