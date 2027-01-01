package sharing

import (
	"context"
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

type fixture struct {
	t           *testing.T
	service     *Service
	now         time.Time
	versions    map[string]string
	root, state string
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, root: t.TempDir(), state: t.TempDir(), now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), versions: map[string]string{}}
	for _, name := range []string{"A", "B"} {
		must(t, os.MkdirAll(filepath.Join(f.root, name, "public"), 0700))
		f.write(name+"/public/report.txt", "visible-"+name)
		f.write(name+"/secret.txt", "never disclose")
	}
	f.reopen()
	t.Cleanup(func() { _ = f.service.Close() })
	return f
}
func (f *fixture) reopen() {
	if f.service != nil {
		must(f.t, f.service.Close())
	}
	s, e := Open(f.state, Source{
		Root: func(_ context.Context, space string) (*os.Root, error) {
			if space != "A" && space != "B" {
				return nil, ErrDenied
			}
			return os.OpenRoot(filepath.Join(f.root, space))
		},
		DirectoryVersion: func(_ context.Context, space, name string) string { return f.versions[space+"/"+name] },
	})
	must(f.t, e)
	s.now = func() time.Time { return f.now }
	f.service = s
}
func (f *fixture) write(name, body string) {
	f.t.Helper()
	full := filepath.Join(f.root, filepath.FromSlash(name))
	must(f.t, os.MkdirAll(filepath.Dir(full), 0700))
	must(f.t, os.WriteFile(full, []byte(body), 0600))
}
func (f *fixture) do(c Command) View {
	f.t.Helper()
	if c.Space == "" {
		c.Space = "A"
	}
	p, e := f.service.rule(c.Space)
	must(f.t, e)
	c.Revision = p.Revision
	v, e := f.service.Do(f.t.Context(), c, true)
	must(f.t, e)
	return v
}
func (f *fixture) request(method, route, body, content, bearer string, cookie *http.Cookie) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, "https://share.example.org"+route, strings.NewReader(body))
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	f.service.Public().ServeHTTP(w, req)
	return w
}
func (f *fixture) visit(id, query string, cookie *http.Cookie) *httptest.ResponseRecorder {
	return f.request("GET", "/s/"+id+query, "", "", "", cookie)
}
func (f *fixture) visitor(id, password string) *http.Cookie {
	f.t.Helper()
	w := f.request("POST", "/s/"+id, url.Values{"password": {password}}.Encode(), "application/x-www-form-urlencoded", "", nil)
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 {
		f.t.Fatalf("login status %d", w.Code)
	}
	c := w.Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.Path != "/s/"+id || c.SameSite != http.SameSiteStrictMode {
		f.t.Fatal("unsafe cookie")
	}
	return c
}
func (f *fixture) issue(name string) (actor, string) {
	f.t.Helper()
	invite := f.do(Command{Op: "invite", Name: name})
	key, e := f.service.bind(f.t.Context(), invite.Invitation)
	must(f.t, e)
	who, e := parseCredential(key)
	must(f.t, e)
	return who, key
}
func (f *fixture) enable(limitMB int64) View {
	return f.do(Command{Op: "ai", AI: true, Area: true, Read: []string{"public"}, LimitMB: limitMB})
}
func (f *fixture) get(who actor, name string) string {
	f.t.Helper()
	file, _, e := f.service.read(f.t.Context(), who, Args{Area: "ai", Path: name})
	must(f.t, e)
	defer file.Close()
	b, e := io.ReadAll(file)
	must(f.t, e)
	return string(b)
}

