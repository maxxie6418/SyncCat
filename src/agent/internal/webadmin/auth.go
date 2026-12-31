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
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	adminName       = "admin"
	loginWindow     = 5 * time.Minute
	loginLock       = 10 * time.Minute
	sessionLifetime = 8 * time.Hour
	sessionIdle     = 10 * time.Minute
)

var (
	errCredentials     = errors.New("账号或密码错误。")
	errLocked          = errors.New("登录已锁定。")
	errBootstrap       = errors.New("请先设置管理员账号。")
	errActivated       = errors.New("管理员账号已设置，请登录。")
	errCode            = errors.New("激活码错误。")
	errUsername        = errors.New("账号应为 1 至 64 个字符，且不能包含控制字符。")
	errSession         = errors.New("请重新登录。")
	errPassword        = errors.New("新密码至少 8 位，且必须同时包含英文字母和数字。")
	errDefaultPassword = errors.New("请设置一个不同于旧版默认密码的新密码。")
	errStore           = errors.New("无法保存登录状态，请稍后重试。")
)

// ErrActivationCode means the first-run credentials have not been supplied.
var ErrActivationCode = errors.New("请在部署配置中设置六位数字激活码 SYNCCAT_ACTIVATION_CODE 后再启动。")

type authState struct {
	Username    string      `json:"username,omitempty"`
	Salt        []byte      `json:"salt,omitempty"`
	Hash        []byte      `json:"hash,omitempty"`
	MustChange  bool        `json:"mustChange"`
	Failures    []time.Time `json:"failures,omitempty"`
	LockedUntil time.Time   `json:"lockedUntil,omitempty"`
}

type auth struct {
	mu             sync.Mutex
	state          authState
	file           string
	activationCode string
	sessions       map[string]loginSession
	now            func() time.Time
}

type loginSession struct {
	expires, idleUntil, verifiedUntil time.Time
}

func (s loginSession) deadline() time.Time {
	return minTime(s.expires, s.idleUntil)
}

func readAuthState(file string) (authState, error) {
	var state authState
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return authState{MustChange: true}, nil
	}
	if err != nil || json.Unmarshal(data, &state) != nil {
		return authState{}, errStore
	}
	if len(state.Salt) == 16 && len(state.Hash) == 32 {
		if !state.MustChange && state.Username == "" {
			state.Username = adminName
		}
		return state, nil
	}
	if state.MustChange && len(state.Salt) == 0 && len(state.Hash) == 0 {
		return state, nil
	}
	return authState{}, errStore
}

func NeedsActivation(file string) (bool, error) {
	state, err := readAuthState(file)
	return state.MustChange, err
}

func openAuth(file, code string) (*auth, error) {
	state, err := readAuthState(file)
	if err != nil {
		return nil, err
	}
	a := &auth{file: file, state: state, sessions: make(map[string]loginSession), now: time.Now}
	if state.MustChange {
		if !validCode(code) {
			return nil, ErrActivationCode
		}
		a.activationCode = code
	}
	return a, nil
}

func validCode(code string) bool {
	return len(code) == 6 && strings.IndexFunc(code, func(ch rune) bool { return ch < '0' || ch > '9' }) == -1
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

func (a *auth) login(username, password string) (string, time.Time, error) {
	return a.authenticate(username, password, false)
}

// A short-lived sharing unlock stays on this server and cannot log the
// administrator out of the Web console. Password changes clear both.
func (a *auth) authenticate(username, password string, sharingOnly bool) (string, time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.state.MustChange {
		return "", time.Time{}, errBootstrap
	}
	if now.Before(a.state.LockedUntil) {
		return "", a.state.LockedUntil, errLocked
	}
	hash, err := passwordKey(password, a.state.Salt)
	if err != nil {
		return "", time.Time{}, errStore
	}
	now = a.now()
	if subtle.ConstantTimeCompare(hash, a.state.Hash) == 1 && strings.TrimSpace(username) == a.state.Username {
		if sharingOnly {
			key := "sharing:" + rand.Text()
			until := now.Add(5 * time.Minute)
			a.sessions[key] = loginSession{expires: until, idleUntil: until, verifiedUntil: until}
			return key, until, nil
		}
		return a.startSession(now), time.Time{}, nil
	}
	return a.rejectAttempt(now, errCredentials)
}

func (a *auth) rejectAttempt(now time.Time, reason error) (string, time.Time, error) {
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
		return "", time.Time{}, err
	}
	if now.Before(state.LockedUntil) {
		return "", state.LockedUntil, errLocked
	}
	return "", time.Time{}, reason
}

