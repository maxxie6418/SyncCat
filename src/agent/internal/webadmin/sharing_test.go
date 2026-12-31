package webadmin

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/sharing"
	"synccat/agent/internal/tunnel"
)

func sharingFixture(t *testing.T) *SharingHost {
	t.Helper()
	folder := t.TempDir()
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	vault, e := sharing.Open(filepath.Join(state, "sharing"), sharing.Source{Root: func(ctx context.Context, space string) (*os.Root, error) {
		if space != "A" {
			return nil, sharing.ErrDenied
		}
		return os.OpenRoot(folder)
	}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { vault.Close() })
	manager, e := tunnel.Open(t.Context(), tunnel.Config{Dir: filepath.Join(state, "sharing", "tunnel"), Public: vault.Public()})
	if e != nil {
		t.Fatal(e)
	}
	a := activatedAuth(t, filepath.Join(state, "credentials.json"))
	activity, e := OpenActivity(state)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = activity.Close() })
	c := &Console{State: state, Activity: activity}
	h := &SharingHost{store: vault, tunnel: manager, console: c, credentials: a, remote: map[string]string{}}
	c.Sharing = h
	return h
}

func TestSharingWebVerificationAndRedaction(t *testing.T) {
	h := sharingFixture(t)
	a := &webAdmin{auth: h.credentials}
	handler := a.consoleHandler(h.console)
	send := func(session, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "http://127.0.0.1:17680/api/console/sharing", strings.NewReader(body))
		if session != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	session, _, e := a.auth.login(adminName, testPassword)
	if e != nil {
		t.Fatal(e)
	}
	status := `{"op":"status","space":"A"}`
	grant := `{"op":"share","space":"A","path":"public","password":"visitor-secret"}`
	if send("", status).Code != 401 || send(session, status).Code != 200 || send(session, grant).Code != 428 {
		t.Fatal("session and administrator verification must be independent")
	}
	if send(session, `{"op":"share","space":"A","admin":true}`).Code != 400 || send(session, status+status).Code != 400 {
		t.Fatal("unexpected request fields accepted")
	}
	if _, e = a.auth.verify(session, testPassword); e != nil {
		t.Fatal(e)
	}
	w := send(session, grant)
	if w.Code != 200 || strings.Contains(w.Body.String(), "visitor-secret") {
		t.Fatal("share response or credential handling")
	}
	var v SharingResult
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.LinkID == "" || !v.Admin || v.Tunnel.Redirect != "http://127.0.0.1:17680"+tunnel.CallbackPath {
		t.Fatal("unexpected administrator view")
	}
	if send(session, `{"op":"revoke","space":"A","revision":0}`).Code != 409 {
		t.Fatal("stale mutation accepted")
	}
	if send(session, `{"op":"status","space":"B"}`).Code != 403 {
		t.Fatal("unavailable space reachable")
	}
	if send(session, `{"op":"status","space":"A","tunnel":{"op":"stop"}}`).Code != 400 {
		t.Fatal("nested management operation smuggled into status")
	}
	fresh, _, e := a.auth.login(adminName, testPassword)
	if e != nil {
		t.Fatal(e)
	}
	w = send(fresh, status)
	if w.Code != 200 || strings.Contains(w.Body.String(), v.LinkID) || strings.Contains(w.Body.String(), "public") || strings.Contains(w.Body.String(), "history") {
		t.Fatal("share metadata exposed before verification")
	}
}
func TestSharingPeerUnlockScopeAndExpiry(t *testing.T) {
	h := sharingFixture(t)
	a := h.credentials
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	web, _, e := a.login(adminName, testPassword)
	if e != nil {
		t.Fatal(e)
	}
	nonce := randomPeerID()
	q := SharingRequest{Command: sharing.Command{Space: "A", Op: "login"}, Username: adminName, AdminPassword: testPassword}
	owner, e := h.peerAdmin("desktop", nonce, q)
	if e != nil || owner == "" || !a.session(web).SignedIn {
		t.Fatal("desktop login displaced web")
	}
	status := SharingRequest{Command: sharing.Command{Space: "A", Op: "status"}}
	if found, _ := h.peerAdmin("desktop", nonce, status); found != owner {
		t.Fatal("lost verified peer")
	}
	for _, key := range h.remote {
		if a.session(key).SignedIn {
			t.Fatal("peer unlock usable as web cookie")
		}
	}
	if found, _ := h.peerAdmin("other", nonce, status); found != "" {
		t.Fatal("other device inherited privileges")
	}
	if found, _ := h.peerAdmin("desktop", randomPeerID(), status); found != "" {
		t.Fatal("other sidecar inherited privileges")
	}
	status.Space = "B"
	if found, _ := h.peerAdmin("desktop", nonce, status); found != "" {
		t.Fatal("other space inherited privileges")
	}
	now = now.Add(5 * time.Minute)
	status.Space = "A"
	if found, _ := h.peerAdmin("desktop", nonce, status); found != "" || len(h.remote) != 0 {
		t.Fatal("stale authorization")
	}
	if _, e = h.peerAdmin("desktop", "wrong-size", q); !errors.Is(e, sharing.ErrDenied) {
		t.Fatal("unscoped peer")
	}
	if _, e = h.peerAdmin("desktop", nonce, q); e != nil {
		t.Fatal(e)
	}
	if _, e = a.verify(web, testPassword); e != nil {
		t.Fatal(e)
	}
	if _, e = a.changePassword(web, "renewed9876"); e != nil {
		t.Fatal(e)
	}
	if found, _ := h.peerAdmin("desktop", nonce, status); found != "" {
		t.Fatal("previous password session retained")
	}
}