func TestSharingOptInAndAdminBoundary(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	v := f.do(Command{Op: "status"})
	if v.AI || v.Created || v.Area || v.Hosted || v.Used != 0 || v.Limit != 100_000_000 || v.LinkState != "off" {
		t.Fatalf("new space has grants: %+v", v)
	}
	for _, op := range []string{"share", "revoke", "ai", "invite", "unbind", "restore", "purge", "empty", "reset", "directories", "files"} {
		if _, e := f.service.Do(ctx, Command{Op: op, Space: "A"}, false); !errors.Is(e, ErrVerify) {
			t.Fatalf("unverified %s: %v", op, e)
		}
	}
	for _, value := range []string{"", "  ", strings.Repeat("界", 25)} {
		if _, e := f.service.Do(ctx, Command{Op: "share", Space: "A", Path: "public", Password: value}, true); !errors.Is(e, ErrInput) {
			t.Fatal("weak or oversized password accepted")
		}
	}
	if _, e := f.service.Do(ctx, Command{Op: "share", Space: "A", Path: "public/report.txt", Password: "p"}, true); e == nil {
		t.Fatal("single file share")
	}
	link := f.do(Command{Op: "share", Path: "public", Password: "secret"})
	if link.Expires != f.now.Add(7*24*time.Hour).UnixMilli() || link.AI || link.LinkState != "active" {
		t.Fatal("share defaults")
	}
	f.enable(100)
	f.do(Command{Op: "invite", Name: "Codex"})
	view, e := f.service.Do(ctx, Command{Space: "A", Op: "status"}, false)
	must(t, e)
	if view.Admin || view.Directory != "" || view.LinkID != "" || len(view.Read)+len(view.Clients)+len(view.Trash)+len(view.History) > 0 {
		t.Fatal("privileged fields in status")
	}
	if v := f.do(Command{Op: "revoke"}); !v.AI || !v.Area || v.LinkState != "off" {
		t.Fatal("link revocation affected AI")
	}
	if v := f.do(Command{Op: "status", Space: "B"}); v.AI || v.Area || v.LinkState != "off" {
		t.Fatal("reused another space")
	}
}

func TestSharingWaitingLinkSessionAndRevocation(t *testing.T) {
	f := newFixture(t)
	q := Command{Space: "A", Op: "share", Expected: "directory-v1", Path: "arriving", Password: "open me", RequestID: randomID()}
	q.ID = PendingLink(q.RequestID, q.Space, 0)
	link := f.do(q)
	if link.LinkState != "waiting" || link.LinkID != q.ID {
		t.Fatal("no stable pending link")
	}
	duplicate, e := f.service.Do(t.Context(), q, true)
	must(t, e)
	if duplicate.LinkID != link.LinkID || duplicate.Revision != link.Revision {
		t.Fatal("redelivery created a new link")
	}
	anonymous := f.visit(link.LinkID, "", nil)
	if anonymous.Code != 200 || strings.Contains(anonymous.Body.String(), "等待同步") || strings.Contains(anonymous.Body.String(), "arriving") {
		t.Fatal("waiting state disclosed before password")
	}
	w := f.request("POST", "/s/"+link.LinkID, "password=bad", "application/x-www-form-urlencoded", "", nil)
	if w.Code != 403 || len(w.Result().Cookies()) != 0 {
		t.Fatal("wrong password accepted")
	}
	cookie := f.visitor(link.LinkID, q.Password)
	if w = f.visit(link.LinkID, "", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "等待同步") {
		t.Fatal("no private waiting state")
	}
	f.write("A/arriving/notes/one.md", "original")
	if f.do(Command{Op: "status"}).LinkState != "waiting" {
		t.Fatal("unindexed directory was trusted")
	}
	f.versions["A/arriving"] = "directory-v1"
	w = f.visit(link.LinkID, "?path=notes", cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "one.md") {
		t.Fatal("waiting link did not activate")
	}
	for _, action := range []string{"preview", "download"} {
		f.write("A/arriving/notes/one.md", "later-"+action)
		w = f.visit(link.LinkID, "?view="+action+"&path=notes%2Fone.md", cookie)
		if w.Code != 200 || w.Body.String() != "later-"+action {
			t.Fatalf("dynamic %s status=%d", action, w.Code)
		}
	}
	for _, method := range []string{"PUT", "DELETE", "PATCH"} {
		if w = f.request(method, "/s/"+link.LinkID+"?path=notes/one.md", "bad", "", "", cookie); w.Code != 405 {
			t.Fatal("visitor write accepted")
		}
	}
	f.do(Command{Op: "revoke"})
	if w = f.visit(link.LinkID, "?view=download&path=notes/one.md", cookie); w.Code != 404 {
		t.Fatal("session survived revoke")
	}
	if _, e = f.service.Do(t.Context(), q, true); !errors.Is(e, ErrChanged) {
		t.Fatal("late grant undid revoke")
	}
	if _, e = os.Stat(filepath.Join(f.root, "A", "arriving", "notes", "one.md")); e != nil {
		t.Fatal("revocation removed source")
	}
}

