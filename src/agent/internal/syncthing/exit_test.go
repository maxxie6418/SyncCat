package syncthing

import (
	"net/netip"
	"testing"
)

func TestProxyEndpointEvidence(t *testing.T) {
	proxy := proxyEndpoint([]string{"all_proxy=socks5://localhost:1081", "ALL_PROXY=https://account:secret@[::1]:25000/path?token=secret"})
	if proxy != "[::1]:25000" || !matchesProxy(netip.MustParseAddrPort("[::1]:25000"), proxy) || matchesProxy(netip.MustParseAddrPort("[::1]:25001"), proxy) {
		t.Fatal("proxy endpoint did not match its observed address safely")
	}
	if matchesProxy(netip.MustParseAddrPort("127.0.0.1:1080"), "proxy.example.com:1080") {
		t.Fatal("an unverified hostname was matched to an observed socket")
	}
}