func TestSharingPeerRequiresPrivateTLS(t *testing.T) {
	h := sharingFixture(t)
	for _, path := range []string{"/sharing/v1/control", "/sharing/v1/files", "/api/status", "/mcp"} {
		for _, state := range []*tls.ConnectionState{nil, {ServerName: sharingPeerName}} {
			req := httptest.NewRequest("GET", sharingPeerOrigin+path, nil)
			req.TLS = state
			w := httptest.NewRecorder()
			h.peerHandler(nil).ServeHTTP(w, req)
			if w.Code != 404 {
				t.Fatalf("no peer certificate, path %s returned %d", path, w.Code)
			}
		}
	}
}

func newDeskFixture(state string) *SharingDesk {
	d := &SharingDesk{console: &Console{State: state}, pending: map[string]queuedControl{}, last: map[string]SharingResult{}, local: map[string]sharing.MirrorStatus{}, unlocked: map[string]time.Time{}, delivery: map[string]string{}}
	d.loadRevocations()
	return d
}
func TestSharingPendingDeliveryNeverSavesSecrets(t *testing.T) {
	state := t.TempDir()
	d := newDeskFixture(state)
	q := SharingRequest{Command: sharing.Command{Space: "A", Op: "login"}, Device: "server", Username: "do-not-cache", AdminPassword: "admin-password"}
	view := SharingResult{View: sharing.View{Space: q.Space, Revision: 7, Admin: true, Invitation: "one-time", LinkID: "old-link", LinkState: "active", Read: []string{"public"}}, Tunnel: tunnel.Status{Host: "work.example.org", Configured: true, URL: "sensitive-oauth"}}
	d.saveResult(q, view)
	status, e := d.offline(SharingRequest{Device: q.Device, Command: sharing.Command{Op: "status", Space: q.Space}})
	if e != nil {
		t.Fatal(e)
	}
	cached := status.(SharingResult)
	if !cached.Offline || cached.Invitation != "" || cached.LinkID != "" || cached.Tunnel.URL != "" {
		t.Fatal("sensitive cached offline response")
	}
	q.Command = sharing.Command{Op: "revoke", Space: "A", Revision: 7, RequestID: randomPeerID()}
	result, e := d.offline(q)
	if e != nil || result.(SharingResult).Pending != "revoke" {
		t.Fatal("missing pending revoke")
	}
	data, e := os.ReadFile(d.revocationFile())
	if e != nil {
		t.Fatal(e)
	}
	for _, value := range []string{"admin-password", "old-link", "sensitive-oauth", "one-time", "public", "do-not-cache"} {
		if strings.Contains(string(data), value) {
			t.Fatal("credentials or documents in queue")
		}
	}
	next := newDeskFixture(state)
	key := deskKey("A", "server")
	if next.pending[key].Request.RequestID != q.RequestID || len(next.unlocked) != 0 {
		t.Fatal("restart lost intent or retained credentials")
	}
	if _, e = next.offline(q); !errors.Is(e, sharing.ErrVerify) {
		t.Fatal("unverified offline operation accepted")
	}
	if e = d.dropLocked(key); e != nil {
		t.Fatal(e)
	}
	if len(newDeskFixture(state).pending) != 0 {
		t.Fatal("cancelled revoke persisted")
	}
	q.Op = "share"
	q.RequestID = randomPeerID()
	q.ID = sharing.PendingLink(q.RequestID, q.Space, q.Revision)
	q.Password = "share-password"
	result, e = d.offline(q)
	if e != nil || result.(SharingResult).PendingLink != q.ID || result.(SharingResult).Pending != "share" {
		t.Fatal("did not produce unconfirmed link")
	}
	if len(newDeskFixture(state).pending) != 0 {
		t.Fatal("password request survived restart")
	}
	job := d.pending[key]
	job.Until = time.Now().Add(-time.Second)
	d.pending[key] = job
	d.retryPending()
	if len(d.pending) != 0 || d.delivery[key] == "" {
		t.Fatal("share expiry silent or still queued")
	}
}