func TestSharingExpirationAndIdentity(t *testing.T) {
	f := newFixture(t)
	v := f.do(Command{Op: "share", Path: "public", Password: "ps", Days: 2})
	f.now = f.now.Add(2*24*time.Hour - time.Minute)
	cookie := f.visitor(v.LinkID, "ps")
	f.now = f.now.Add(time.Minute)
	if r := f.visit(v.LinkID, "", cookie); r.Code != 404 {
		t.Error("expired link served with existing session")
	}
	next := f.do(Command{Op: "share", Path: "public", Password: "ps", Permanent: true})
	if next.Expires != 0 || next.LinkID == v.LinkID {
		t.Fatal("permanent link was not rotated")
	}
	cookie = f.visitor(next.LinkID, "ps")
	dir := filepath.Join(f.root, "A", "public")
	must(t, os.Rename(dir, dir+"-old"))
	f.write("A/public/new.txt", "replacement")
	if r := f.visit(next.LinkID, "", cookie); r.Code == 200 || strings.Contains(r.Body.String(), "new.txt") {
		t.Fatal("replacement directory visible")
	}
	must(t, os.Rename(dir, dir+"-new"))
	must(t, os.Rename(dir+"-old", dir))
	if f.do(Command{Op: "status"}).LinkState != "changed" {
		t.Fatal("invalid grant revived")
	}
	f.do(Command{Op: "share", Path: "missing", Expected: "old", Password: "ps"})
	f.write("A/missing/wrong.txt", "unrelated")
	f.versions["A/missing"] = "new"
	if f.do(Command{Op: "status"}).LinkState != "changed" {
		t.Fatal("unrelated first arrival authorized")
	}
}

func TestSharingPublicSurfaceAndPortablePaths(t *testing.T) {
	f := newFixture(t)
	v := f.do(Command{Op: "share", Path: "public", Password: "ps"})
	c := f.visitor(v.LinkID, "ps")
	for _, name := range []string{"", ".", "..", "folder/../file", "dir//f", "/secret", "C:/users", "secret:stream", "a\\b", "desktop.ini", "AUX.doc", "COM¹.txt", "LPT2 .log", "end.", "end ", ".syncCat/AI 区/x", ".stversions/1", ".git/x", "~$temp.doc", "a\x00b", "foo/.hidden"} {
		if ValidPath(name) {
			t.Errorf("unsafe %q", name)
		}
		if w := f.visit(v.LinkID, "?view=download&path="+url.QueryEscape(name), c); w.Code == 200 {
			t.Errorf("downloaded %q", name)
		}
	}
	root := filepath.Join(f.root, "A")
	f.write("A/public/.syncCat/AI 区/secret.md", "hidden")
	if e := os.Link(filepath.Join(root, "secret.txt"), filepath.Join(root, "public", "hardlink.txt")); e != nil {
		t.Log("hard links unavailable on this test volume")
	}
	if e := os.Symlink(root, filepath.Join(root, "public", "shortcut")); e != nil {
		t.Log("symlink unavailable")
	}
	if e := os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(root, "public", "outside.txt")); e != nil {
		t.Log("file symlink unavailable")
	}
	w := f.visit(v.LinkID, "", c)
	for _, name := range []string{"hardlink.txt", "shortcut", "outside.txt", ".syncCat", "secret.md"} {
		if strings.Contains(w.Body.String(), name) {
			t.Errorf("listed private entry %s", name)
		}
	}
	for _, name := range []string{"hardlink.txt", "shortcut/secret.txt", "outside.txt", "../secret.txt"} {
		if w = f.visit(v.LinkID, "?view=download&path="+url.QueryEscape(name), c); w.Code == 200 {
			t.Errorf("unsafe file %s", name)
		}
	}
	for _, route := range []string{"/", "/api/status", "/api/console/workspace", "/api/console/sharing", "/api/sharing/cloudflare/callback", "/sharing/v1/files", "/rest/system/status", "/metrics", "/api/invite/v1/claim"} {
		if w = f.request("GET", route, "", "", "", c); w.Code != 404 {
			t.Errorf("routed %s", route)
		}
	}
	req := httptest.NewRequest("POST", "https://share.example.org/mcp", strings.NewReader("{}"))
	req.Header.Set("Origin", "https://foreign.example.org")
	w = httptest.NewRecorder()
	f.service.Public().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("cross-origin MCP request")
	}
}

