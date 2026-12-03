package tailnet

import (
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
)

func TestDisabledProfileDoesNotStartOrCreateState(t *testing.T) {
	m := New(t.TempDir())
	m.Restore()
	if got := m.Status(context.Background()); got.State != "off" || got.Enabled {
		t.Fatalf("expected a dormant Tailnet profile, got %#v", got)
	}
	if _, err := os.Stat(m.root); !os.IsNotExist(err) {
		t.Fatalf("disabled profile created or probed unexpected state: %v", err)
	}
}

func TestTailnetNodeNameFitsDNSLabel(t *testing.T) {
	for _, test := range []struct {
		host string
		want string
	}{
		{"Studio_PC 01", "synccat-studio-pc-01"},
		{"工作站", "synccat-device"},
		{strings.Repeat("a", 54) + "-b", "synccat-" + strings.Repeat("a", 54)},
	} {
		if got := nodeNameForHost(test.host); got != test.want {
			t.Errorf("nodeNameForHost(%q) = %q, want %q", test.host, got, test.want)
		}
	}
}

func TestStatusOmitsBrowserAuthorizationLink(t *testing.T) {
	expired := time.Now().Add(-time.Hour)
	current := &ipnstate.Status{
		BackendState: "Running",
		AuthURL:      "https://login.tailscale.com/a/private-test-code",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")},
		Self:         &ipnstate.PeerStatus{DNSName: "synccat.example.ts.net.", KeyExpiry: &expired},
	}
	status := displayStatus(current)
	if status.State != "expired" || status.Address != "" || status.Node != "synccat.example.ts.net" || !status.AuthorizationReady {
		t.Fatalf("incorrect expired status: %#v", status)
	}
	value, err := json.Marshal(status)
	if err != nil || strings.Contains(string(value), "private-test-code") {
		t.Fatal("status can expose a browser authorization code")
	}
}

func TestOfficialAuthorizationURL(t *testing.T) {
	valid := "https://login.tailscale.com/a/example"
	if got, ok := validAuthorizationURL(valid); !ok || got != valid {
		t.Fatal("expected the official browser authorization URL")
	}
	for _, target := range []string{
		"http://login.tailscale.com/a/example",
		"https://login.tailscale.com.example/a/example",
		"https://login.tailscale.com:444/a/example",
		"https://username@login.tailscale.com/a/example",
		"https://login.tailscale.com/admin",
	} {
		if _, ok := validAuthorizationURL(target); ok {
			t.Errorf("allowed unexpected target %q", target)
		}
	}
}
