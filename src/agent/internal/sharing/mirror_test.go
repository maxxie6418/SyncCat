package sharing

import (
	"bytes"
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
)

// Exercise the private file surface without opening ports or using any real
// Syncthing, NAS, tailnet or user directories.
type mirrorPeer struct {
	s         *Service
	allowed   bool
	loseReply bool
	areaID    string
}

func (peer *mirrorPeer) request(ctx context.Context, method string, v Entry, to string, body io.Reader) (*httptest.ResponseRecorder, error) {
	q := url.Values{"path": {v.Path}, "version": {v.Version}, "to": {to}}
	r := httptest.NewRequestWithContext(ctx, method, "https://private.invalid/sharing/v1/files?"+q.Encode(), body)
	if method == "PUT" {
		r.ContentLength = v.Size
	}
	r.Header.Set(AreaHeader, peer.areaID)
	w := httptest.NewRecorder()
	peer.s.DeviceFiles(w, r, "A", func(context.Context) bool { return peer.allowed })
	switch w.Code {
	case 200, 204:
		return w, nil
	case http.StatusInsufficientStorage:
		return w, ErrQuota
	case 409:
		return w, ErrConflict
	case 403:
		return w, ErrDenied
	}
	return w, ErrStore
}
func (peer *mirrorPeer) Manifest(ctx context.Context) (Manifest, error) {
	var m Manifest
	w, e := peer.request(ctx, "GET", Entry{}, "", nil)
	if e == nil {
		e = json.Unmarshal(w.Body.Bytes(), &m)
		if e == nil {
			peer.areaID = m.AreaID
		}
	}
	return m, e
}
func (peer *mirrorPeer) Fetch(ctx context.Context, v Entry) (io.ReadCloser, error) {
	w, e := peer.request(ctx, "GET", v, "", nil)
	if e != nil {
		return nil, e
	}
	if w.Header().Get("X-SyncCat-Version") != v.Version {
		return nil, ErrConflict
	}
	return io.NopCloser(w.Body), nil
}
func (peer *mirrorPeer) Push(ctx context.Context, v Entry, body io.Reader) (Entry, error) {
	w, e := peer.request(ctx, "PUT", v, "", body)
	if e != nil {
		return Entry{}, e
	}
	if peer.loseReply {
		peer.loseReply = false
		return Entry{}, io.ErrUnexpectedEOF
	}
	var out Entry
	e = json.Unmarshal(w.Body.Bytes(), &out)
	return out, e
}
func (peer *mirrorPeer) Move(ctx context.Context, v Entry, to string) (Entry, error) {
	w, e := peer.request(ctx, "POST", v, to, nil)
	if e != nil {
		return Entry{}, e
	}
	var out Entry
	e = json.Unmarshal(w.Body.Bytes(), &out)
	return out, e
}
func (peer *mirrorPeer) Delete(ctx context.Context, v Entry) error {
	_, e := peer.request(ctx, "DELETE", v, "", nil)
	return e
}
func newMirror(t *testing.T) Mirror {
	return Mirror{Space: "A", Host: "nas", State: t.TempDir(), Marker: filepath.Join(t.TempDir(), ".syncCat")}
}
func reconcile(t *testing.T, m Mirror, p *mirrorPeer, want string) MirrorStatus {
	t.Helper()
	if e := os.MkdirAll(m.Marker, 0700); e != nil {
		t.Fatal(e)
	}
	manifest, e := p.Manifest(t.Context())
	must(t, e)
	result := m.Sync(t.Context(), p, manifest)
	if result.State != want {
		t.Fatalf("mirror state=%s, want %s (%s)", result.State, want, result.Message)
	}
	return result
}
func onDisk(t *testing.T, name string) string {
	t.Helper()
	b, e := os.ReadFile(name)
	must(t, e)
	return string(b)
}