func TestSharingReopenAndIsolatedRecovery(t *testing.T) {
	f := newFixture(t)
	f.enable(100)
	a, key := f.issue("Codex")
	v := f.do(Command{Op: "share", Path: "public", Password: "private"})
	_, e := f.service.tool(t.Context(), a, "write", Args{Area: "ai", Path: "work.md", Text: "draft"})
	must(t, e)
	f.reopen()
	if f.service.Restored() || f.do(Command{Op: "status"}).LinkID != v.LinkID || f.get(a, "work.md") != "draft" {
		t.Fatal("same-volume restart lost state")
	}
	must(t, os.WriteFile(filepath.Join(f.state, "tunnel", "state.json"), []byte("old credential"), 0600))
	must(t, os.WriteFile(filepath.Join(f.state, "tunnel", "other.txt"), []byte("keep"), 0600))
	must(t, f.service.Close())
	f.service = nil
	old := f.state
	f.state = filepath.Join(t.TempDir(), "restored")
	must(t, os.CopyFS(f.state, os.DirFS(old)))
	f.reopen()
	state := f.do(Command{Op: "status"})
	if !state.NeedsReset || !state.Restored || state.LinkID != "" || state.AI || state.Area || state.Created {
		t.Fatal("restored policy automatically enabled")
	}
	if _, e = os.Stat(filepath.Join(f.state, "tunnel", "state.json")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("old tunnel still present")
	}
	if _, e = os.Stat(filepath.Join(f.state, "tunnel", "other.txt")); e != nil {
		t.Fatal("unrelated data removed")
	}
	if r := f.visit(v.LinkID, "", nil); r.Code != 404 {
		t.Fatal("old grant available")
	}
	if r := f.request("GET", "/mcp", "", "", key, nil); r.Code != 401 {
		t.Fatal("old key available")
	}
	if _, e = f.service.Do(t.Context(), Command{Space: "A", Op: "ai", Area: true, AI: true, LimitMB: 100, Revision: state.Revision}, true); !errors.Is(e, ErrChanged) {
		t.Fatal("missing explicit recovery")
	}
	f.do(Command{Op: "reset"})
	f.enable(100)
	current, _ := f.issue("new")
	if f.get(current, "work.md") != "draft" {
		t.Fatal("recovery lost work")
	}
	if _, e = f.service.tool(t.Context(), a, "list", Args{Area: "ai"}); !errors.Is(e, ErrDenied) {
		t.Fatal("old client restored")
	}
	b, e := json.Marshal(f.do(Command{Op: "status"}).History)
	must(t, e)
	for _, secret := range []string{"private", v.LinkID, key, "work.md", "draft"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("audit contains sensitive data")
		}
	}
}

