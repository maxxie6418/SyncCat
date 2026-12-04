package webadmin

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	adminName       = "admin"
	initialPassword = "admin321"
	loginWindow     = 5 * time.Minute
	loginLock       = 10 * time.Minute
	sessionLifetime = 8 * time.Hour
)

var (
	errCredentials = errors.New("账号或密码错误。")
	errLocked      = errors.New("登录已锁定。")
	errBootstrap   = errors.New("请先通过服务器本地入口完成首次登录和密码修改。")
	errSession     = errors.New("请重新登录。")
	errPassword    = errors.New("新密码至少 8 位，且必须同时包含英文字母和数字。")
	errUnchanged   = errors.New("请使用与初始密码不同的新密码。")
	errStore       = errors.New("无法保存登录状态，请稍后重试。")
)

type authState struct {
	Salt        []byte      `json:"salt"`
	Hash        []byte      `json:"hash"`
	MustChange  bool        `json:"mustChange"`
	Failures    []time.Time `json:"failures,omitempty"`
	LockedUntil time.Time   `json:"lockedUntil,omitempty"`
}

type auth struct {
	mu       sync.Mutex
	state    authState
	file     string
	sessions map[string]time.Time
	now      func() time.Time
}

func openAuth(file string) (*auth, error) {
	a := &auth{file: file, sessions: make(map[string]time.Time), now: time.Now}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		state := authState{MustChange: true}
		if err := setPassword(&state, initialPassword); err != nil {
			return nil, err
		}
		return a, a.save(state)
	}
	if err != nil || json.Unmarshal(data, &a.state) != nil || len(a.state.Salt) != 16 || len(a.state.Hash) != 32 {
		return nil, errStore
	}
	return a, nil
}

func passwordKey(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600_000, 32)
}

func setPassword(state *authState, password string) error {
	salt := make([]byte, 16)
	rand.Read(salt)
	hash, err := passwordKey(password, salt)
	if err != nil {
		return errStore
	}
	state.Salt, state.Hash = salt, hash
	return nil
}

func qualifies(password string) bool {
	if utf8.RuneCountInString(password) < 8 {
		return false
	}
	var letter, digit bool
	for _, ch := range password {
		letter = letter || 'a' <= ch && ch <= 'z' || 'A' <= ch && ch <= 'Z'
		digit = digit || '0' <= ch && ch <= '9'
	}
	return letter && digit
}

func (a *auth) save(state authState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return errStore
	}
	file, err := os.CreateTemp(filepath.Dir(a.file), ".webauth-")
	if err != nil {
		return errStore
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil || os.Rename(file.Name(), a.file) != nil {
		return errStore
	}
	a.state = state
	return nil
}

func (a *auth) login(username, password string, local bool) (string, bool, time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.state.MustChange && !local {
		return "", false, time.Time{}, errBootstrap
	}
	if now.Before(a.state.LockedUntil) {
		return "", false, a.state.LockedUntil, errLocked
	}
	hash, err := passwordKey(password, a.state.Salt)
	if err != nil {
		return "", false, time.Time{}, errStore
	}
	now = a.now()
	if subtle.ConstantTimeCompare(hash, a.state.Hash) == 1 && username == adminName {
		return a.startSession(now), a.state.MustChange, time.Time{}, nil
	}

	state := a.state
	state.Failures = nil
	cutoff := now.Add(-loginWindow)
	for _, failure := range a.state.Failures {
		if failure.After(cutoff) {
			state.Failures = append(state.Failures, failure)
		}
	}
	state.Failures = append(state.Failures, now)
	if len(state.Failures) >= 3 {
		state.LockedUntil, state.Failures = now.Add(loginLock), nil
	}
	if err := a.save(state); err != nil {
		// Still enforce the limit within this process if the volume is temporarily unwritable.
		a.state = state
		return "", false, time.Time{}, err
	}
	if now.Before(state.LockedUntil) {
		return "", false, state.LockedUntil, errLocked
	}
	return "", false, time.Time{}, errCredentials
}

func (a *auth) startSession(now time.Time) string {
	for token, expires := range a.sessions {
		if !now.Before(expires) {
			delete(a.sessions, token)
		}
	}
	value := make([]byte, 32)
	rand.Read(value)
	token := base64.RawURLEncoding.EncodeToString(value)
	a.sessions[token] = now.Add(sessionLifetime)
	return token
}

func (a *auth) session(token string) sessionView {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	alive := now.Before(a.sessions[token])
	view := sessionView{SignedIn: alive, MustChange: alive && a.state.MustChange}
	if now.Before(a.state.LockedUntil) {
		view.LockedUntil = a.state.LockedUntil.UnixMilli()
	}
	return view
}

func (a *auth) logout(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, token)
}

func (a *auth) changeInitialPassword(token, password string, local bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if !a.state.MustChange || !now.Before(a.sessions[token]) {
		return "", errSession
	}
	if !local {
		return "", errBootstrap
	}
	if password == initialPassword {
		return "", errUnchanged
	}
	if !qualifies(password) {
		return "", errPassword
	}
	state := a.state
	if err := setPassword(&state, password); err != nil {
		return "", err
	}
	state.MustChange = false
	if err := a.save(state); err != nil {
		return "", err
	}
	clear(a.sessions)
	return a.startSession(now), nil
}
