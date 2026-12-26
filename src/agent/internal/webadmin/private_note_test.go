package webadmin

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestPrivateNote(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	state, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer state.Close()
	now := time.Now()
	s := new(noteStore)
	defer func() { s.mu.Lock(); s.forget(); s.mu.Unlock() }()
	q := NoteRequest{Op: "create", Space: "A", Password: "00001"}
	run := func(ro bool) noteResult {
		t.Helper()
		out, err := s.run(root, state, ro, q, now)
		if err != nil {
			t.Fatalf("%s: %v", q.Op, err)
		}
		return out
	}
	reject := func(ro bool) {
		t.Helper()
		if _, err := s.run(root, state, ro, q, now); err == nil {
			t.Fatalf("accepted %s", q.Op)
		}
	}
	reject(false)
	q.Password = "000012"
	reject(true)
	start := time.Now()
	created := run(false)
	t.Log("create", time.Since(start))
	q = NoteRequest{Op: "save", Space: "A", Token: created.Token, Revision: created.Revision, Text: "private-test-密钥"}
	reject(true)
	saved := run(false)
	reject(false)
	raw, _ := os.ReadFile(filepath.Join(root.Name(), noteName))
	if len(raw) == 0 || bytes.Contains(raw, []byte(q.Text)) || bytes.Contains(raw, []byte("000012")) {
		t.Fatal("plaintext")
	}
	if _, err := relativePath(noteName, false); err == nil {
		t.Fatal("generic file access")
	}
	q = NoteRequest{Op: "unlock", Space: "A", Revision: saved.Revision, Password: "wrong1"}
	for i := 1; i <= 5; i++ {
		out := run(false)
		if out.Wrong != i || (out.Wait > 0) != (i == 5) || out.Text != "" {
			t.Fatalf("attempt %d", i)
		}
		if i < 5 {
			now = now.Add(time.Minute)
		}
	}
	s.forget()
	s = new(noteStore)
	q.Password = "000012"
	now = now.Add(5*time.Minute - time.Millisecond)
	if x := run(false); x.Wait != 1 || x.Token != "" {
		t.Fatal("lockout lost on restart")
	}
	now = now.Add(time.Millisecond)
	opened := run(true)
	if !opened.ReadOnly || opened.Text != "private-test-密钥" {
		t.Fatal("read-only unlock")
	}
	q.Op = "change"
	q.NewPassword = "新口令-12345"
	reject(true)
	changed := run(false)
	q.Op = "unlock"
	q.Revision = changed.Revision
	if run(false).Wrong != 1 {
		t.Fatal("old password")
	}
	q.Password = q.NewPassword
	if run(false).Text != opened.Text {
		t.Fatal("change")
	}
	q.Op = "clear"
	reject(false)
	q.Confirm = "A"
	reject(true)
	run(false)
	q.Op = "status"
	if run(false).Exists {
		t.Fatal("clear")
	}
}
func TestNoteRollingWindow(t *testing.T) {
	a := noteAttempts{0, 2000, 3000, 4000}
	remaining, wait := a.recent(300000)
	if len(remaining) != 3 || wait != 0 {
		t.Fatal("window boundary")
	}
	key := make([]byte, 32)
	raw, _ := noteSeal(key, make([]byte, 16), "A", "sample")
	aead, _ := noteAEAD(key)
	if _, err := aead.Open(nil, nil, raw[24:], []byte(noteHeader+"B")); err == nil {
		t.Fatal("wrong space")
	}
	raw[len(raw)-1] ^= 1
	if _, err := aead.Open(nil, nil, raw[24:], []byte(noteHeader+"A")); err == nil {
		t.Fatal("tampering")
	}
}