func TestSharingSelectionIsBoundUntilSave(t *testing.T) {
	f := newFixture(t)
	selected := f.do(Command{Op: "directories", Path: "public"})
	if !selected.Admin || selected.Selected == "" {
		t.Fatal("missing selection identity")
	}
	folder := filepath.Join(f.root, "A", "public")
	must(t, os.Rename(folder, folder+"-previous"))
	f.write("A/public/other.md", "unrelated")
	pins := map[string]string{"public": selected.Selected}
	for _, c := range []Command{
		{Space: "A", Op: "share", Path: "public", Password: "guest", Pins: pins},
		{Space: "A", Op: "ai", Read: []string{"public"}, AI: true, LimitMB: 100, Pins: pins},
	} {
		if _, e := f.service.Do(t.Context(), c, true); !errors.Is(e, ErrChanged) {
			t.Fatal("grant followed a same-name directory before save")
		}
	}
	current := f.do(Command{Op: "directories", Path: "public"})
	if current.Selected == selected.Selected {
		t.Fatal("directory identities unexpectedly match")
	}
	pins["public"] = current.Selected
	f.do(Command{Op: "share", Path: "public", Password: "guest", Pins: pins})
}

func TestWaitingLinkRetainsFirstIdentityWhileIndexCatchesUp(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(map[bool]string{false: "arrival", true: "already on disk"}[before], func(t *testing.T) {
			f := newFixture(t)
			if before {
				f.write("A/arrival/one.txt", "first")
			}
			v := f.do(Command{Op: "share", Path: "arrival", Expected: "expected", Password: "private"})
			if !before {
				f.write("A/arrival/one.txt", "first")
			}
			if v.LinkState != "waiting" || f.do(Command{Op: "status"}).LinkState != "waiting" {
				t.Fatal("unexpected state while waiting for index")
			}
			dir := filepath.Join(f.root, "A", "arrival")
			must(t, os.Rename(dir, dir+"-before"))
			f.write("A/arrival/other.txt", "second")
			f.versions["A/arrival"] = "expected"
			if f.do(Command{Op: "status"}).LinkState != "changed" {
				t.Fatal("served replacement while waiting for index")
			}
		})
	}
}

func TestSharingAuditRetentionAndSpaceScope(t *testing.T) {
	f := newFixture(t)
	_, e := f.service.db.Exec(`WITH RECURSIVE n(i) AS (
	 SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<10001
	) INSERT INTO audit SELECT ?, 'A', 'visitor-login', 1 FROM n`, f.now.UnixMilli())
	must(t, e)
	f.service.AuditControl("B", "login", false)
	f.service.AuditControl("A", "not-a-recordable-action", true)
	var count int
	must(t, f.service.db.QueryRow("SELECT COUNT(*) FROM audit").Scan(&count))
	if count != 10000 {
		t.Fatalf("audit limit: %d", count)
	}
	if b := f.service.history("B"); len(b) != 1 || b[0].OK || b[0].Action != "login" {
		t.Fatal("space-specific denial lost")
	}
	if events := f.service.history("A"); len(events) != 30 || events[0].Action != "visitor-login" {
		t.Fatal("history scope or limit")
	}
	f.now = f.now.Add(retention + time.Millisecond)
	f.service.Clean()
	if len(f.service.history("A"))+len(f.service.history("B")) != 0 {
		t.Fatal("expired audit records retained")
	}
}

func TestSpaceDomainIsolation(t *testing.T) {
	f := newFixture(t)
	link := f.do(Command{Op: "share", Path: "public", Password: "secret"})
	for space, want := range map[string]int{"A": 200, "B": 404} {
		r := httptest.NewRequest("GET", "https://host.example.org/s/"+link.LinkID, nil)
		w := httptest.NewRecorder()
		f.service.Public().ServeHTTP(w, r.WithContext(Scope(r.Context(), space)))
		if w.Code != want {
			t.Fatalf("domain %s: %d", space, w.Code)
		}
	}
	f.enable(100)
	invite := f.do(Command{Op: "invite", Name: "Test"})
	if _, e := f.service.bind(Scope(t.Context(), "B"), invite.Invitation); e == nil {
		t.Fatal("cross-space bind")
	}
	raw, e := f.service.bind(Scope(t.Context(), "A"), invite.Invitation)
	must(t, e)
	a, e := parseCredential(raw)
	must(t, e)
	if _, e = f.service.actorPolicy(Scope(t.Context(), "B"), a, false); e == nil {
		t.Fatal("cross-space token")
	}
}
