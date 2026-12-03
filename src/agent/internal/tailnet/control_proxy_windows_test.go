package tailnet

import (
	"net/url"
	"testing"
)

func TestWindowsControlProxySelection(t *testing.T) {
	const control = "controlplane.tailscale.com"
	const shared = "127.0.0.1:7890"
	const perScheme = "http=127.0.0.1:8888;https=127.0.0.1:9999"
	tests := []struct {
		name, request, server, bypass, noProxy, want string
	}{
		{name: "shared proxy", request: "https://" + control, server: shared, want: "http://" + shared},
		{name: "HTTP entry", request: "http://" + control, server: perScheme, want: "http://127.0.0.1:8888"},
		{name: "HTTPS entry", request: "https://" + control, server: perScheme, want: "http://127.0.0.1:9999"},
		{name: "missing HTTPS entry", request: "https://" + control, server: "http=" + shared},
		{name: "Windows bypass", request: "https://" + control, server: shared, bypass: "localhost;*.TAILSCALE.COM"},
		{name: "Windows port bypass", request: "https://" + control, server: shared, bypass: control + ":443"},
		{name: "environment bypass", request: "https://" + control, server: shared, noProxy: control},
		{name: "reject user info", request: "https://" + control, server: "http://example@127.0.0.1:7890"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, err := url.Parse(tt.request)
			if err != nil {
				t.Fatal(err)
			}
			proxy, err := manualControlProxy(target, tt.server, tt.bypass, tt.noProxy)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			if proxy != nil {
				got = proxy.String()
			}
			if got != tt.want {
				t.Errorf("proxy = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestControlProxyTargetIsScopedToOfficialControlHosts(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://controlplane.tailscale.com/key":     true,
		"http://login.tailscale.com/":                true,
		"https://controlplane.tailscale.com.invalid": false,
		"https://derp1.tailscale.com/":               false,
		"http://127.0.0.1:8384/rest/system/status":   false,
	} {
		target, _ := url.Parse(raw)
		if got := isControlProxyTarget(target); got != want {
			t.Errorf("proxy target %q = %v, want %v", raw, got, want)
		}
	}
}
