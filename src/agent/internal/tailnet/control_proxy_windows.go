package tailnet

import (
	"net"
	"net/url"
	"path"
	"strings"
	"sync"

	"golang.org/x/net/http/httpproxy"
	"golang.org/x/sys/windows/registry"
	"tailscale.com/net/tshttpproxy"
)

var controlProxyOnce sync.Once

func configureControlProxy() {
	controlProxyOnce.Do(func() {
		environment := httpproxy.FromEnvironment()
		fromEnvironment := environment.ProxyFunc()
		_ = tshttpproxy.SetProxyFunc(func(target *url.URL) (*url.URL, error) {
			proxy, err := fromEnvironment(target)
			if proxy != nil || err != nil || !isControlProxyTarget(target) {
				return proxy, err
			}
			// Respect a deliberate environment bypass for an explicit proxy.
			if target.Scheme == "https" && environment.HTTPSProxy != "" || target.Scheme == "http" && environment.HTTPProxy != "" {
				return nil, nil
			}

			server, bypass := windowsManualProxy()
			return manualControlProxy(target, server, bypass, environment.NoProxy)
		})
	})
}

func isControlProxyTarget(target *url.URL) bool {
	if target.Scheme != "https" && target.Scheme != "http" {
		return false
	}
	switch strings.ToLower(target.Hostname()) {
	case "controlplane.tailscale.com", "login.tailscale.com":
		return true
	default:
		return false
	}
}

func windowsManualProxy() (server, bypass string) {
	const internetSettings = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettings, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer key.Close()
	enabled, _, _ := key.GetIntegerValue("ProxyEnable")
	pac, _, _ := key.GetStringValue("AutoConfigURL")
	if enabled == 0 || pac != "" {
		return "", ""
	}
	server, _, _ = key.GetStringValue("ProxyServer")
	bypass, _, _ = key.GetStringValue("ProxyOverride")
	return server, bypass
}

func manualControlProxy(target *url.URL, server, bypass, noProxy string) (*url.URL, error) {
	host := strings.ToLower(target.Hostname())
	port := target.Port()
	if port == "" {
		port = "80"
		if target.Scheme == "https" {
			port = "443"
		}
	}
	for pattern := range strings.SplitSeq(strings.ToLower(bypass), ";") {
		pattern = strings.TrimSpace(pattern)
		matchHost, _ := path.Match(pattern, host)
		matchAddress, _ := path.Match(pattern, net.JoinHostPort(host, port))
		if matchHost || matchAddress {
			return nil, nil
		}
	}

	entry := manualProxyForScheme(server, target.Scheme)
	if entry == "" {
		return nil, nil
	}
	if !strings.Contains(entry, "://") {
		entry = "http://" + entry
	}
	proxy, err := url.Parse(entry)
	if err != nil || proxy.Hostname() == "" || proxy.User != nil || proxy.Path != "" || proxy.RawQuery != "" || proxy.Fragment != "" ||
		(proxy.Scheme != "http" && proxy.Scheme != "https") {
		return nil, nil
	}
	config := httpproxy.Config{HTTPProxy: proxy.String(), HTTPSProxy: proxy.String(), NoProxy: noProxy}
	return config.ProxyFunc()(target)
}

func manualProxyForScheme(server, scheme string) string {
	var fallback string
	for entry := range strings.SplitSeq(server, ";") {
		entry = strings.TrimSpace(entry)
		name, address, specified := strings.Cut(entry, "=")
		if specified && strings.EqualFold(strings.TrimSpace(name), scheme) {
			return strings.TrimSpace(address)
		}
		if !specified && entry != "" && fallback == "" {
			fallback = entry
		}
	}
	return fallback
}