func TestSharingOfflineLockForgetsOnlyThisUnlock(t *testing.T) {
	d := newDeskFixture(t.TempDir())
	key := deskKey("A", "server")
	second := deskKey("B", "server")
	a, b := d.sessionID(key), d.sessionID(second)
	if a == b {
		t.Fatal("unlocks shared a nonce")
	}
	d.unlocked[key] = time.Now().Add(time.Minute)
	d.last[key] = SharingResult{View: sharing.View{Admin: true, Space: "A", Directory: "private", Read: []string{"data"}}}
	d.pending[key] = queuedControl{Request: SharingRequest{Command: sharing.Command{Op: "share", Password: "test"}}}
	d.lock(key)
	if a == d.sessionID(key) || b != d.sessionID(second) || len(d.pending) > 0 || d.last[key].Admin || d.last[key].Directory != "" {
		t.Fatal("local lock failed while offline")
	}
}

func TestHiddenWebSharingPreservesRevocationWithoutFileExposure(t *testing.T) {
	h := sharingFixture(t)
	a := &webAdmin{auth: h.credentials}
	token, _, err := a.auth.login(adminName, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.auth.verify(token, testPassword); err != nil {
		t.Fatal(err)
	}
	v, err := h.store.Do(t.Context(), sharing.Command{Op: "ai", Space: "A", AI: true, Area: true, LimitMB: 100}, true)
	if err != nil {
		t.Fatal(err)
	}
	device := func(method, path, body, area string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://private.invalid/sharing/v1/files"+path, strings.NewReader(body))
		r.Header.Set(sharing.AreaHeader, area)
		w := httptest.NewRecorder()
		h.store.DeviceFiles(w, r, "A", func(context.Context) bool { return true })
		return w
	}
	var manifest sharing.Manifest
	if json.Unmarshal(device("GET", "", "", "").Body.Bytes(), &manifest) != nil || manifest.AreaID == "" {
		t.Fatal("missing area")
	}
	var entry sharing.Entry
	if json.Unmarshal(device("PUT", "?path=private.txt", "draft", manifest.AreaID).Body.Bytes(), &entry) != nil || entry.Version == "" {
		t.Fatal("no file to delete")
	}
	if device("DELETE", "?path=private.txt&version="+entry.Version, "", manifest.AreaID).Code != 204 {
		t.Fatal("delete")
	}
	handler := a.consoleHandler(h.console)
	send := func(c sharing.Command) *httptest.ResponseRecorder {
		c.Space, c.Revision = "A", v.Revision
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:17680/api/console/sharing", strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	status := sharing.Command{Op: "status"}
	if !strings.Contains(send(status).Body.String(), "private.txt") {
		t.Fatal("expected trash entry before hiding")
	}
	if _, err = h.console.Activity.db.Exec("INSERT INTO space_access(space,mode) VALUES('A','hidden')"); err != nil {
		t.Fatal(err)
	}
	w := send(status)
	if w.Code != 200 || strings.Contains(w.Body.String(), "private.txt") || strings.Contains(w.Body.String(), "trashVersion") || !strings.Contains(w.Body.String(), `"webFilesHidden":true`) {
		t.Fatal("hidden Web file disclosure")
	}
	for _, q := range []sharing.Command{
		{Op: "files"}, {Op: "directories"}, {Op: "empty"}, {Op: "restore", Version: entry.Version}, {Op: "purge", Version: entry.Version},
		{Op: "share", Path: "public", Password: "sample"}, {Op: "ai", AI: true, Area: true, LimitMB: 100, Read: []string{"public"}},
	} {
		if send(q).Code != 403 {
			t.Fatalf("hidden Web allowed %s", q.Op)
		}
	}
	if send(sharing.Command{Op: "ai", LimitMB: 100}).Code != 200 {
		t.Fatal("unable to disable AI while hidden")
	}
}
