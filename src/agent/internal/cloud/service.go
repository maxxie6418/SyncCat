// Package cloud manages device-local remotes independently of the sync engine.
package cloud

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tailscale.com/atomicfile"
)

// Only the encrypted credential store may serialize Account. The IPC view uses Profile.
type Account struct{ ID, Name, Kind, URL, User, Password, Token, ClientID, ClientSecret string }
type Profile struct {
	Revision string `json:"revision"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	URL      string `json:"url,omitempty"`
	User     string `json:"user,omitempty"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
	Checked  string `json:"checked,omitempty"`
	Total    *int64 `json:"total,omitempty"`
	Used     *int64 `json:"used,omitempty"`
	Free     *int64 `json:"free,omitempty"`
}
type Entry struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Folder      bool   `json:"folder"`
	Size        int64  `json:"size"`
	Modified    string `json:"modified"`
	ObjectID    string `json:"objectId,omitempty"`
	Duplicate   bool   `json:"duplicate,omitempty"`
	Unsupported string `json:"unsupported,omitempty"`
}
type Request struct {
	Entry
	selection                                                                                   os.FileInfo
	Action, ID, Kind, URL, User, Password, ClientID, ClientSecret, Task, Local, AccountRevision string
	Overwrite                                                                                   bool
}
type Task struct {
	Folder    bool      `json:"folder,omitempty"`
	ID        string    `json:"id"`
	Account   string    `json:"account"`
	Name      string    `json:"name"`
	Action    string    `json:"action"`
	Path      string    `json:"path"`
	Target    string    `json:"target,omitempty"`
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	Bytes     int64     `json:"bytes"`
	Total     int64     `json:"total"`
	At        time.Time `json:"at"`
	Retryable bool      `json:"retryable,omitempty"`
	cancel    context.CancelFunc
	retry     *Request
}
type Status struct {
	Available bool      `json:"available"`
	Dropbox   bool      `json:"dropbox"`
	Accounts  []Profile `json:"accounts"`
	Tasks     []Task    `json:"tasks"`
}
type ticket struct {
	account string
	result  any
	err     error
	until   time.Time
}
type Service struct {
	mu       sync.Mutex
	ctx      context.Context
	stop     context.CancelFunc
	wg       sync.WaitGroup
	dir      string
	accounts []Account
	profiles map[string]Profile
	tasks    []*Task
	tickets  map[string]*ticket
	queue    chan struct{}
	locks    map[string]chan struct{}
	loadErr  error
}

