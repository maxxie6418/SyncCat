package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	exampleAccount = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	exampleZone    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	exampleTunnel  = "12345678-1234-1234-1234-123456789abc"
	exampleHost    = "docs.example.org"
)

func runtimeToken() string {
	body, _ := json.Marshal(map[string]any{"a": exampleAccount, "t": exampleTunnel, "s": []byte(strings.Repeat("s", 32))})
	return base64.StdEncoding.EncodeToString(body)
}

// Stub the exact subset of Cloudflare's API used by setup. No external
// requests, credentials or live DNS resources are needed.
type provider struct {
	t                              *testing.T
	challenge, redirect, name      string
	records                        []record
	routes                         []ingress
	creates, puts, adds, exchanges int
	failDNS, loseCreate            bool
}

func jsonResponse(status int, v any) (*http.Response, error) {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}
func (p *provider) RoundTrip(r *http.Request) (*http.Response, error) {
	result := func(data any) (*http.Response, error) {
		return jsonResponse(200, map[string]any{"success": true, "result": data})
	}
	if r.URL.String() == tokenURL {
		p.exchanges++
		if r.Method != "POST" || r.ParseForm() != nil || r.PostForm.Get("redirect_uri") != p.redirect || r.PostForm.Get("code") != "one-use" || r.PostForm.Get("client_secret") != "" {
			p.t.Error("unexpected token exchange")
		}
		hash := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(hash[:]) != p.challenge {
			p.t.Error("PKCE mismatch")
		}
		return jsonResponse(200, map[string]string{"access_token": "temporary-management-access"})
	}
	if r.URL.Scheme != "https" || r.URL.Host != "api.cloudflare.com" || r.Header.Get("Authorization") != "Bearer temporary-management-access" {
		p.t.Error("unexpected provider endpoint or credential")
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	dns := "/zones/" + exampleZone + "/dns_records"
	base := "/accounts/" + exampleAccount + "/cfd_tunnel"
	configuration := base + "/" + exampleTunnel + "/configurations"
	switch r.Method + " " + path {
	case "GET /zones":
		return result([]any{map[string]any{"id": exampleZone, "name": "example.org", "account": map[string]string{"id": exampleAccount}}})
	case "GET " + dns:
		if r.URL.Query().Get("name") != exampleHost {
			p.t.Error("did not check the exact host")
		}
		return result(p.records)
	case "GET " + base:
		if p.name != "" && r.URL.Query().Get("name") == p.name {
			return result([]connector{{ID: exampleTunnel, Name: p.name}})
		}
		return result([]connector{})
	case "POST " + base:
		var v map[string]string
		if json.NewDecoder(r.Body).Decode(&v) != nil || v["config_src"] != "cloudflare" || !journalNameRE.MatchString(v["name"]) {
			p.t.Error("not a dedicated managed tunnel")
		}
		p.creates++
		p.name = v["name"]
		if p.loseCreate {
			p.loseCreate = false
			return nil, io.ErrUnexpectedEOF
		}
		return result(connector{ID: exampleTunnel, Name: p.name})
	case "GET " + configuration:
		if len(p.routes) == 0 {
			return jsonResponse(404, nil)
		}
		return result(map[string]any{"config": map[string]any{"ingress": p.routes}})
	case "PUT " + configuration:
		var data struct {
			Config struct {
				Ingress []ingress `json:"ingress"`
			} `json:"config"`
		}
		if json.NewDecoder(r.Body).Decode(&data) != nil || len(data.Config.Ingress) != 2 {
			p.t.Error("unexpected configuration")
		}
		p.puts++
		p.routes = data.Config.Ingress
		return result(map[string]any{})
	case "POST " + dns:
		if p.failDNS {
			p.failDNS = false
			return jsonResponse(500, nil)
		}
		var got record
		if json.NewDecoder(r.Body).Decode(&got) != nil || got.Name != exampleHost || got.Type != "CNAME" || got.Content != exampleTunnel+".cfargotunnel.com" || !got.Proxied {
			p.t.Error("bad DNS request")
		}
		p.adds++
		p.records = append(p.records, got)
		return result(got)
	case "GET " + base + "/" + exampleTunnel + "/token":
		return result(runtimeToken())
	}
	p.t.Errorf("unexpected method/path %s %s", r.Method, path)
	return jsonResponse(400, nil)
}

func setupManager(t *testing.T) (*Manager, *provider) {
	t.Helper()
	m, e := Open(t.Context(), Config{Dir: t.TempDir(), AdminOrigin: "https://admin.example.org", Public: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			w.WriteHeader(401)
			return
		}
		http.NotFound(w, r)
	})})
	if e != nil {
		t.Fatal(e)
	}
	p := &provider{t: t}
	m.client = &http.Client{Transport: p, CheckRedirect: noRedirect}
	t.Cleanup(m.jobs.Wait)
	return m, p
}