func TestSharingMirrorTwoDevicesAndVersionConflicts(t *testing.T) {
	f := newFixture(t)
	f.enable(100)
	a, _ := f.issue("Codex")
	original := f.writeAI(a, "docs/summary.md", "v1", "")
	peer := &mirrorPeer{s: f.service, allowed: true}
	m1, m2 := newMirror(t), newMirror(t)
	desktop1 := reconcile(t, m1, peer, "synced")
	desktop2 := reconcile(t, m2, peer, "synced")
	if root, e := m1.Location(); e != nil || root != desktop1.Root || filepath.Base(root) != WorkFolder {
		t.Fatal("wrong Explorer location")
	}
	first, second := filepath.Join(desktop1.Root, "docs", "summary.md"), filepath.Join(desktop2.Root, "docs", "summary.md")
	if onDisk(t, first) != "v1" || onDisk(t, second) != "v1" {
		t.Fatal("first delivery")
	}
	// Local offline draft versus a newer NAS revision.
	must(t, os.WriteFile(first, []byte("local draft"), 0600))
	f.writeAI(a, original.Path, "v2 from AI", original.Version)
	conflict := reconcile(t, m1, peer, "conflict")
	if conflict.Path != original.Path || onDisk(t, first) != "local draft" || f.get(a, original.Path) != "v2 from AI" {
		t.Fatal("lost conflict side")
	}
	// The user preserves the local draft under a new name. The original
	// must be fetched, never interpreted as a deletion of the newer version.
	draft := filepath.Join(desktop1.Root, "local.md")
	must(t, os.Rename(first, draft))
	reconcile(t, m1, peer, "synced")
	if onDisk(t, first) != "v2 from AI" || f.get(a, "local.md") != "local draft" {
		t.Fatal("conflict resolution")
	}
	must(t, os.Remove(second))
	st := reconcile(t, m2, peer, "synced")
	if st.Message == "" || onDisk(t, second) != "v2 from AI" {
		t.Fatal("late deletion removed newer data")
	}
	// A lost upload acknowledgement must not cause a second overwrite.
	peer.loseReply = true
	must(t, os.WriteFile(second, []byte("edited in Explorer"), 0600))
	reconcile(t, m2, peer, "pending")
	current, e := f.service.active("A", original.Path)
	must(t, e)
	reconcile(t, m2, peer, "synced")
	after, e := f.service.active("A", original.Path)
	must(t, e)
	if after.Version != current.Version {
		t.Fatal("lost response repeated write")
	}
	reconcile(t, m1, peer, "synced")
	if onDisk(t, first) != "edited in Explorer" {
		t.Fatal("peer did not receive edit")
	}
	// External AI access off has no effect on the private device channel.
	f.do(Command{Op: "ai", AI: false, Area: false, LimitMB: 100})
	must(t, os.Remove(first))
	reconcile(t, m1, peer, "synced")
	reconcile(t, m2, peer, "synced")
	if _, e = os.Stat(second); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("device deletion did not propagate")
	}
	if v := f.do(Command{Op: "status"}); len(v.Trash) != 1 || v.Trash[0].Path != original.Path {
		t.Fatal("device delete not recycled")
	}
}

func TestSharingMirrorQuotaRenameAndIndependentDeletion(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	a, _ := f.issue("Codex")
	_, e := f.sized(a, "full.bin", MB)
	must(t, e)
	peer := &mirrorPeer{s: f.service, allowed: true}
	m := newMirror(t)
	root := reconcile(t, m, peer, "synced").Root
	renamed := filepath.Join(root, "moved.bin")
	must(t, os.Rename(filepath.Join(root, "full.bin"), renamed))
	reconcile(t, m, peer, "synced")
	if state := f.do(Command{Op: "files"}); state.Used != MB || len(state.Entries) != 1 || state.Entries[0].Path != "moved.bin" || len(state.Trash) != 0 {
		t.Fatal("rename was uploaded as a second object")
	}
	draft := filepath.Join(root, "pending.txt")
	must(t, os.WriteFile(draft, []byte("still mine"), 0600))
	reconcile(t, m, peer, "quota")
	if onDisk(t, draft) != "still mine" {
		t.Fatal("rejected local draft lost")
	}
	must(t, os.Remove(renamed))
	reconcile(t, m, peer, "quota")
	if v := f.do(Command{Op: "status"}); v.Used != 0 || len(v.Trash) != 1 {
		t.Fatal("pending upload blocked unrelated delete")
	}
	reconcile(t, m, peer, "synced")
	if f.get(a, "pending.txt") != "still mine" {
		t.Fatal("freed capacity not used on retry")
	}
}