func profile(a Account) Profile {
	return Profile{Revision: rand.Text(), ID: a.ID, Name: a.Name, Kind: a.Kind, User: a.User, URL: a.URL, State: "unknown"}
}
func New(parent context.Context, state string) *Service {
	ctx, stop := context.WithCancel(parent)
	s := &Service{ctx: ctx, stop: stop, dir: filepath.Join(state, "cloud"), profiles: map[string]Profile{}, tickets: map[string]*ticket{}, queue: make(chan struct{}, 3), locks: map[string]chan struct{}{}}
	s.accounts, s.loadErr = loadAccounts(s.file())
	for _, a := range s.accounts {
		s.profiles[a.ID] = profile(a)
	}
	if data, err := os.ReadFile(s.history()); err == nil && len(data) <= 1<<20 {
		var tasks []Task
		if json.Unmarshal(data, &tasks) == nil {
			for i := range tasks {
				t := &tasks[i]
				t.Retryable = false
				if t.State == "running" || t.State == "queued" {
					t.State = "interrupted"
					t.Error = "上次退出时任务未完成，请核对目标后重新操作。"
				}
				s.tasks = append(s.tasks, t)
			}
			s.trim()
		}
	}
	return s
}
func (s *Service) Close() { s.stop(); s.wg.Wait() }
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tickets {
		if t.until.IsZero() {
			return true
		}
	}
	return s.busy("")
}
func (s *Service) pending(id string) bool {
	for _, t := range s.tickets {
		if t.account == id && t.until.IsZero() {
			return true
		}
	}
	return false
}
func (s *Service) busy(id string) bool {
	for _, t := range s.tasks {
		if t.cancel != nil && (id == "" || id == t.Account) {
			return true
		}
	}
	return false
}
func (s *Service) file() string    { return filepath.Join(s.dir, "accounts.dat") }
func (s *Service) history() string { return filepath.Join(s.dir, "tasks.json") }
func (s *Service) trim() {
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	kept := s.tasks[:0]
	size := 0
	for _, t := range s.tasks {
		size += len(t.Name) + len(t.Path) + len(t.Error) + len(t.Target) + 256
		if t.cancel != nil || (!t.At.Before(cutoff) && len(kept) < 100 && size < 120<<10) {
			kept = append(kept, t)
		}
	}
	clear(s.tasks[len(kept):])
	s.tasks = kept
}
func (s *Service) persist() error {
	s.trim()
	if err := os.MkdirAll(s.dir, 0700); err == nil {
		// Keep native file picker paths in memory only. A retry after restart must ask again.
		history := make([]Task, 0, len(s.tasks))
		for _, t := range s.tasks {
			copy := *t
			copy.Target = ""
			copy.Retryable = false
			history = append(history, copy)
		}
		if buf, err := json.Marshal(history); err == nil && len(buf) <= 1<<20 && atomicfile.WriteFile(s.history(), buf, 0600) == nil {
			return nil
		}
	}
	return errors.New("无法保存云端任务记录，请核对本机空间。")
}
func (s *Service) index(id string) int {
	return slices.IndexFunc(s.accounts, func(a Account) bool { return a.ID == id })
}
func (s *Service) store(next []Account) error {
	if os.MkdirAll(s.dir, 0700) != nil || saveAccounts(s.file(), next) != nil {
		return errors.New("本机无法保护网盘凭据，未保存更改。")
	}
	s.accounts = next
	return nil
}
func (s *Service) replace(a Account) error {
	next := slices.Clone(s.accounts)
	if i := s.index(a.ID); i >= 0 {
		next[i] = a
	} else {
		next = append(next, a)
	}
	return s.store(next)
}
func (s *Service) account(r Request) (Account, error) {
	i := s.index(r.ID)
	var a Account
	if i >= 0 {
		a = s.accounts[i]
	} else if r.Action != "save" || r.ID != "" {
		return a, errors.New("账号不存在，请刷新。")
	}
	if r.Action != "save" {
		return a, nil
	}
	if i < 0 {
		a.ID = rand.Text()
		a.Kind = r.Kind
	}
	a.Name = strings.TrimSpace(r.Name)
	if a.Kind != r.Kind || a.Name == "" || len(a.Name) > 240 || strings.ContainsAny(a.Name, "\r\n\x00") {
		return a, errors.New("请核对网盘名称和类型。")
	}
	for _, other := range s.accounts {
		if other.ID != a.ID && other.Name == a.Name {
			return a, errors.New("请为每个网盘设置不同的名称。")
		}
	}
	switch a.Kind {
	case "webdav":
		u, err := url.Parse(strings.TrimSpace(r.URL))
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(u.Path, "\\\x00") {
			return a, errors.New("请填写不含凭据或查询参数的 HTTPS WebDAV 地址。")
		}
		for _, part := range strings.Split(u.Path, "/") {
			if part == ".." || part == "." {
				return a, errors.New("WebDAV 目录无效。")
			}
		}
		if r.Password != "" {
			a.Password = r.Password
		} else if a.URL != u.String() || a.User != r.User {
			return a, errors.New("首次连接或更改地址、用户名后须重新输入密码。")
		}
		if a.Password == "" || len(a.Password) > 4096 || len(r.User) > 512 || len(r.URL) > 4096 {
			return a, errors.New("请核对 WebDAV 登录资料。")
		}
		a.URL = u.String()
		a.User = r.User
	case "drive", "dropbox":
		if i < 0 {
			a.ClientID = strings.TrimSpace(r.ClientID)
			a.ClientSecret = strings.TrimSpace(r.ClientSecret)
			if a.ClientID == "" || a.ClientSecret == "" || len(a.ClientID) > 1024 || len(a.ClientSecret) > 1024 {
				return a, errors.New("请填写应用授权资料。")
			}
		}
	default:
		return a, errors.New("不支持该网盘类型。")
	}
	return a, nil
}