func call(t *testing.T, m *Manager, q Request) Status {
	t.Helper()
	_, e := m.Command("owner", DesktopCallback, q)
	if e != nil {
		t.Fatalf("operation %s failed: %v", q.Op, e)
	}
	m.jobs.Wait()
	s, e := m.Command("owner", DesktopCallback, Request{Op: "status"})
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestNodeTunnelManualOAuthClient(t *testing.T) {
	for _, redirect := range []string{DesktopCallback, WebCallback("http://127.0.0.1:17680"), WebCallback("https://nas.example.org")} {
		m, _ := setupManager(t)
		m.cfg.ClientID = "  "
		if _, err := m.Command("owner", redirect, Request{Op: "authorize"}); err == nil {
			t.Fatal("unexpected built-in client")
		}
		view, err := m.Command("owner", redirect, Request{Op: "save-oauth", ClientID: "manual-client"})
		if err != nil || view.ClientID != "manual-client" || !clientRE.MatchString(view.ClientID) || view.Redirect != redirect {
			t.Fatal("missing saved OAuth app or callback")
		}
		if m.PublicStatus().ClientID != "" {
			t.Fatal("unexpected public client ID")
		}
		result, err := m.Command("owner", redirect, Request{Op: "authorize"})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(result.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if q.Get("client_id") != "manual-client" || q.Get("redirect_uri") != view.Redirect || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" || q.Has("client_secret") {
			t.Fatal("incorrect saved OAuth parameters")
		}
	}
}

func TestNodeTunnelBridgeBinding(t *testing.T) {
	m, provider := setupManager(t)
	direct := WebCallback("https://nas.example.org")
	const bridgeCallback = "https://auth.example.org/cloudflare/callback"
	for _, domain := range []string{"http://evil.example.org", "evil.example.org/path", "127.0.0.1", "admin.example.org", "auth.example.org:123", "user@auth.example.org", "*.example.org"} {
		if _, err := m.Command("owner", direct, Request{Op: "save-oauth", AuthDomain: domain}); err == nil {
			t.Fatal("accepted invalid domain", domain)
		}
	}
	saved, err := m.Command("owner", direct, Request{Op: "save-oauth", AuthDomain: "https://Auth.example.org/", ClientID: "fixture-app"})
	if err != nil || saved.AuthDomain != "auth.example.org" || saved.Redirect != bridgeCallback || m.PublicStatus().AuthDomain != "" {
		t.Fatal("domain not saved or unexpectedly exposed")
	}
	if oauthRedirect(saved.AuthDomain, DesktopCallback) != DesktopCallback {
		t.Fatal("desktop must stay local")
	}
	reopened, err := Open(t.Context(), m.cfg)
	if err != nil || reopened.settings.AuthDomain != saved.AuthDomain {
		t.Fatal("domain not persisted")
	}
	reset, err := reopened.Command("owner", direct, Request{Op: "save-oauth"})
	if err != nil || reset.Redirect != direct || reset.AuthDomain != "" {
		t.Fatal("reset failed")
	}
	result, err := m.Command("owner", direct, Request{Op: "authorize"})
	if err != nil || result.Redirect != bridgeCallback {
		t.Fatal("missing fixed redirect")
	}
	u, err := url.Parse(result.URL)
	if err != nil {
		t.Fatal(err)
	}
	provider.challenge = u.Query().Get("code_challenge")
	provider.redirect = bridgeCallback
	q := Request{Op: "bridge-callback", Code: "one-use", State: u.Query().Get("state")}
	w := httptest.NewRecorder()
	m.Callback(w, httptest.NewRequest("GET", direct+"?state="+q.State+"&code=one-use", nil))
	if w.Code != 400 {
		t.Fatal("direct callback accepted bridge state")
	}
	for _, test := range []struct{ owner, redirect string }{{"other", direct}, {"owner", DesktopCallback}, {"owner", WebCallback("https://other.example.org")}} {
		if _, err = m.Command(test.owner, test.redirect, q); err == nil {
			t.Fatal("wrong session or origin accepted")
		}
	}
	if _, err = m.Command("owner", direct, q); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Command("owner", direct, q); err == nil {
		t.Fatal("replay accepted")
	}
	m.jobs.Wait()
	if provider.exchanges != 1 || m.oauth.phase != "choose" {
		t.Fatal("exchange failed")
	}
}

func TestNodeTunnelDefaultOAuthClient(t *testing.T) {
	for _, redirect := range []string{DesktopCallback, "http://127.0.0.1:17680" + CallbackPath, WebCallback("https://admin.example.org")} {
		for _, override := range []string{"", "custom-client"} {
			m, _ := setupManager(t)
			m.cfg.ClientID = "node-client"
			want := override
			if want == "" {
				want = "node-client"
			}
			result, err := m.Command("owner", redirect, Request{Op: "authorize", ClientID: override})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(result.URL)
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			if q.Get("client_id") != want || q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" || q.Has("client_secret") || q.Get("scope") != "zone.read dns.read dns.write argotunnel.read argotunnel.write" {
				t.Fatal("incorrect OAuth parameters")
			}
		}
	}
}

