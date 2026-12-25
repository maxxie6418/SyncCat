package webadmin

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Only the private desktop sidecar can invoke these operations. No HTTP route.
const noteName = ".synccat-note.bin"
const noteHeader = "SCNOTE01"
const noteIdle = 5 * time.Minute
const noteLimit = 256 << 10

var noteFailure = errors.New("无法安全读写加密笔记，请检查目录权限和磁盘空间。")
var noteChanged = errors.New("笔记已在其他位置变更，未覆盖。请保留未保存的修改并重新打开。")
var noteDenied = errors.New("当前空间不允许此操作。")
var noteExpired = errors.New("笔记已锁定，请重新打开。")

type NoteRequest struct {
	Op, Space, Password, NewPassword, Token, Revision, Text, Confirm string
}
type noteResult struct {
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	Exists    bool   `json:"exists"`
	ReadOnly  bool   `json:"readOnly"`
	Revision  string `json:"revision"`
	Token     string `json:"token,omitempty"`
	Text      string `json:"text,omitempty"`
	Wait      int64  `json:"wait,omitempty"`
	Wrong     int    `json:"wrong,omitempty"`
}
type noteStore struct {
	mu       sync.Mutex
	sessions map[string]*noteSession
}

// A session retains only the derived key. Recover plaintext from the current,
// authenticated file on demand; never retain an editor buffer here.
type noteSession struct {
	key                       []byte
	token, revision, location string
	deadline                  time.Time // zero while the body has focus
	timer                     *time.Timer
}

func (s *noteStore) forget() {
	for space := range s.sessions {
		s.lock(space)
	}
}

func (s *noteStore) lock(space string) {
	if session := s.sessions[space]; session != nil {
		session.focus()
		clear(session.key)
		delete(s.sessions, space)
	}
}

func (n *noteSession) focus() {
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	n.deadline = time.Time{}
}

func (s *noteStore) blur(space string, now time.Time) {
	n := s.sessions[space]
	if n == nil || !n.deadline.IsZero() {
		return
	}
	// Include time spent suspended even on platforms whose monotonic clock stops.
	n.deadline = now.Round(0).Add(noteIdle)
	deadline := n.deadline
	n.timer = time.AfterFunc(noteIdle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.sessions[space] == n && n.deadline == deadline {
			s.lock(space)
		}
	})
}

func (c *Console) PrivateNote(ctx context.Context, q NoteRequest) (any, error) {
	s := &c.notes
	s.mu.Lock()
	defer s.mu.Unlock()
	switch q.Op {
	case "lock_all":
		s.forget()
		return noteResult{}, nil
	case "lock":
		if q.Token != "" {
			for space, n := range s.sessions {
				if q.Token == n.token && (q.Space == "" || q.Space == space) {
					s.lock(space)
					break
				}
			}
		}
		return noteResult{}, nil
	}
	location, ro, err := c.Manager.NoteLocation(ctx, q.Space)
	if err != nil {
		s.lock(q.Space)
		return nil, noteDenied
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		s.lock(q.Space)
		return nil, noteFailure
	}
	defer root.Close()
	state, err := os.OpenRoot(c.State)
	if err != nil {
		s.lock(q.Space)
		return nil, noteFailure
	}
	defer state.Close()
	return s.run(root, state, ro, q, time.Now())
}

// Check for Syncthing conflict copies without exposing them to ordinary file
// previews or recovery APIs. Stop on the first match and bound listing memory.
func checkNoteConflicts(root *os.Root) error {
	dir, e := root.Open(".")
	if e != nil {
		return noteFailure
	}
	defer dir.Close()
	for {
		entries, err := dir.Readdirnames(128)
		for _, name := range entries {
			if strings.HasPrefix(name, ".synccat-note.sync-conflict-") && strings.HasSuffix(name, ".bin") {
				return errors.New("检测到笔记冲突副本，已停止读写。请保留所有密文，并将冲突副本移到同步空间外单独核对。")
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return noteFailure
		}
	}
}

func noteRead(root *os.Root, name string) ([]byte, error) {
	f, info, e := openRegular(root, name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, noteFailure
	}
	defer f.Close()
	if info.Size() > noteLimit+128 {
		return nil, noteFailure
	}
	b, e := io.ReadAll(io.LimitReader(f, noteLimit+129))
	if e != nil || int64(len(b)) != info.Size() {
		return nil, noteFailure
	}
	return b, nil
}
func noteRevision(b []byte) string {
	if b == nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Recheck after key derivation and disk I/O to avoid overwriting synced edits.
func noteWrite(root *os.Root, name string, b []byte, previous string) error {
	tmp := ".syncthing." + rand.Text() + ".tmp"
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return noteFailure
	}
	defer root.Remove(tmp)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		return noteFailure
	}
	old, e := noteRead(root, name)
	if e != nil {
		return e
	}
	if noteRevision(old) != previous {
		return noteChanged
	}
	if previous == "" {
		if e = root.Link(tmp, name); e != nil {
			return noteFailure
		}
	} else if e = root.Rename(tmp, name); e != nil {
		return noteFailure
	}
	return nil
}

