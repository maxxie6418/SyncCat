package syncthing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const demoRelay = "relay://relay.example.invalid:22067/?id=ITZRNXE-YNROGBZ-HXTH5P7-VK5NYE5-QHRQGE2-7JQ6VNJ-KZUEDIU-5PPR5AM"

func TestPrivateRoutingPolicy(t *testing.T) {
	o := networkOptions{GlobalAnnounceEnabled: true, GlobalAnnounceServers: []string{"default"}, RelaysEnabled: true, ListenAddresses: []string{"tcp://:51234", "quic://:51234", publicRelayPool}}
	for _, service := range []string{"relay", "discovery"} {
		server := demoRelay
		if service == "discovery" {
			server = "https://discovery.example.invalid:8443/"
		}
		for _, mode := range []string{"private", "mixed", "off", "public"} {
			q := NetworkRequest{Service: service, Mode: mode, Revision: o.revision(service)}
			if mode == "mixed" || mode == "private" {
				q.Servers = []string{server}
			}
			next, e := o.update(q, networkHistory{})
			if e != nil {
				t.Fatal(mode, e)
			}
			cfg := next.describe(service, networkHistory{})
			if cfg.Mode != mode {
				t.Fatalf("want %s, got %+v", mode, cfg)
			}
			if !slices.Equal(next.ListenAddresses[:2], o.ListenAddresses[:2]) {
				t.Fatal("direct port changed")
			}
			if mode == "private" && ((service == "relay" && slices.Contains(next.ListenAddresses, publicRelayPool)) || (service == "discovery" && slices.Contains(next.GlobalAnnounceServers, "default"))) {
				t.Fatal("public fallback retained")
			}
			if _, e = next.update(q, networkHistory{}); e == nil {
				t.Fatal("stale update allowed")
			}
			o = next
		}
	}
	for _, addr := range []string{demoRelay + "&token=secret", "http://example.org/", "https://admin:pass@example.org", "https://localhost:8384", "https://127.0.0.1:8000", "https://[::1]/", "https://example.org/path?apiKey=1", "https://example.org/?id=x", "https://example.org:0/", "relay://example.org:22067", "tcp://:32000"} {
		if validServer("relay", addr) || validServer("discovery", addr) {
			t.Fatal("unsafe server accepted")
		}
	}
	o.ListenAddresses = append(o.ListenAddresses, demoRelay+"&token=secret")
	v := o.describe("relay", networkHistory{})
	if !v.ReadOnly || len(v.Servers) > 0 {
		t.Fatal("exposed credentials")
	}
	if !(NativeRequest{Kind: "network", Network: &NetworkRequest{}}).Write() {
		t.Fatal("network writes require verification")
	}
}
func TestNetworkRecheckAndUndo(t *testing.T) {
	opts := networkOptions{GlobalAnnounceServers: []string{"default"}, ListenAddresses: []string{"tcp://:51001", "quic://:51001", demoRelay}, RelaysEnabled: true}
	mismatch := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/config/devices":
			json.NewEncoder(w).Encode([]deviceConfig{})
		case "/rest/config/options":
			if r.Method == "PATCH" {
				if e := json.NewDecoder(r.Body).Decode(&opts); e != nil {
					t.Error(e)
				}
				if mismatch {
					opts.RelaysEnabled = true
					mismatch = false
				}
			}
			json.NewEncoder(w).Encode(opts)
		case "/rest/system/status":
			json.NewEncoder(w).Encode(map[string]any{"connectionServiceStatus": map[string]any{demoRelay: map[string]string{"error": "error contains secret"},
				publicRelayPool: map[string]any{"lanAddresses": []string{"relay://old.example.invalid"}},
				strings.Replace(demoRelay, "relay.", "other.", 1): map[string]string{"error": "previous listener"}}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := Manager{engineAPI: engineAPI{client: server.Client(), address: strings.TrimPrefix(server.URL, "https://")}, nativePort: 51010, nativeSync: true}
	ctx := context.Background()
	if e := m.prepareNetwork(ctx); e != nil {
		t.Fatal(e)
	}
	v, e := m.discoveryRelay(ctx, nil)
	if e != nil || v.Relay.Failed != 1 || v.Relay.Healthy != 0 || v.Discovery.Mode != "off" || v.Relay.Mode != "private" || !slices.Equal(opts.ListenAddresses, []string{"tcp://:51010", "quic://:51010", demoRelay}) {
		t.Fatal("reset private service", e, v)
	}
	q := NetworkRequest{Service: "relay", Mode: "off", Revision: v.Relay.Revision}
	mismatch = true
	if _, e = m.discoveryRelay(ctx, &q); e == nil {
		t.Fatal("readback mismatch ignored")
	}
	v, e = m.discoveryRelay(ctx, &q)
	if e != nil || !v.Relay.CanUndo || v.Relay.Mode != "off" {
		t.Fatal(e, v)
	}
	q.Mode = "undo"
	q.Revision = v.Relay.Revision
	v, e = m.discoveryRelay(ctx, &q)
	if e != nil || v.Relay.Mode != "private" || slices.Contains(opts.ListenAddresses, publicRelayPool) {
		t.Fatal("failed undo private", e, v)
	}
}
func TestNativePrivateListeners(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("needs engine")
	}
	root := engineTempDir(t)
	m, e := New(binary, filepath.Join(root, "state"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	m.nativeSync = false
	ctx := t.Context()
	if e = m.Start(ctx); e != nil {
		t.Fatal(e)
	}
	waitReady(t, m)
	before, e := m.discoveryRelay(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Log("initial", before.Discovery.Mode, before.Relay.Mode)
	relay, e := m.discoveryRelay(ctx, &NetworkRequest{Service: "relay", Revision: before.Relay.Revision, Mode: "private", Servers: []string{demoRelay}})
	if e != nil {
		t.Fatal(e)
	}
	if relay.Relay.Mode != "private" || relay.Discovery.Mode != "off" {
		t.Fatal("public fallback")
	}
	if e = m.Start(ctx); e != nil {
		t.Fatal(e)
	}
	waitReady(t, m)
	v, e := m.discoveryRelay(ctx, nil)
	if e != nil || v.Relay.Mode != "private" || v.Discovery.Mode != "off" || v.Relay.Revision != relay.Relay.Revision {
		t.Fatal(e, v)
	}
	t.Log("after restart", v.Relay.Mode, v.Discovery.Mode)
	v, e = m.discoveryRelay(ctx, &NetworkRequest{Service: "discovery", Revision: v.Discovery.Revision, Mode: "private", Servers: []string{"https://disco.example.invalid:8443/"}})
	if e != nil || v.Discovery.Mode != "private" || v.Relay.Mode != "private" {
		t.Fatal(e, v)
	}
	if e = m.Start(ctx); e != nil {
		t.Fatal(e)
	}
	waitReady(t, m)
	v, e = m.discoveryRelay(ctx, nil)
	if e != nil || v.Discovery.Mode != "private" || v.Relay.Mode != "private" {
		t.Fatal("private discovery missing", e, v)
	}
}

func TestDiscoveryStatusScope(t *testing.T) {
	const official = "global@https://discovery-announce-v4.syncthing.net/v2/"
	const custom = "https://discovery.example.invalid:8443/"
	o := networkOptions{GlobalAnnounceEnabled: true, GlobalAnnounceServers: []string{custom + "?id=" + strings.Split(demoRelay, "?id=")[1]}}
	if !o.currentDiscovery("global@"+custom) || o.currentDiscovery(official) || o.currentDiscovery("global@https://previous.example.invalid/") {
		t.Fatal("private discovery included stale data or excluded pinned service")
	}
	o.GlobalAnnounceServers = []string{"default"}
	if !o.currentDiscovery(official) || o.currentDiscovery("global@"+custom) {
		t.Fatal("official discovery included stale data")
	}
	o.GlobalAnnounceEnabled = false
	if o.currentDiscovery(official) {
		t.Fatal("disabled discovery included stale data")
	}
}
