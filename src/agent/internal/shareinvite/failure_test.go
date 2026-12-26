package shareinvite

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"net/url"
	"syscall"
	"testing"
)

func expectFailure(t *testing.T, err error, stage, reason, channel string) {
	t.Helper()
	d := FailureDetails(err)
	if d == nil || *d != (Failure{stage, reason, channel}) {
		t.Fatalf("unexpected failure details %+v, expected %s/%s/%s", d, stage, reason, channel)
	}
}

func TestInvitationFailureMetadata(t *testing.T) {
	const secret = "https://host.invalid/#join=secret"
	s := New(nil, make(chan struct{}, 1), "", "", Tailnet{})
	defer s.Close()
	_, err := s.Command(t.Context(), Request{Action: "inspect", Link: secret, Password: "8723"})
	expectFailure(t, err, "link", "invalid_link", "unknown")
	d := FailureDetails(fmt.Errorf("wrapped: %w", err))
	raw, e := json.Marshal(d)
	if e != nil || string(raw) != `{"stage":"link","reason":"invalid_link","channel":"unknown"}` ||
		err.Error() != "请输入有效的 SyncCat 空间邀请链接。" {
		t.Fatal("unexpected data in local diagnostics")
	}
	d.Channel = secret
	expectFailure(t, err, "link", "invalid_link", "unknown")
	expectFailure(t, failed(errNetwork, secret, "connect", "network"), "connect", "network", "unknown")
	for _, plain := range []error{nil, errNetwork, errPassword, errors.New(secret),
		failed(errProof, channelLAN, secret, "proof"), failed(errProof, channelLAN, "link", secret)} {
		if FailureDetails(plain) != nil {
			t.Fatal("unexpected metadata for unclassified error")
		}
	}
	_, err = s.Command(t.Context(), Request{Action: "create", FolderID: "test", Mode: "sendreceive"})
	if !errors.Is(err, errPINFormat) || FailureDetails(err) != nil {
		t.Fatal("sender error changed")
	}
}

func TestInvitationTransportFailures(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		reason string
	}{
		{context.DeadlineExceeded, "timeout"},
		{&net.DNSError{Err: "not found", Name: "private.invalid"}, "dns"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "refused"},
		{syscall.EHOSTUNREACH, "unreachable"},
		{&tls.CertificateVerificationError{Err: errors.New("private certificate")}, "tls"},
		{errors.New("private details"), "network"},
	} {
		cause := &url.Error{Op: "post", URL: "https://private.invalid/", Err: tc.cause}
		if got := networkReason(cause); got != tc.reason {
			t.Errorf("transport reason %q, expected %q", got, tc.reason)
		}
	}
	// Use a local dial stub. No operating-system dial or DNS lookup is needed.
	endpoints := []endpoint{{"https://100.64.0.1:9000", true, true}, {"https://100.64.0.2:9000", true, true}}
	r := remoteInvite{link: link{Version: 2, Channel: channelTS, Endpoints: endpoints}, requireTailnet: true}
	_, _, err := r.preview(t.Context(), "8723", false)
	expectFailure(t, err, "connect", "tailnet", channelTS)
	var attempts int
	r.dial = func(context.Context, string, string) (net.Conn, error) {
		attempts++
		return nil, fmt.Errorf("secret origin: %w", syscall.ECONNREFUSED)
	}
	_, _, err = r.preview(t.Context(), "8723", false)
	expectFailure(t, err, "connect", "refused", channelTS)
	if !errors.Is(err, errNetwork) || err.Error() != errNetwork.Error() || attempts != 2 {
		t.Fatal("network error sanitized incorrectly or address retries changed")
	}
	_, err = r.claim(t.Context(), endpoints[0], claim{})
	expectFailure(t, err, "claim", "refused", channelTS)
	if attempts != 3 || !errors.Is(err, errNetwork) || err.Error() != errNetwork.Error() {
		t.Fatal("claim retried or original public error changed")
	}
}

func TestInvitationPinnedCertificateMismatch(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	r := remoteInvite{link: link{Channel: channelTS}, requireTailnet: true}
	r.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	_, err := r.exchange(t.Context(), endpoint{Origin: "https://100.64.0.1:9000", Pinned: true}, "inspect", claim{})
	expectFailure(t, err, "connect", "proof", channelTS)
	if !errors.Is(err, errNetwork) || err.Error() != errNetwork.Error() {
		t.Fatal("TLS failure should retain original network error")
	}
}

func TestInvitationBridgeFailureDetails(t *testing.T) {
	s := New(nil, make(chan struct{}, 1), "", "", Tailnet{})
	s.Close()
	r := remoteInvite{link: link{Channel: channelST}, service: s}
	_, err := r.exchangeOffer(t.Context(), "inspect", claim{})
	expectFailure(t, err, "connect", "engine", channelST)
	for _, action := range []string{"inspect", "resume", "claim"} {
		stage := "verify"
		if action == "claim" {
			stage = "claim"
		}
		for cause, reason := range map[error]string{errPassword: "wrong_pin", errExpired: "expired", errProof: "proof", errLimited: "limited", errUsed: "used"} {
			got := r.exchangeFailure(action, cause)
			expectFailure(t, got, stage, reason, channelST)
			if !errors.Is(got, cause) || got.Error() != cause.Error() {
				t.Fatal("changed existing error")
			}
		}
	}
}