func TestNoteSecondClient(t *testing.T) {
	open := func() *os.Root {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { root.Close() })
		return root
	}
	a, b, stateA, stateB := open(), open(), open(), open()
	var first, second noteStore
	defer first.forget()
	defer second.forget()
	test := func(store *noteStore, root, state *os.Root, q NoteRequest) noteResult {
		t.Helper()
		r, e := store.run(root, state, false, q, time.Now())
		if e != nil || r.Wrong > 0 {
			t.Fatal(q.Op, e)
		}
		return r
	}
	copyNote := func() {
		raw, e := noteRead(a, noteName)
		if e != nil {
			t.Fatal(e)
		}
		if e = b.WriteFile(noteName, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	password := "test-pass-123456"
	created := test(&first, a, stateA, NoteRequest{Op: "create", Space: "same", Password: password})
	save := NoteRequest{Op: "save", Space: "same", Text: "sample", Revision: created.Revision, Token: created.Token}
	current := test(&first, a, stateA, save)
	copyNote()
	opened := test(&second, b, stateB, NoteRequest{Op: "unlock", Space: "same", Password: password, Revision: current.Revision})
	if opened.Text != save.Text {
		t.Fatal("second client failed to open note")
	}
	save.Revision = current.Revision
	save.Text = "new revision"
	latest := test(&first, a, stateA, save)
	copyNote()
	save.Token = opened.Token
	save.Text = "concurrent edit"
	if _, err := second.run(b, stateB, false, save, time.Now()); err != noteChanged {
		t.Fatal("overwrote remote edit")
	}
	save.Token = created.Token
	save.Revision = latest.Revision
	if _, err := first.run(a, stateA, false, save, time.Now().Add(noteIdle)); err != noteExpired {
		t.Fatal("accepted expired session")
	}
}

func TestNoteSessions(t *testing.T) {
	open := func() *os.Root {
		r, e := os.OpenRoot(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	c := &Console{}
	defer c.notes.forget()
	roots := map[string]*os.Root{"A": open(), "B": open()}
	state := open()
	now := time.Unix(1739000000, 0)
	run := func(q NoteRequest, ro bool) noteResult {
		t.Helper()
		r, e := c.notes.run(roots[q.Space], state, ro, q, now)
		if e != nil {
			t.Fatalf("%s %s: %v", q.Space, q.Op, e)
		}
		return r
	}
	create := func(space string) noteResult {
		return run(NoteRequest{Op: "create", Space: space, Password: "010203"}, false)
	}
	status := func(space string) noteResult { return run(NoteRequest{Op: "status", Space: space}, false) }
	a := create("A")
	if a.ExpiresAt != now.Add(noteIdle).UnixMilli() {
		t.Fatal("new sessions start unfocused")
	}
	focus := NoteRequest{Op: "focus", Token: a.Token, Space: "A"}
	blur := NoteRequest{Op: "blur", Token: a.Token, Space: "A"}
	run(focus, false)
	now = now.Add(24 * time.Hour)
	if r := status("A"); r.Token != a.Token || r.ExpiresAt != 0 {
		t.Fatal("focused session expired")
	}
	first := run(blur, false)
	now = now.Add(299 * time.Second)
	if r := run(blur, false); r.ExpiresAt != first.ExpiresAt {
		t.Fatal("duplicate blur extended deadline")
	}
	run(focus, false)
	now = now.Add(noteIdle)
	if status("A").Token != a.Token {
		t.Fatal("refocus failed")
	}
	b := create("B")
	run(NoteRequest{Op: "focus", Token: b.Token, Space: "B"}, true)
	exp := now.Add(noteIdle).UnixMilli()
	now = now.Add(299 * time.Second)
	saved := run(NoteRequest{Op: "save", Token: a.Token, Space: "A", Revision: a.Revision, Text: "first"}, false)
	if r := status("A"); r.ExpiresAt != exp || r.Token != a.Token || r.Text != "first" || r.Revision != saved.Revision {
		t.Fatal("status or save changed deadline")
	}
	oldKey := c.notes.sessions["A"].key
	now = now.Add(time.Second)
	if r := status("A"); r.Token != "" || r.Text != "" || !r.Exists || !bytes.Equal(oldKey, make([]byte, len(oldKey))) {
		t.Fatal("expired session accessible")
	}
	if _, e := c.notes.run(roots["A"], state, false, focus, now); e != noteExpired {
		t.Fatal("expired focus accepted")
	}
	if status("B").Token != b.Token {
		t.Fatal("B expired with A")
	}
	reopened := run(NoteRequest{Op: "unlock", Password: "010203", Space: "A", Revision: saved.Revision}, false)
	if reopened.Token == a.Token || reopened.Text != "first" {
		t.Fatal("unlock after expiry")
	}
	if _, e := c.notes.run(roots["A"], state, false, blur, now); e != noteExpired {
		t.Fatal("stale token accepted")
	}
	if _, e := c.PrivateNote(t.Context(), NoteRequest{Op: "lock", Token: a.Token}); e != nil || status("A").Token != reopened.Token {
		t.Fatal("stale lock evicted new session")
	}
	if _, e := c.PrivateNote(t.Context(), NoteRequest{Op: "lock_all"}); e != nil || len(c.notes.sessions) != 0 || status("B").Token != "" || status("A").Token != "" {
		t.Fatal("lock all failed")
	}
}

func TestNoteConflictAndReplacement(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	state, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer state.Close()
	var s noteStore
	defer s.forget()
	run := func(q NoteRequest) (noteResult, error) {
		q.Space = "A"
		return s.run(root, state, false, q, time.Now())
	}
	created, e := run(NoteRequest{Op: "create", Password: "123456"})
	if e != nil {
		t.Fatal(e)
	}
	raw, e := root.ReadFile(noteName)
	if e != nil {
		t.Fatal(e)
	}
	const conflict = ".synccat-note.sync-conflict-20261224-125000-ABCDEFG.bin"
	if e = root.WriteFile(conflict, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = run(NoteRequest{Op: "save", Token: created.Token, Revision: created.Revision, Text: "new"}); e == nil || len(s.sessions) != 0 {
		t.Fatal("conflict ignored")
	}
	for _, name := range []string{conflict, noteName} {
		if b, e := root.ReadFile(name); e != nil || !bytes.Equal(b, raw) {
			t.Fatal("ciphertext changed")
		}
	}
	if e = root.Remove(conflict); e != nil {
		t.Fatal(e)
	}
	opened, e := run(NoteRequest{Op: "unlock", Password: "123456", Revision: created.Revision})
	if e != nil || opened.Token == "" {
		t.Fatal(e)
	}
	raw[len(raw)-1] ^= 1
	if e = root.WriteFile(noteName, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = run(NoteRequest{Op: "focus", Token: opened.Token}); e != noteChanged {
		t.Fatal("accepted remote change")
	}
	status, e := run(NoteRequest{Op: "status"})
	if e != nil || status.Token != "" || status.Text != "" {
		t.Fatal("restored stale session")
	}
	rejected, e := run(NoteRequest{Op: "unlock", Password: "123456", Revision: status.Revision})
	if e != nil || rejected.Wrong != 1 || rejected.Token != "" {
		t.Fatal("corrupt ciphertext accepted")
	}
}

func TestNoteBackgroundExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key := bytes.Repeat([]byte{1}, 32)
		s := noteStore{sessions: map[string]*noteSession{"A": {key: key}}}
		s.mu.Lock()
		s.blur("A", time.Now())
		s.mu.Unlock()
		time.Sleep(noteIdle - time.Second)
		s.mu.Lock()
		s.sessions["A"].focus()
		s.mu.Unlock()
		time.Sleep(2 * noteIdle)
		synctest.Wait()
		if len(s.sessions) != 1 || key[0] != 1 {
			t.Fatal("cancelled timer expired focused session")
		}
		s.mu.Lock()
		s.blur("A", time.Now())
		s.mu.Unlock()
		time.Sleep(noteIdle - time.Second)
		s.mu.Lock()
		s.blur("A", time.Now())
		s.mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		if len(s.sessions) != 0 || !bytes.Equal(key, make([]byte, len(key))) {
			t.Fatal("no background key expiry")
		}
	})
}