func noteKey(password string, salt []byte) []byte {
	p := []byte(password)
	defer clear(p)
	return argon2.IDKey(p, salt, 2, 19*1024, 1, 32)
}
func noteAEAD(key []byte) (cipher.AEAD, error) {
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, noteFailure
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func noteSeal(key, salt []byte, space, text string) ([]byte, error) {
	a, e := noteAEAD(key)
	if e != nil {
		return nil, e
	}
	header := append([]byte(noteHeader), salt...)
	data := []byte(text)
	defer clear(data)
	return a.Seal(header, nil, data, []byte(noteHeader+space)), nil
}
func notePassword(p string) bool {
	return len(p) <= 1024 && utf8.RuneCountInString(p) >= 6 && strings.TrimSpace(p) != ""
}

// Persist only failed timestamps outside the synced folder. Five failures in a
// rolling window trigger a full five-minute wait from the most recent failure.
type noteAttempts []int64

func (a noteAttempts) recent(now int64) (noteAttempts, int64) {
	const window = int64(noteIdle / time.Millisecond)
	if len(a) >= 5 && a[len(a)-1]+window > now {
		return a, a[len(a)-1] + window - now
	}
	for len(a) > 0 && a[0]+window <= now {
		a = a[1:]
	}
	return a, 0
}
func (s *noteStore) run(root, state *os.Root, ro bool, q NoteRequest, now time.Time) (out noteResult, err error) {
	defer func() {
		if err != nil && (q.Op == "status" || q.Op == "focus" || q.Op == "blur" || errors.Is(err, noteFailure) || errors.Is(err, noteChanged)) {
			// A stale token must not evict a newer, valid session.
			if err != noteExpired {
				s.lock(q.Space)
			}
		}
	}()
	n := s.sessions[q.Space]
	if n != nil && (n.location != root.Name() || !n.deadline.IsZero() && !now.Round(0).Before(n.deadline)) {
		s.lock(q.Space)
		n = nil
	}
	if (q.Op == "focus" || q.Op == "blur") && (n == nil || q.Token != n.token) {
		return out, noteExpired
	}

	if q.Space == "" || !filepath.IsAbs(root.Name()) {
		return out, noteDenied
	}
	if q.Op != "focus" && q.Op != "blur" {
		if e := checkNoteConflicts(root); e != nil {
			s.lock(q.Space)
			return out, e
		}
	}
	raw, e := noteRead(root, noteName)
	if e != nil {
		return out, e
	}
	out = noteResult{Exists: raw != nil, Revision: noteRevision(raw), ReadOnly: ro}
	if n != nil && n.revision != out.Revision {
		s.lock(q.Space)
		n = nil
		if q.Op == "focus" || q.Op == "blur" {
			return out, noteChanged
		}
	}
	path := fmt.Sprintf("note-attempts-%x.json", sha256.Sum256([]byte(q.Space)))
	previous, e := noteRead(state, path)
	if e != nil {
		return out, e
	}
	var attempts noteAttempts
	if previous != nil && (json.Unmarshal(previous, &attempts) != nil || len(attempts) > 5) {
		return out, noteFailure
	}
	attempts, out.Wait = attempts.recent(now.UnixMilli())
	const offset = len(noteHeader) + 16
	if out.Wait > 0 {
		s.lock(q.Space)
		n = nil
	}
	switch q.Op {
	case "status":
		if n != nil {
			if len(raw) < offset+28 || !bytes.HasPrefix(raw, []byte(noteHeader)) {
				return out, noteFailure
			}
			a, e := noteAEAD(n.key)
			if e != nil {
				return out, e
			}
			plain, e := a.Open(nil, nil, raw[offset:], []byte(noteHeader+q.Space))
			if e != nil {
				return out, noteFailure
			}
			out.Text = string(plain)
			clear(plain)
			out.Token = n.token
			if !n.deadline.IsZero() {
				out.ExpiresAt = n.deadline.UnixMilli()
			}
		}
		return out, nil
	case "focus", "blur":
		if n == nil {
			return out, noteExpired
		}
		if q.Op == "focus" {
			for space := range s.sessions {
				if space != q.Space {
					s.blur(space, now)
				}
			}
			n.focus()
		} else {
			s.blur(q.Space, now)
			out.ExpiresAt = n.deadline.UnixMilli()
		}
		return out, nil
	}
	if ro && q.Op != "unlock" {
		return out, noteDenied
	}
	if q.Op == "save" && n != nil && q.Token != n.token {
		return out, noteExpired
	}
	if q.Revision != out.Revision {
		return out, noteChanged
	}
	if q.Op == "clear" {
		if !out.Exists || q.Confirm != q.Space || !bytes.HasPrefix(raw, []byte(noteHeader)) {
			return out, noteDenied
		}
		latest, e := noteRead(root, noteName)
		if e != nil || noteRevision(latest) != out.Revision {
			return out, noteChanged
		}
		if root.Remove(noteName) != nil {
			return out, noteFailure
		}
		s.lock(q.Space)
		return noteResult{Wait: out.Wait}, nil
	}
	if out.Wait > 0 {
		if q.Op == "save" {
			return out, noteExpired
		}
		return out, nil
	}
	if len(q.Text) > noteLimit {
		return out, errors.New("笔记上限为 256 KiB，请缩短内容。")
	}
	if out.Exists && (len(raw) < offset+28 || !bytes.HasPrefix(raw, []byte(noteHeader))) {
		return out, errors.New("笔记格式不支持或文件损坏。")
	}
	if q.Op == "save" {
		if !out.Exists || n == nil || n.token != q.Token || n.revision != out.Revision {
			return out, noteExpired
		}
		next, err := noteSeal(n.key, raw[len(noteHeader):offset], q.Space, q.Text)
		if err != nil {
			return out, err
		}
		if e = noteWrite(root, noteName, next, out.Revision); e != nil {
			return out, e
		}
		out.Revision = noteRevision(next)
		n.revision = out.Revision
		return out, nil
	}
	if q.Op != "create" && q.Op != "unlock" && q.Op != "change" {
		return out, noteDenied
	}
	if (q.Op == "create") == out.Exists {
		return out, noteChanged
	}
	if !notePassword(q.Password) || q.Op == "change" && !notePassword(q.NewPassword) {
		return out, errors.New("密码至少 6 位，不能全为空白。")
	}
	var key []byte
	defer func() { clear(key) }()
	if out.Exists {
		key = noteKey(q.Password, raw[len(noteHeader):offset])
		a, err := noteAEAD(key)
		if err != nil {
			return out, err
		}
		plain, err := a.Open(nil, nil, raw[offset:], []byte(noteHeader+q.Space))
		if err != nil {
			attempts = append(attempts, now.UnixMilli())
			b, _ := json.Marshal(attempts)
			if e = noteWrite(state, path, b, noteRevision(previous)); e != nil {
				return out, e
			}
			out.Wrong = len(attempts)
			_, out.Wait = attempts.recent(now.UnixMilli())
			if out.Wait > 0 {
				s.lock(q.Space)
			}
			return out, nil
		}
		out.Text = string(plain)
		clear(plain)
		if previous != nil && state.Remove(path) != nil {
			return noteResult{}, noteFailure
		}
	}
	if q.Op != "unlock" {
		password := q.Password
		if q.Op == "change" {
			password = q.NewPassword
		}
		salt := make([]byte, 16)
		rand.Read(salt)
		clear(key)
		key = noteKey(password, salt)
		next, err := noteSeal(key, salt, q.Space, out.Text)
		if err != nil {
			return noteResult{}, err
		}
		if e = noteWrite(root, noteName, next, out.Revision); e != nil {
			return noteResult{}, e
		}
		out.Exists = true
		out.Revision = noteRevision(next)
	}
	if q.Op == "unlock" {
		latest, e := noteRead(root, noteName)
		if e != nil || noteRevision(latest) != out.Revision {
			return noteResult{}, noteChanged
		}
	}
	s.lock(q.Space)
	if s.sessions == nil {
		s.sessions = make(map[string]*noteSession)
	}
	out.Token = rand.Text()
	s.sessions[q.Space] = &noteSession{key: key, token: out.Token, location: root.Name(), revision: out.Revision}
	key = nil
	s.blur(q.Space, now)
	out.ExpiresAt = s.sessions[q.Space].deadline.UnixMilli()
	return out, nil
}