func authorize(t *testing.T, m *Manager, p *provider, redirect string) string {
	t.Helper()
	status, e := m.Command("owner", redirect, Request{Op: "authorize", ClientID: "test-app"})
	if e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(status.URL)
	if e != nil || u.Scheme != "https" || u.Host != "dash.cloudflare.com" || u.Path != "/oauth2/auth" {
		t.Fatal("wrong authorization URL")
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != redirect || q.Get("state") == "" || q.Get("code_verifier") != "" {
		t.Fatal("unsafe authorization URL")
	}
	p.challenge, p.redirect = q.Get("code_challenge"), redirect
	return q.Get("state")
}
func choose(t *testing.T, m *Manager, p *provider) {
	t.Helper()
	state := authorize(t, m, p, DesktopCallback)
	if _, e := m.Command("other", DesktopCallback, Request{Op: "callback", State: state, Code: "one-use"}); !errors.Is(e, ErrAccess) {
		t.Fatal("callback accepted from another device")
	}
	if _, e := m.Command("owner", DesktopCallback, Request{Op: "callback", State: "forged", Code: "one-use"}); !errors.Is(e, ErrAccess) {
		t.Fatal("state mismatch")
	}
	result := call(t, m, Request{Op: "callback", State: state, Code: "one-use"})
	if result.Phase != "choose" || len(result.Zones) != 1 || result.Zones[0].ID != exampleZone || p.exchanges != 1 {
		t.Fatal("authorized zone unrecognized")
	}
	if _, e := m.Command("owner", DesktopCallback, Request{Op: "callback", State: state, Code: "one-use"}); !errors.Is(e, ErrAccess) {
		t.Fatal("OAuth response replayed")
	}
}
func domainJob(op string) Request { return Request{Op: op, Zone: exampleZone, Host: exampleHost} }

func TestTunnelSetupConfirmationAndRecovery(t *testing.T) {
	m, p := setupManager(t)
	choose(t, m, p)
	if _, e := m.Command("owner", DesktopCallback, domainJob("create")); e == nil {
		t.Fatal("created an unchecked host")
	}
	preview := call(t, m, domainJob("check-domain"))
	if preview.PreviewHost != exampleHost || preview.PreviewName == "" || p.creates+p.puts+p.adds != 0 {
		t.Fatal("preview changed provider resources")
	}
	if _, e := os.Stat(filepath.Join(m.cfg.Dir, "state.json")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("persisted authorization before confirmation")
	}
	p.loseCreate = true
	partial := call(t, m, domainJob("create"))
	if partial.Pending != exampleHost || partial.Problem == "" || partial.Configured || p.creates != 1 {
		t.Fatal("missing interrupted-create journal")
	}
	partial = call(t, m, domainJob("check-domain"))
	if partial.PreviewName != preview.PreviewName {
		t.Fatal("retry selected a second tunnel")
	}
	p.failDNS = true
	partial = call(t, m, domainJob("create"))
	if len(partial.Steps) != 2 || p.puts != 1 || p.adds != 0 || partial.Configured {
		t.Fatal("incomplete DNS misreported")
	}
	if p.routes[0] != (ingress{Host: exampleHost, Service: Origin}) || p.routes[1] != (ingress{Service: "http_status:404"}) {
		t.Fatal("unexpected services exposed")
	}
	call(t, m, domainJob("check-domain"))
	done := call(t, m, domainJob("create"))
	if !done.Configured || !done.Enabled || done.Host != exampleHost || done.Phase != "" || done.Pending != "" || done.Reachable {
		t.Fatal("unexpected activation state")
	}
	if p.creates != 1 || p.puts != 1 || p.adds != 1 {
		t.Fatal("duplicate resource")
	}
	data, e := os.ReadFile(filepath.Join(m.cfg.Dir, "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(data), "temporary-management-access") || strings.Contains(string(data), "one-use") {
		t.Fatal("management token persisted")
	}
	status, _ := json.Marshal(done)
	if strings.Contains(string(status), runtimeToken()) || strings.Contains(string(status), "temporary-management-access") {
		t.Fatal("secret disclosed in status")
	}
	reloaded, e := Open(t.Context(), m.cfg)
	if e != nil || !reloaded.PublicStatus().Enabled || reloaded.PublicStatus().Host != exampleHost {
		t.Fatal("normal restart lost configuration")
	}
	if view := reloaded.PublicStatus(); view.ClientID != "" || view.Redirect != "" || view.Zones != nil {
		t.Fatal("nonadministrator received setup data")
	}
}

func TestTunnelNoOverwriteAndCancel(t *testing.T) {
	m, p := setupManager(t)
	choose(t, m, p)
	p.records = []record{{Name: exampleHost, Type: "A", Content: "192.0.2.7"}}
	if v := call(t, m, domainJob("check-domain")); v.PreviewHost != "" || v.Problem != errDNS.Error() {
		t.Fatal("DNS conflict not detected")
	}
	p.records = nil
	call(t, m, domainJob("check-domain"))
	// A record can appear after the preview and before final confirmation.
	p.records = []record{{Name: exampleHost, Type: "TXT", Content: "owned"}}
	if v := call(t, m, domainJob("create")); v.Problem != errDNS.Error() || p.creates+p.puts+p.adds != 0 {
		t.Fatal("created a resource behind occupied DNS")
	}
	call(t, m, Request{Op: "cancel"})
	if p.creates+p.puts+p.adds != 0 {
		t.Fatal("cancellation made changes")
	}
	call(t, m, Request{Op: "discard"})
	if m.PublicStatus().Configured {
		t.Fatal("unexpected active connector")
	}
}

func TestTunnelBrowserCallbackAndExpiration(t *testing.T) {
	m, p := setupManager(t)
	urlBase := WebCallback("https://admin.example.org")
	state := authorize(t, m, p, urlBase)
	callback := func(value string) int {
		w := httptest.NewRecorder()
		m.Callback(w, httptest.NewRequest("GET", urlBase+"?state="+url.QueryEscape(value)+"&code=one-use", nil))
		if strings.Contains(w.Body.String(), "one-use") {
			t.Fatal("callback exposed the code")
		}
		return w.Code
	}
	if callback("unrelated") != 400 || callback(state) != 200 || callback(state) != 400 {
		t.Fatal("browser callback validation")
	}
	m.jobs.Wait()
	if p.exchanges != 1 || p.creates+p.puts+p.adds != 0 {
		t.Fatal("callback made changes")
	}
	call(t, m, Request{Op: "cancel"})
	state = authorize(t, m, p, urlBase)
	m.mu.Lock()
	m.oauth.deadline = time.Now().Add(-time.Second)
	m.mu.Unlock()
	if callback(state) != 400 || p.exchanges != 1 {
		t.Fatal("expired setup used")
	}
	for _, origin := range []string{"http://nas.local", "//site.invalid", "https://name:bad@host", "https://nas.local/other", "https://nas.local?token=x"} {
		if WebCallback(origin) != "" {
			t.Errorf("unsafe callback origin %s", origin)
		}
	}
}
func TestTunnelManualIsolationAndStop(t *testing.T) {
	m, p := setupManager(t)
	for _, q := range []Request{{Op: "manual", Host: "admin.example.org", Token: runtimeToken()}, {Op: "manual", Host: "127.0.0.1", Token: runtimeToken()}, {Op: "manual", Host: exampleHost, Token: "invalid"}, {Op: "manual", Host: exampleHost + "/api", Token: runtimeToken()}} {
		if _, e := m.Command("owner", DesktopCallback, q); e == nil {
			t.Fatal("invalid manual parameters accepted")
		}
	}
	q := Request{Op: "manual", Host: exampleHost, Token: runtimeToken()}
	if _, e := m.Command("", DesktopCallback, q); !errors.Is(e, ErrAccess) {
		t.Fatal("unverified manual connection")
	}
	status := call(t, m, q)
	if !status.Enabled || status.Running || status.Reachable || p.exchanges+p.creates+p.puts+p.adds != 0 {
		t.Fatal("manual setup changed provider or claimed a successful probe")
	}
	h := m.ingress(m.generation, exampleHost, "unique-instance")
	get := func(host, proto, path string) int {
		r := httptest.NewRequestWithContext(context.Background(), "GET", "http://"+host+path, nil)
		r.Header.Set("X-Forwarded-Proto", proto)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 204 && w.Header().Get("X-SyncCat-Instance") != "unique-instance" {
			t.Fatal("missing proof")
		}
		return w.Code
	}
	if get(exampleHost, "https", "/.well-known/synccat-share") != 204 || get(exampleHost, "https", "/mcp") != 401 || get(exampleHost, "https", "/api/console/workspace") != 404 || get("admin.example.org", "https", "/mcp") != 404 || get(exampleHost, "http", "/mcp") != 404 {
		t.Fatal("public routing boundary")
	}
	call(t, m, Request{Op: "stop"})
	if get(exampleHost, "https", "/mcp") != 404 {
		t.Fatal("old handler survived stop")
	}
	if s := call(t, m, Request{Op: "start"}); !s.Enabled || s.Reachable || get(exampleHost, "https", "/mcp") != 404 {
		t.Fatal("old generation reactivated")
	}
}

func TestNodeTunnelBeforeSpaces(t *testing.T) {
	m, p := setupManager(t)
	choose(t, m, p)
	st := call(t, m, Request{Op: "create-node", Zone: exampleZone})
	if !st.Configured || !st.Managed || !st.Enabled || st.Host != "" || p.creates != 1 || p.adds != 0 || p.puts != 0 {
		t.Fatal("node creation unexpectedly required DNS", st.Problem)
	}
	st = call(t, m, Request{Op: "publish", Space: "A", Host: exampleHost, Zone: exampleZone})
	if st.ForSpace("A").Host != exampleHost || st.ForSpace("B").Host != "" || p.puts != 1 || p.adds != 1 {
		t.Fatal("domain not scoped", st.Problem)
	}
	if _, e := m.Command("owner", DesktopCallback, Request{Op: "assign", Space: "B", Host: exampleHost}); e == nil {
		t.Fatal("duplicate host")
	}
	st = call(t, m, Request{Op: "assign", Space: "B", Host: "other.example.org"})
	reloaded, e := Open(t.Context(), m.cfg)
	if e != nil {
		t.Fatal(e)
	}
	if got := call(t, reloaded, Request{Op: "status"}); got.ForSpace("B").Host != "other.example.org" {
		t.Fatal("binding lost")
	}
	handler := m.ingress(m.generation, "", "marker")
	probe := func(host string) int {
		r := httptest.NewRequest("GET", "https://"+host+"/mcp", nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if probe(exampleHost) != 401 || probe("unknown.example.org") != 404 {
		t.Fatal("unexpected route")
	}
	st = call(t, m, Request{Op: "unassign", Space: "A", Host: exampleHost})
	if !st.Enabled || probe(exampleHost) != 404 || probe("other.example.org") != 401 {
		t.Fatal("unbinding interrupted another space")
	}
}