var errBusy = errors.New("账号正在处理任务，请稍后重试。")

// Command is called by the serialized native IPC loop. Even a disconnected
// server must not block engine maintenance, tray snapshots or a cancellation.
func (s *Service) Command(r Request) (any, error) {
	if r.Action == "open_guide" {
		return openGuide(r.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.tickets {
		if !t.until.IsZero() && time.Now().After(t.until) {
			delete(s.tickets, id)
		}
	}
	if s.loadErr != nil {
		return nil, errors.New("无法解锁本机网盘配置，已保留原文件。")
	}
	switch r.Action {
	case "status":
		_, err := toolPath()
		out := Status{Available: err == nil, Dropbox: true, Accounts: []Profile{}, Tasks: []Task{}}
		for _, a := range s.accounts {
			out.Accounts = append(out.Accounts, s.profiles[a.ID])
		}
		for _, t := range s.tasks {
			out.Tasks = append(out.Tasks, *t)
		}
		return out, nil
	case "poll":
		t := s.tickets[r.Task]
		if t == nil {
			return nil, errors.New("请求已失效，请刷新。")
		}
		if t.until.IsZero() {
			return map[string]string{"pending": r.Task}, nil
		}
		delete(s.tickets, r.Task)
		return t.result, t.err
	case "cancel", "retry":
		for _, t := range s.tasks {
			if t.ID == r.Task {
				if r.Action == "cancel" && t.cancel != nil {
					t.cancel()
					return true, nil
				}
				if r.Action == "retry" && t.Retryable && t.retry != nil {
					next := *t.retry
					next.Overwrite = r.Overwrite
					ok, err := s.start(next)
					if err == nil {
						t.Retryable = false
						t.retry = nil
					}
					return ok, err
				}
			}
		}
		return nil, errors.New("任务状态已变化，请刷新。")
	case "remove":
		i := s.index(r.ID)
		if i < 0 {
			return nil, errors.New("找不到账号。")
		}
		if r.AccountRevision != s.profiles[r.ID].Revision {
			return nil, errChanged
		}
		if s.busy(r.ID) || s.pending(r.ID) {
			return nil, errBusy
		}
		if err := s.store(slices.Delete(slices.Clone(s.accounts), i, i+1)); err != nil {
			return nil, err
		}
		delete(s.profiles, r.ID)
		delete(s.locks, r.ID)
		for key, t := range s.tickets {
			if t.account == r.ID {
				delete(s.tickets, key)
			}
		}
		s.tasks = slices.DeleteFunc(s.tasks, func(t *Task) bool { return t.Account == r.ID })
		return true, s.persist()
	case "save", "check", "reauth", "upload", "download":
		return s.start(r)
	case "list", "preview", "mkdir", "rename", "delete":
		if s.index(r.ID) < 0 {
			return nil, errors.New("请重新选择网盘。")
		}
		if r.AccountRevision != s.profiles[r.ID].Revision {
			return nil, errChanged
		}
		for _, task := range s.tasks {
			if task.Account == r.ID && task.cancel != nil && (task.Action == "save" || task.Action == "reauth") {
				return nil, errBusy
			}
		}
		if len(s.tickets) >= 10 {
			return nil, errBusy
		}
		key := rand.Text()
		t := &ticket{account: r.ID}
		s.tickets[key] = t
		lock := s.lock(r.ID)
		s.wg.Go(func() {
			timeout := 50 * time.Second
			if r.Action == "delete" || r.Action == "rename" {
				timeout = 10 * time.Minute
			}
			ctx, cancel := context.WithTimeout(s.ctx, timeout)
			defer cancel()
			var data any
			var err error
			select {
			case lock <- struct{}{}:
				var a Account
				a, err = s.current(ctx, r.ID)
				if err == nil {
					data, err = operation(ctx, a, r)
				}
				<-lock
				if err == nil {
					if payload, e := json.Marshal(data); e != nil || len(payload) > 7<<20 {
						data = nil
						err = errCloudLimit
					}
				} else if errors.Is(err, context.DeadlineExceeded) {
					err = errCloudOffline
				}
			case <-ctx.Done():
				err = errors.New("云端请求超时，请稍后刷新。")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.index(r.ID) < 0 || s.profiles[r.ID].Revision != r.AccountRevision {
				data = nil
				err = errors.New("网盘已移除。")
			} else {
				s.recordAccess(r.ID, err)
			}
			t.result = data
			t.err = err
			t.until = time.Now().Add(time.Minute)
		})
		return map[string]string{"pending": key}, nil
	}
	return nil, errors.New("不支持此操作。")
}

// Observe connectivity separately from operation errors such as a duplicate
// filename. Preserve the last quota until an explicit check replaces it.
func (s *Service) recordAccess(id string, err error) {
	p, ok := s.profiles[id]
	if !ok {
		return
	}
	switch auth := authorizationFailure(err); {
	case err == nil:
		p.State = "ready"
		p.Error = ""
	case auth != nil:
		p.State = "auth"
		p.Error = auth.Error()
	case errors.Is(err, errCloudOffline), errors.Is(err, context.DeadlineExceeded):
		p.State = "error"
		p.Error = errCloudOffline.Error()
	default:
		return
	}
	p.Checked = time.Now().UTC().Format(time.RFC3339)
	s.profiles[id] = p
}

func (s *Service) lock(id string) chan struct{} {
	if s.locks[id] == nil {
		s.locks[id] = make(chan struct{}, 1)
	}
	return s.locks[id]
}
func (s *Service) current(ctx context.Context, id string) (Account, error) {
	s.mu.Lock()
	i := s.index(id)
	if i < 0 {
		s.mu.Unlock()
		return Account{}, errors.New("网盘已移除。")
	}
	old := s.accounts[i]
	s.mu.Unlock()
	updated, err := refresh(ctx, old)
	if err == nil && updated != old {
		s.mu.Lock()
		err = s.replace(updated)
		s.mu.Unlock()
	}
	return updated, err
}
func (s *Service) start(r Request) (bool, error) {
	a, err := s.account(r)
	if err != nil {
		return false, err
	}
	transfer := r.Action == "upload" || r.Action == "download"
	if r.ID != "" && r.Action != "check" && r.AccountRevision != s.profiles[r.ID].Revision {
		return false, errChanged
	}
	if !transfer && s.pending(a.ID) {
		return false, errBusy
	}
	if transfer && (!filepath.IsAbs(r.Local) || !safePath(r.Path, r.Action == "upload")) {
		return false, errors.New("请重新选择文件或目录。")
	}
	active := 0
	for _, t := range s.tasks {
		if t.cancel != nil {
			active++
			if (!transfer && t.Account == a.ID) || (t.Action == "save" || t.Action == "reauth") && (r.Action == "save" || r.Action == "reauth" || t.Account == a.ID) {
				return false, errBusy
			}
		}
	}
	if active >= 16 {
		return false, errBusy
	}
	t := &Task{ID: rand.Text(), Account: a.ID, Name: a.Name, Folder: r.Folder, Path: r.Path, Action: r.Action, State: "queued", At: time.Now()}
	if transfer {
		t.Target = r.Local
		t.Name = filepath.Base(r.Local)
		if r.Action == "download" {
			t.Name = filepath.Base(r.Path)
		}
		t.retry = &r
	}
	s.tasks = append([]*Task{t}, s.tasks...)
	if err := s.persist(); err != nil {
		s.tasks = s.tasks[1:]
		return false, err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	t.cancel = cancel
	lock := s.lock(a.ID)
	s.wg.Go(func() {
		defer cancel()
		runTask := func() error {
			// Network-mounted paths can block. Do not open a picker selection
			// while holding the service mutex or occupying the sidecar loop.
			if transfer {
				info, err := r.localInfo()
				if err != nil {
					return err
				}
				r.selection = info
			}
			select {
			case lock <- struct{}{}:
				defer func() { <-lock }()
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case s.queue <- struct{}{}:
				defer func() { <-s.queue }()
			case <-ctx.Done():
				return ctx.Err()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.mu.Lock()
			t.State = "running"
			s.mu.Unlock()
			if !transfer {
				return s.verify(ctx, r, a)
			}
			current, err := s.current(ctx, a.ID)
			if err != nil {
				return err
			}
			return moveFiles(ctx, current, r, func(n, total int64) { s.mu.Lock(); defer s.mu.Unlock(); t.Bytes = n; t.Total = total })
		}
		failure := runTask()
		s.mu.Lock()
		defer s.mu.Unlock()
		t.cancel = nil
		if transfer {
			s.recordAccess(r.ID, failure)
		}
		t.State = "done"
		if failure != nil {
			t.State = "error"
			t.Error = failure.Error()
			if ctx.Err() != nil {
				t.State = "cancelled"
				t.Error = "已中止，请核对已完成文件。"
			}
			auth := authorizationFailure(failure) != nil
			t.Retryable = transfer && r.selection != nil && !auth && !errors.Is(failure, errReplaced)
			if !t.Retryable {
				t.retry = nil
			}
			if p, ok := s.profiles[a.ID]; ok && !transfer && r.Action != "save" {
				p.State = "error"
				p.Checked = time.Now().UTC().Format(time.RFC3339)
				if auth || r.Action == "reauth" {
					p.State = "auth"
				}
				p.Error = t.Error
				s.profiles[a.ID] = p
			}
		} else {
			t.retry = nil
		}
		if err := s.persist(); err != nil {
			t.Error = err.Error()
		}
	})
	return true, nil
}
func (s *Service) verify(parent context.Context, r Request, a Account) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	var err error
	if a.Kind != "webdav" && (r.Action == "reauth" || a.Token == "") {
		a.Token, err = authorize(ctx, a)
	} else {
		a, err = refresh(ctx, a)
	}
	if err != nil {
		return err
	}
	probe, stop := context.WithTimeout(ctx, 40*time.Second)
	defer stop()
	if _, err = run(probe, a, []string{"lsjson", "cloud:", "--stat"}, 1<<20, nil); err != nil {
		if a.Kind == "drive" && errors.Is(err, errCloudDenied) {
			return errors.New("无法读取 Google Drive 根目录。请确认 Client ID 所属项目已启用 Google Drive API，并核对授权账号。")
		}
		return err
	}
	p := profile(a)
	p.State = "ready"
	p.Checked = time.Now().UTC().Format(time.RFC3339)
	if data, err := run(probe, a, []string{"about", "cloud:", "--json"}, 64<<10, nil); err == nil {
		var quota struct{ Total, Used, Free *int64 }
		if json.Unmarshal(data, &quota) == nil {
			p.Total = quota.Total
			p.Used = quota.Used
			p.Free = quota.Free
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.Action == "check" {
		p.Revision = s.profiles[a.ID].Revision
	}
	if err = s.replace(a); err != nil {
		return err
	}
	s.profiles[a.ID] = p
	for _, t := range s.tasks {
		if t.Account == a.ID && (r.Action == "save" || r.Action == "reauth") {
			t.Retryable = false
			t.retry = nil
		}
	}
	return nil
}
