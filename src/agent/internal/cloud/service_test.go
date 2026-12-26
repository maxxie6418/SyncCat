package cloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/webdav"
)

func TestCloudBoundaries(t *testing.T) {
	for _, p := range []string{"", ".", "..", "/", "a/../b", "a//b", "a/", "a\\b", "a/b:c", "x\x00", "x."} {
		if safePath(p, false) {
			t.Fatalf("accepted %q", p)
		}
	}
	a := Account{ID: "one", Name: "A", Kind: "webdav", URL: "https://dav.example.org", User: "member", Password: "secret"}
	s := Service{accounts: []Account{a}}
	if _, err := s.account(Request{Action: "save", ID: "one", Entry: Entry{Name: "a"}, Kind: "webdav", URL: "https://other.example.org", User: "member"}); err == nil {
		t.Fatal("saved password should not follow a new URL")
	}
	for _, u := range []string{"http://example.com", "https://name:passwd@example.com", "https://example.com/path?token=abc", "https://example.com/%2E%2E/x"} {
		if _, err := s.account(Request{Action: "save", Entry: Entry{Name: "test"}, Kind: "webdav", URL: u, Password: "test"}); err == nil {
			t.Fatal("accepted invalid address")
		}
	}
}
func TestCloudInterrupted(t *testing.T) {
	dir := t.TempDir()
	s := New(t.Context(), dir)
	s.tasks = []*Task{{ID: "current", State: "running", Target: "hidden", At: time.Now()}, {ID: "expired", At: time.Now().Add(-31 * 24 * time.Hour)}}
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	next := New(t.Context(), dir)
	defer next.Close()
	if len(next.tasks) != 1 || next.tasks[0].State != "interrupted" || next.tasks[0].Target != "" || next.tasks[0].Retryable {
		t.Fatal("unsafe restart")
	}
}
func awaitCloud(t *testing.T, s *Service, r Request) (any, error) {
	t.Helper()
	data, err := s.Command(r)
	end := time.Now().Add(60 * time.Second)
	for time.Now().Before(end) {
		pending, ok := data.(map[string]string)
		if !ok || pending["pending"] == "" {
			return data, err
		}
		time.Sleep(20 * time.Millisecond)
		data, err = s.Command(Request{Action: "poll", Task: pending["pending"]})
	}
	t.Fatal("timeout waiting for result")
	return nil, nil
}
func completed(t *testing.T, s *Service) Task {
	t.Helper()
	end := time.Now().Add(60 * time.Second)
	for time.Now().Before(end) {
		v, err := s.Command(Request{Action: "status"})
		if err != nil {
			t.Fatal(err)
		}
		tasks := v.(Status).Tasks
		if len(tasks) > 0 && tasks[0].State != "running" && tasks[0].State != "queued" {
			return tasks[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timeout waiting for task")
	return Task{}
}
func TestWebDAVRoundTrip(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_RCLONE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_RCLONE to a verified rclone binary")
	}
	bin, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bin)
	oldPath, oldHash, oldEnv, oldProtector := rcloneExecutable, ToolSHA256, cloudEnvironment, accountProtector
	defer func() {
		rcloneExecutable, ToolSHA256, cloudEnvironment, accountProtector = oldPath, oldHash, oldEnv, oldProtector
	}()
	ToolSHA256 = hex.EncodeToString(sum[:])
	rcloneExecutable = func() (string, error) { return binary, nil }
	accountProtector = func(data []byte, _ bool) ([]byte, error) { return bytes.Clone(data), nil }
	root := t.TempDir()
	handler := &webdav.Handler{FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
	secondRoot := t.TempDir()
	second := &webdav.Handler{FileSystem: webdav.Dir(secondRoot), LockSystem: webdav.NewMemLS()}
	var offline, denied, revoked, slow, rejectMove, deletedTarget atomic.Bool
	reading := make(chan struct{}, 1)
	beforeRead := make(chan func() error, 1)
	changed := make(chan error, 1)
	svc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(503)
			return
		}
		u, p, ok := r.BasicAuth()
		if ok && u == "second" && p == "second-test-value" && !revoked.Load() {
			second.ServeHTTP(w, r)
			return
		}
		if !ok || u != "test" || p != "unique-test-value" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(401)
			return
		}
		if slow.Load() && r.Method == "GET" {
			select {
			case reading <- struct{}{}:
			default:
			}
			w.Header().Set("Content-Length", "16")
			_, _ = w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(15 * time.Second):
			}
			return
		}
		if denied.Load() && r.Method == "PUT" {
			w.WriteHeader(403)
			return
		}
		if r.Method == "GET" {
			select {
			case replace := <-beforeRead:
				changed <- replace()
			default:
			}
		}
		if r.Method == "DELETE" && r.URL.Path == "/文 件.txt" {
			deletedTarget.Store(true)
		}
		if rejectMove.Load() && r.Method == "MOVE" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer svc.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: svc.Certificate().Raw}), 0600) != nil {
		t.Fatal("CA")
	}
	cloudEnvironment = func() []string { return append(oldEnv(), "RCLONE_CA_CERT="+ca, "NO_PROXY=127.0.0.1") }
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	stateDir := t.TempDir()
	s := New(ctx, stateDir)
	defer func() { s.Close() }()
	request := func(r Request) any {
		t.Helper()
		data, err := awaitCloud(t, s, r)
		if err != nil {
			t.Fatalf("%s: %v", r.Action, err)
		}
		return data
	}
	task := func(r Request) {
		t.Helper()
		request(r)
		if got := completed(t, s); got.State != "done" {
			t.Fatalf("%s: %s", r.Action, got.Error)
		}
	}
	task(Request{Action: "save", Entry: Entry{Name: "测试"}, URL: svc.URL, Kind: "webdav", User: "test", Password: "unique-test-value"})
	state := request(Request{Action: "status"}).(Status)
	raw, _ := json.Marshal(state)
	if len(state.Accounts) != 1 || bytes.Contains(raw, []byte("unique-test-value")) {
		t.Fatal("profile")
	}
	id := state.Accounts[0].ID
	src := filepath.Join(t.TempDir(), "文 件.txt")
	sample := []byte("cloud round trip")
	if os.WriteFile(src, sample, 0600) != nil {
		t.Fatal("create sample")
	}
	upload := Request{Action: "upload", ID: id, AccountRevision: state.Accounts[0].Revision, Local: src}
	denied.Store(true)
	request(upload)
	if got := completed(t, s); got.State != "error" || !got.Retryable {
		t.Fatal("write denied")
	}
	denied.Store(false)
	deniedTask := completed(t, s)
	if os.Rename(src, src+".old") != nil || os.WriteFile(src, sample, 0600) != nil {
		t.Fatal("replace")
	}
	request(Request{Action: "retry", Task: deniedTask.ID})
	if got := completed(t, s); got.Error != errReplaced.Error() || got.Retryable {
		t.Fatal("reused picker grant")
	}
	stale := upload
	stale.AccountRevision = "expired"
	if _, err := awaitCloud(t, s, stale); !errors.Is(err, errChanged) {
		t.Fatalf("stale account %v", err)
	}
	offline.Store(true)
	request(upload)
	failed := completed(t, s)
	if failed.State != "error" || !failed.Retryable {
		t.Fatal("outage should fail")
	}
	offline.Store(false)
	task(Request{Action: "retry", Task: failed.ID})
	listRoot := func() []Entry {
		return request(Request{Action: "list", ID: id, AccountRevision: state.Accounts[0].Revision}).([]Entry)
	}
	items := listRoot()
	if len(items) != 1 {
		t.Fatal("file missing")
	}
	file := items[0]
	if request(Request{Action: "preview", ID: id, AccountRevision: state.Accounts[0].Revision, Entry: file}).(map[string]string)["text"] != string(sample) {
		t.Fatal("preview")
	}
	dst := t.TempDir()
	download := Request{Action: "download", ID: id, AccountRevision: state.Accounts[0].Revision, Entry: file, Local: dst}
	task(download)
	if got, _ := os.ReadFile(filepath.Join(dst, file.Name)); !bytes.Equal(sample, got) {
		t.Fatal("download mismatch")
	}
	request(download)
	if f := completed(t, s); f.Error != errExists.Error() {
		t.Fatal("must refuse overwrite")
	}
	// Cancel after the server has begun returning bytes. A new version must
	// not replace the existing file until the worker publishes it in full.
	original := []byte("pre-existing")
	local := filepath.Join(dst, file.Name)
	if err = os.WriteFile(local, original, 0600); err != nil {
		t.Fatal(err)
	}
	slow.Store(true)
	download.Overwrite = true
	request(download)
	select {
	case <-reading:
	case <-time.After(15 * time.Second):
		t.Fatal("download did not begin")
	}
	active := request(Request{Action: "status"}).(Status).Tasks[0]
	if !s.Busy() {
		t.Fatal("transfer missing from update guard")
	}
	request(Request{Action: "cancel", Task: active.ID})
	if got := completed(t, s); got.State != "cancelled" || !got.Retryable {
		t.Fatal("cancelled transfer not retryable")
	}
	slow.Store(false)
	if got, _ := os.ReadFile(local); !bytes.Equal(got, original) {
		t.Fatal("cancel overwrote target")
	}
	task(Request{Action: "retry", Task: active.ID, Overwrite: true})
	if got, _ := os.ReadFile(local); !bytes.Equal(got, sample) {
		t.Fatal("retry bytes differ")
	}
	if items, _ := os.ReadDir(dst); len(items) != 1 {
		t.Fatal("local temporary files leaked")
	}
	// Simulate a local editor saving another file under the selected name
	// between the preflight and publication. The size and timestamp match,
	// so only the identity captured before the GET can distinguish them.
	before, err := os.Stat(local)
	if err != nil {
		t.Fatal(err)
	}
	replacement := bytes.Repeat([]byte("x"), len(sample))
	beforeRead <- func() error {
		if err := os.Rename(local, local+".original"); err != nil {
			return err
		}
		if err := os.WriteFile(local, replacement, 0600); err != nil {
			return err
		}
		return os.Chtimes(local, before.ModTime(), before.ModTime())
	}
	request(download)
	conflict := completed(t, s)
	select {
	case err := <-changed:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("expected a GET during the replacement test")
	}
	after, err := os.Stat(local)
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("replacement must have the same size and modification time")
	}
	if conflict.State != "error" || conflict.Error != errChanged.Error() {
		t.Fatalf("did not detect replacement: %s, %s", conflict.State, conflict.Error)
	}
	if got, err := os.ReadFile(local); err != nil || !bytes.Equal(got, replacement) {
		t.Fatal("download overwrote the newer local file")
	}
	file.Name = "改名.txt"
	request(Request{Action: "rename", ID: id, AccountRevision: state.Accounts[0].Revision, Entry: file})
	if _, err := awaitCloud(t, s, Request{Action: "delete", ID: id, AccountRevision: state.Accounts[0].Revision, Entry: file}); !errors.Is(err, errChanged) {
		t.Fatalf("stale delete: %v", err)
	}
	request(Request{Action: "delete", ID: id, AccountRevision: state.Accounts[0].Revision, Entry: listRoot()[0]})
	if len(listRoot()) != 0 {
		t.Fatal("expected empty remote")
	}
	// An explicit replacement must not pre-delete the destination. Some
	// WebDAV servers allow PUT and DELETE but refuse the final MOVE.
	target := filepath.Join(root, filepath.Base(src))
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	request(upload)
	if got := completed(t, s); got.State != "error" || got.Error != errExists.Error() {
		t.Fatal("unexpected default upload overwrite")
	}
	upload.Overwrite = true
	rejectMove.Store(true)
	request(upload)
	failedMove := completed(t, s)
	if failedMove.State != "error" || !failedMove.Retryable {
		t.Fatal("failed publish must be retryable")
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, original) || deletedTarget.Load() {
		t.Fatal("failed MOVE lost the previous cloud file")
	}
	rejectMove.Store(false)
	task(Request{Action: "retry", Task: failedMove.ID, Overwrite: true})
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, sample) || deletedTarget.Load() {
		t.Fatal("retry did not replace the previous version directly")
	}
	folder := filepath.Join(t.TempDir(), "目录")
	if os.MkdirAll(filepath.Join(folder, "空目录"), 0700) != nil || os.WriteFile(filepath.Join(folder, "a.txt"), sample, 0600) != nil {
		t.Fatal("sample directory")
	}
	denied.Store(true)
	request(Request{Action: "upload", ID: id, AccountRevision: state.Accounts[0].Revision, Local: folder, Entry: Entry{Folder: true}})
	broken := completed(t, s)
	if broken.State != "error" || !broken.Retryable {
		t.Fatal("interrupted folder")
	}
	if _, err = os.Stat(filepath.Join(root, "目录")); !os.IsNotExist(err) {
		t.Fatal("partial upload published")
	}
	denied.Store(false)
	task(Request{Action: "retry", Task: broken.ID})
	var dir Entry
	for _, item := range listRoot() {
		if item.Name == "目录" {
			dir = item
		}
	}
	if !dir.Folder {
		t.Fatal("retry did not publish folder")
	}
	task(Request{Action: "download", ID: id, AccountRevision: state.Accounts[0].Revision, Local: dst, Entry: dir})
	if got, _ := os.ReadFile(filepath.Join(dst, "目录", "a.txt")); !bytes.Equal(got, sample) {
		t.Fatal("directory mismatch")
	}
	if _, err = os.Stat(filepath.Join(dst, "目录", "空目录")); err != nil {
		t.Fatal("empty child missing")
	}
	task(Request{Action: "save", Entry: Entry{Name: "第二个账号"}, URL: svc.URL, Kind: "webdav", User: "second", Password: "second-test-value"})
	if err := os.WriteFile(filepath.Join(secondRoot, "目录"), []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = New(ctx, stateDir)
	again := request(Request{Action: "status"}).(Status)
	if len(again.Accounts) != 2 || again.Accounts[0].ID != id || again.Accounts[1].ID == id {
		t.Fatal("account isolation")
	}
	another := again.Accounts[1]
	other := Request{Action: "list", ID: another.ID, AccountRevision: another.Revision}
	listing := request(other).([]Entry)
	if len(listing) != 1 || listing[0].Name != "目录" || listing[0].Folder {
		t.Fatal("wrong account")
	}
	revoked.Store(true)
	if _, e := awaitCloud(t, s, other); !errors.Is(e, errCloudAuth) {
		t.Fatalf("revoked %v", e)
	}
	if request(Request{Action: "status"}).(Status).Accounts[1].State != "auth" {
		t.Fatal("not marked as revoked")
	}
	task(Request{Action: "check", ID: id})
	revoked.Store(false)
	task(Request{Action: "check", ID: another.ID})
	if _, err := awaitCloud(t, s, Request{Action: "remove", ID: id, AccountRevision: state.Accounts[0].Revision}); !errors.Is(err, errChanged) {
		t.Fatal("stale removal")
	}
	// A rejected credential change must retain the old credential and revision.
	request(Request{Action: "save", ID: id, AccountRevision: again.Accounts[0].Revision, Kind: "webdav", Entry: Entry{Name: "新凭据"}, URL: svc.URL, User: "test", Password: "wrong"})
	if got := completed(t, s); got.State != "error" {
		t.Fatal("bad credential accepted")
	}
	task(Request{Action: "check", ID: id})
	request(Request{Action: "remove", ID: id, AccountRevision: again.Accounts[0].Revision})
	if _, err = os.Stat(filepath.Join(root, "目录", "a.txt")); err != nil {
		t.Fatal("disconnect must preserve data")
	}
}