func TestSharingMirrorFailsClosed(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	a, _ := f.issue("Codex")
	v := f.writeAI(a, "base.md", "untouched", "")
	peer := &mirrorPeer{s: f.service, allowed: true}
	m := newMirror(t)
	folder := reconcile(t, m, peer, "synced").Root
	if host, e := m.BoundHost(); e != nil || host != "nas" {
		t.Fatal("missing host pin")
	}
	other := m
	other.Host = "unrelated"
	reconcile(t, other, peer, "blocked")
	if st := m.Sync(t.Context(), peer, Manifest{Ready: true, AreaID: peer.areaID, Limit: MB}); st.State != "blocked" {
		t.Fatal("incomplete manifest deleted data")
	}
	for _, bad := range []string{"../escape", "CON", "Base.md", "base.md/sub"} {
		forged := Manifest{Ready: true, AreaID: peer.areaID, Limit: MB, Entries: []Entry{v, {Path: bad, Version: randomID()}}}
		if _, e := validateManifest(forged); e == nil {
			t.Errorf("unsafe manifest %s", bad)
		}
	}
	// Never interpret a replaced or missing working root as mass deletion.
	must(t, os.Rename(folder, folder+"-old"))
	must(t, os.Mkdir(folder, 0700))
	reconcile(t, m, peer, "blocked")
	if f.get(a, v.Path) != "untouched" {
		t.Fatal("replacement local root erased remote")
	}
	peer.allowed = false
	if _, e := peer.Manifest(t.Context()); !errors.Is(e, ErrDenied) {
		t.Fatal("removed peer read manifest")
	}
	if e := peer.Delete(t.Context(), v); !errors.Is(e, ErrDenied) {
		t.Fatal("removed peer deleted data")
	}
	peer.allowed = true
	_, e := peer.Push(t.Context(), Entry{Path: "short.bin", Size: 10}, bytes.NewBufferString("short"))
	if e == nil {
		t.Fatal("short upload committed")
	}
	_, e = peer.Push(t.Context(), Entry{Path: "revoked.bin", Size: 1}, interruptingReader{run: func() { peer.allowed = false }})
	if !errors.Is(e, ErrDenied) {
		t.Fatal("removed device finished upload")
	}
	if files := f.do(Command{Op: "files"}); len(files.Entries) != 1 || files.Entries[0] != v {
		t.Fatal("failed update changed catalog")
	}
}

func TestSharingMirrorDoesNotPublishUntrackedTreesOrRecoveries(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	peer := &mirrorPeer{s: f.service, allowed: true}
	m := newMirror(t)
	folder := filepath.Join(m.Marker, WorkFolder)
	must(t, os.MkdirAll(folder, 0700))
	must(t, os.WriteFile(filepath.Join(folder, "pre-existing.txt"), []byte("private"), 0600))
	reconcile(t, m, peer, "blocked")
	clean := newMirror(t)
	st := reconcile(t, clean, peer, "synced")
	must(t, os.WriteFile(filepath.Join(st.Root, keptDraft+"previous.txt"), []byte("do not upload"), 0600))
	if result := reconcile(t, clean, peer, "blocked"); !strings.Contains(result.Message, "改稿") {
		t.Fatal("missing recovery hint")
	}
	if state := f.do(Command{Op: "files"}); len(state.Entries) > 0 {
		t.Fatal("unreviewed recovery published")
	}
}

func TestSharingMirrorRequiresReviewAfterRebind(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	a, _ := f.issue("DSH")
	active := f.writeAI(a, "active.md", "host copy", "")
	peer := &mirrorPeer{s: f.service, allowed: true}
	m := newMirror(t)
	work := reconcile(t, m, peer, "synced").Root
	name := filepath.Join(work, "active.md")
	must(t, os.WriteFile(name, []byte("unsent draft"), 0600))
	oldRoot := filepath.Join(f.root, "A")
	must(t, os.Rename(oldRoot, oldRoot+"-before"))
	f.write("A/public/report.txt", "new")
	f.do(Command{Op: "reset"})
	f.enable(1)
	if e := peer.Delete(t.Context(), active); !errors.Is(e, ErrDenied) {
		t.Fatal("old area receipt allowed a deletion")
	}
	status := reconcile(t, m, peer, "blocked")
	if !strings.Contains(status.Message, "身份") || onDisk(t, name) != "unsent draft" {
		t.Fatal("draft changed on rebind")
	}
	if entries := f.do(Command{Op: "files"}).Entries; len(entries) != 1 || entries[0] != active {
		t.Fatal("stale mirror changed the restored area")
	}
	archive := filepath.Join(filepath.Dir(work), "keep-draft.md")
	must(t, os.Rename(name, archive))
	reconcile(t, m, peer, "synced")
	if onDisk(t, name) != "host copy" || onDisk(t, archive) != "unsent draft" {
		t.Fatal("empty folder did not restart from host")
	}
}