func (a *auth) startSession(now time.Time) string {
	clear(a.sessions)
	value := make([]byte, 32)
	rand.Read(value)
	token := base64.RawURLEncoding.EncodeToString(value)
	a.sessions[token] = loginSession{expires: now.Add(sessionLifetime), idleUntil: now.Add(sessionIdle)}
	return token
}

func (a *auth) session(token string) sessionView {
	return a.sessionView(token, false)
}

func (a *auth) sessionView(token string, active bool) sessionView {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	session := a.sessions[token]
	if strings.HasPrefix(token, "sharing:") {
		return sessionView{}
	}
	view := sessionView{SignedIn: now.Before(session.deadline()), NeedsActivation: a.state.MustChange}
	if view.SignedIn {
		if active {
			session.idleUntil = now.Add(sessionIdle)
			a.sessions[token] = session
		}
		view.ValidForMillis = max(1, session.deadline().Sub(now).Milliseconds())
	} else {
		delete(a.sessions, token)
	}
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

func (a *auth) verify(token, password string) (time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	session := a.sessions[token]
	if !now.Before(session.deadline()) {
		return time.Time{}, errSession
	}
	if now.Before(a.state.LockedUntil) {
		return a.state.LockedUntil, errLocked
	}
	hash, err := passwordKey(password, a.state.Salt)
	if err != nil {
		return time.Time{}, errStore
	}
	if subtle.ConstantTimeCompare(hash, a.state.Hash) != 1 {
		_, until, err := a.rejectAttempt(a.now(), errCredentials)
		return until, err
	}
	if !a.now().Before(session.deadline()) {
		return time.Time{}, errSession
	}
	session.verifiedUntil = minTime(session.deadline(), a.now().Add(5*time.Minute))
	a.sessions[token] = session
	return session.verifiedUntil, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (a *auth) verified(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	session := a.sessions[token]
	return a.now().Before(minTime(session.verifiedUntil, session.deadline()))
}

func (a *auth) changePassword(token, password string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	session := a.sessions[token]
	if !a.now().Before(minTime(session.verifiedUntil, session.deadline())) {
		return "", errSession
	}
	if !qualifies(password) || password == "admin321" {
		return "", errPassword
	}
	state := authState{Username: a.state.Username}
	if err := setPassword(&state, password); err != nil {
		return "", err
	}
	if err := a.save(state); err != nil {
		return "", err
	}
	return a.startSession(a.now()), nil
}

func (a *auth) activate(code, username, password string) (string, time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if !a.state.MustChange {
		return "", time.Time{}, errActivated
	}
	if now.Before(a.state.LockedUntil) {
		return "", a.state.LockedUntil, errLocked
	}
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 64 || strings.ContainsFunc(username, unicode.IsControl) {
		return "", time.Time{}, errUsername
	}
	if !qualifies(password) {
		return "", time.Time{}, errPassword
	}
	if password == "admin321" {
		return "", time.Time{}, errDefaultPassword
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(a.activationCode)) != 1 {
		return a.rejectAttempt(now, errCode)
	}
	state := authState{Username: username}
	if err := setPassword(&state, password); err != nil {
		return "", time.Time{}, err
	}
	if err := a.save(state); err != nil {
		return "", time.Time{}, err
	}
	a.activationCode = ""
	return a.startSession(a.now()), time.Time{}, nil
}
