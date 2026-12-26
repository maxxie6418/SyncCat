package webadmin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type backupTask struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Space      string `json:"space"`
	Backend    string `json:"backend"`
	Target     string `json:"target"`
	Credential string `json:"credential"`
	EveryHours int    `json:"everyHours"`
	Keep       int    `json:"keep"`
	Enabled    bool   `json:"enabled"`
	// LastRun is the legacy scheduling anchor. Before separate results were
	// recorded, creation, checks and restores could look like a backup.
	LastRun      int64         `json:"lastRun,omitempty"`
	LastStatus   string        `json:"lastStatus,omitempty"`
	LastRestored string        `json:"lastRestored,omitempty"`
	LastAttempt  int64         `json:"lastAttempt,omitempty"`
	LastSuccess  int64         `json:"lastSuccess,omitempty"`
	LastCheck    *backupResult `json:"lastCheck,omitempty"`
	LastRestore  *backupResult `json:"lastRestore,omitempty"`
}

type backupResult struct {
	At     int64  `json:"at"`
	Status string `json:"status"`
}

type backupSecret struct {
	Password        string `json:"password"`
	AccessKeyID     string `json:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey"`
	Region          string `json:"region"`
	WebDAVUser      string `json:"webdavUser"`
	WebDAVPassword  string `json:"webdavPassword"`
}

type backupSnapshot struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Summary *struct {
		Bytes *uint64 `json:"total_bytes_processed,omitempty"`
	} `json:"summary,omitempty"`
}

type snapshotCheck struct {
	ID string `json:"id"`
	backupResult
}

type Backups struct {
	fileCheck             sync.Mutex
	verified              map[string]snapshotCheck // Last per plan, for this server session only.
	mu                    sync.Mutex
	console               *Console
	file, volume, secrets string
	restic, rclone        string
	ctx                   context.Context
	tasks                 []backupTask
	running               string
	saveFailed            bool
	wg                    sync.WaitGroup
}

var backupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
var errBackup = errors.New("冷备任务或仓库无法访问。")
var errBackupBusy = errors.New("另一个备份操作正在运行。")
var errBackupIdentity = errors.New("如需更换来源空间、备份目标或部署凭据名，请新建备份计划。")
var errWebDAVTool = errors.New("WebDAV 冷备需要随镜像校验的 rclone v1.76.1。请更新服务节点后重试。")

func NewBackups(ctx context.Context, console *Console, volume, secrets string) (*Backups, error) {
	b := &Backups{ctx: ctx, console: console, file: filepath.Join(console.State, "web-backups.json"), volume: volume, secrets: secrets, tasks: []backupTask{}}
	b.restic, _ = exec.LookPath("restic")
	b.rclone, _ = exec.LookPath("rclone")
	data, err := os.ReadFile(b.file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if data != nil && json.Unmarshal(data, &b.tasks) != nil {
		return nil, errBackup
	}
	// A legacy nil slice encodes as null. Always serve an array without
	// rewriting the user's file. Ambiguous Restic tags must never be scheduled.
	if b.tasks == nil {
		b.tasks = []backupTask{}
	}
	seen := make(map[string]bool, len(b.tasks))
	for _, task := range b.tasks {
		if !backupName.MatchString(task.ID) || seen[task.ID] {
			return nil, errBackup
		}
		seen[task.ID] = true
	}
	return b, nil
}

func (b *Backups) Close() {
	b.mu.Lock()
	b.mu.Unlock()
	b.wg.Wait()
}

func (b *Backups) persist(tasks []backupTask) (err error) {
	defer func() { b.saveFailed = err != nil }()
	data, err := json.Marshal(tasks)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(b.file), ".backup-tasks-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), b.file); err != nil {
		return err
	}
	b.tasks = tasks
	return nil
}

func (b *Backups) index(id string) int {
	for i, task := range b.tasks {
		if task.ID == id {
			return i
		}
	}
	return -1
}

func backupURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.ForceQuery || parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(value, "\r\n\x00") {
		return nil, errors.New("远端仓库必须使用无内嵌凭据的 HTTPS 地址。")
	}
	return parsed, nil
}

func (b *Backups) secret(name string) (backupSecret, error) {
	var secret backupSecret
	if !backupName.MatchString(name) {
		return secret, errBackup
	}
	root, err := os.OpenRoot(b.secrets)
	if err != nil {
		return secret, errors.New("请先挂载私有备份凭据目录。")
	}
	defer root.Close()
	file, _, err := openRegular(root, name+".json")
	if err != nil {
		return secret, errors.New("找不到指定的备份凭据。")
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 16384)).Decode(&secret) != nil || secret.Password == "" || strings.ContainsAny(secret.Password, "\r\n\x00") {
		return backupSecret{}, errors.New("备份凭据格式无效。")
	}
	return secret, nil
}

func (b *Backups) validate(task backupTask) error {
	if task.Name == "" || len(task.Name) > 160 || task.Space == "" || task.EveryHours < 1 || task.EveryHours > 720 || task.Keep < 1 || task.Keep > 365 {
		return errors.New("请填写任务名、来源空间及有效的执行和保留设置。")
	}
	// An existing schedule must be pausable even after losing its source or credentials.
	// save still checks identity under the lock, and enabling runs all checks again.
	if task.ID != "" && !task.Enabled {
		return nil
	}
	return b.validateTarget(task)
}

func (b *Backups) validateTarget(task backupTask) error {
	if b.restic == "" {
		return errors.New("当前节点未安装 Restic。")
	}
	if task.Backend == "local" {
		if !backupName.MatchString(task.Target) || strings.HasPrefix(task.Target, "restore-") {
			return errors.New("本地备份目标应为独立备份卷中的仓库目录名。")
		}
	} else {
		target, err := backupURL(task.Target)
		if err != nil {
			return err
		}
		switch task.Backend {
		case "s3":
			if strings.Trim(target.Path, "/") == "" {
				return errors.New("S3 仓库地址须包含桶名称。")
			}
		case "webdav":
			if b.rclone == "" {
				return errors.New("当前节点未安装 WebDAV 支持。")
			}
		default:
			return errBackup
		}
	}
	_, err := b.secret(task.Credential)
	return err
}

func (b *Backups) repository(ctx context.Context, task backupTask, create bool) (string, []string, error) {
	secret, err := b.secret(task.Credential)
	if err != nil {
		return "", nil, err
	}
	env := []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + filepath.Dir(b.file), "XDG_CACHE_HOME=/tmp", "RESTIC_PASSWORD=" + secret.Password}
	switch task.Backend {
	case "local":
		if !backupName.MatchString(task.Target) || strings.HasPrefix(task.Target, "restore-") {
			return "", nil, errBackup
		}
		root, err := os.OpenRoot(b.volume)
		if err != nil {
			return "", nil, errBackup
		}
		defer root.Close()
		if create {
			if err := root.Mkdir(task.Target, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", nil, errBackup
			}
		}
		info, err := root.Lstat(task.Target)
		if err != nil || !info.IsDir() {
			return "", nil, errBackup
		}
		return filepath.Join(b.volume, task.Target), env, nil
	case "s3":
		if _, err := backupURL(task.Target); err != nil {
			return "", nil, err
		}
		env = append(env, "AWS_ACCESS_KEY_ID="+secret.AccessKeyID, "AWS_SECRET_ACCESS_KEY="+secret.SecretAccessKey, "AWS_DEFAULT_REGION="+secret.Region)
		return "s3:" + task.Target, env, nil
	case "webdav":
		if _, err := backupURL(task.Target); err != nil {
			return "", nil, err
		}
		if strings.ContainsAny(secret.WebDAVUser+secret.WebDAVPassword, "\r\n\x00") || strings.Contains(secret.WebDAVUser, ":") {
			return "", nil, errBackup
		}
		// Restic locates its child through PATH. Check the same executable
		// without credentials before allowing it to handle a remote. Older
		// rclone versions could forward custom headers to another origin.
		if !filepath.IsAbs(b.rclone) || filepath.Base(b.rclone) != "rclone" || strings.ContainsRune(b.rclone, os.PathListSeparator) {
			return "", nil, errWebDAVTool
		}
		env[0] = "PATH=" + filepath.Dir(b.rclone) + ":/usr/bin:/bin:/usr/local/bin"
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		command := exec.CommandContext(check, b.rclone, "version")
		command.Env = env[:3:3]
		version, err := command.Output()
		first, _, _ := strings.Cut(string(version), "\n")
		if err != nil || strings.TrimSpace(first) != "rclone v1.76.1" {
			return "", nil, errWebDAVTool
		}
		// WebDAV BasicAuth follows a redirect to another port on the same
		// host. In the pinned build --header is scoped to the original host
		// and port, and HTTPS downgrades are disabled. Only this one Restic
		// operation and its single rclone remote receive the child environment.
		env = append(env, "RCLONE_CONFIG=/dev/null", "RCLONE_CONFIG_SYNCCAT_TYPE=webdav", "RCLONE_CONFIG_SYNCCAT_URL="+task.Target)
		if secret.WebDAVUser != "" || secret.WebDAVPassword != "" {
			auth := base64.StdEncoding.EncodeToString([]byte(secret.WebDAVUser + ":" + secret.WebDAVPassword))
			env = append(env, "RCLONE_HEADER=Authorization: Basic "+auth)
		}
		return "rclone:synccat:restic", env, nil
	}
	return "", nil, errBackup
}

func (b *Backups) run(ctx context.Context, repo string, env []string, out io.Writer, args ...string) error {
	command := exec.CommandContext(ctx, b.restic, append([]string{"--no-cache", "-r", repo}, args...)...)
	command.Env, command.Stdout = env, out
	if err := command.Run(); err != nil {
		return errBackup
	}
	return nil
}

func (b *Backups) snapshots(ctx context.Context, repo string, env []string, task backupTask) ([]backupSnapshot, error) {
	var out bytes.Buffer
	if err := b.run(ctx, repo, env, &out, "snapshots", "--json", "--tag", "synccat-"+task.ID); err != nil {
		return nil, err
	}
	items := []backupSnapshot{}
	if json.Unmarshal(out.Bytes(), &items) != nil {
		return nil, errBackup
	}
	if items == nil {
		items = []backupSnapshot{}
	}
	return items, nil
}

func (b *Backups) backup(ctx context.Context, repo string, env []string, task backupTask) error {
	select {
	case b.console.Gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	root, err := b.console.spaceRoot(ctx, task.Space)
	<-b.console.Gate
	if err != nil {
		return err
	}
	defer root.Close()
	return b.backupRoot(ctx, repo, env, task, root)
}

func (b *Backups) backupRoot(ctx context.Context, repo string, env []string, task backupTask, root *os.Root) error {
	source, err := filepath.Abs(root.Name())
	if err != nil {
		return errBackup
	}
	if err := b.run(ctx, repo, env, nil, "cat", "config"); err != nil {
		if err := b.run(ctx, repo, env, nil, "init"); err != nil {
			return err
		}
	}
	tag := "synccat-" + task.ID
	if err := b.run(ctx, repo, env, nil, "backup", "--tag", tag, "--exclude", ".syncCat", "--exclude", ".stfolder",
		"--exclude", ".syncthing.*.tmp", "--", root.Name()); err != nil {
		return err
	}
	// Older plans may have snapshots from multiple source paths under a single tag.
	return b.run(ctx, repo, env, nil, "forget", "--keep-last", strconv.Itoa(task.Keep), "--tag", tag, "--path", source, "--group-by", "tags")
}

func (b *Backups) verifySnapshot(ctx context.Context, repo string, env []string, task backupTask, id string) error {
	if raw, err := hex.DecodeString(id); err != nil || len(raw) != 32 {
		return errBackup
	}
	items, err := b.snapshots(ctx, repo, env, task)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID == id {
			// Restic reads and authenticates the complete snapshot. Never stage file content.
			return b.run(ctx, repo, env, nil, "dump", id, "/")
		}
	}
	return errBackup
}

func (b *Backups) restore(ctx context.Context, repo string, env []string, task backupTask, snapshot string) (string, error) {
	data, err := hex.DecodeString(snapshot)
	if err != nil || len(data) != 32 {
		return "", errBackup
	}
	snapshots, err := b.snapshots(ctx, repo, env, task)
	if err != nil {
		return "", err
	}
	for _, item := range snapshots {
		if item.ID == snapshot {
			root, err := os.OpenRoot(b.volume)
			if err != nil {
				return "", errBackup
			}
			defer root.Close()
			dir := "restore-" + randomName()
			if err := root.Mkdir(dir, 0700); err != nil {
				return "", errBackup
			}
			if err := b.run(ctx, repo, env, nil, "restore", snapshot, "--verify", "--target", filepath.Join(b.volume, dir)); err != nil {
				return "", err
			}
			return dir, nil
		}
	}
	return "", errBackup
}

func (b *Backups) start(id, action, snapshot string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.startLocked(id, action, snapshot)
}

func (b *Backups) startLocked(id, action, snapshot string) error {
	if b.running != "" || b.ctx.Err() != nil {
		return errBackupBusy
	}
	index := b.index(id)
	if index < 0 {
		return errBackup
	}
	task := b.tasks[index]
	started := time.Now()
	b.running = id
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		ctx, cancel := context.WithTimeout(b.ctx, 12*time.Hour)
		defer cancel()
		repo, env, err := b.repository(ctx, task, action == "run")
		var restored string
		if err == nil {
			switch action {
			case "run":
				err = b.backup(ctx, repo, env, task)
			case "check":
				err = b.run(ctx, repo, env, nil, "check")
			case "verify-snapshot":
				err = b.verifySnapshot(ctx, repo, env, task, snapshot)
			case "restore":
				restored, err = b.restore(ctx, repo, env, task, snapshot)
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.running = ""
		if action == "verify-snapshot" {
			result := snapshotCheck{ID: snapshot, backupResult: backupResult{At: time.Now().UnixMilli(), Status: "success"}}
			if err != nil {
				result.Status = "failed"
			}
			if b.verified == nil {
				b.verified = make(map[string]snapshotCheck)
			}
			b.verified[id] = result
			return
		}
		next := append([]backupTask(nil), b.tasks...)
		index := b.index(task.ID)
		if index < 0 {
			return
		}
		next[index].record(action, started, time.Now(), restored, err)
		if b.persist(next) != nil {
			// Retain the attempt in memory so a full disk does not trigger a
			// new backup on every scheduler tick. Health exposes the write failure.
			b.tasks = next
		}
	}()
	return nil
}

func (t *backupTask) record(action string, started, finished time.Time, restored string, err error) {
	result := backupResult{At: finished.UnixMilli(), Status: "success"}
	if err != nil {
		result.Status = "failed"
	}
	switch action {
	case "run":
		t.LastAttempt, t.LastRun, t.LastStatus = started.UnixMilli(), result.At, result.Status
		if err == nil {
			t.LastSuccess = result.At
		}
	case "check":
		t.LastCheck = &result
	case "restore":
		t.LastRestore = &result
		if err == nil {
			t.LastRestored = restored
		}
	}
}

// BackupHealth is restricted to component state, never plan names, paths or credentials.
type BackupHealth struct {
	Restic     bool `json:"restic"`
	SaveFailed bool `json:"saveFailed"`
	Busy       bool `json:"busy"`
}

func (b *Backups) Health() BackupHealth {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BackupHealth{Restic: b.restic != "", SaveFailed: b.saveFailed, Busy: b.running != ""}
}

func (b *Backups) Schedule() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			b.mu.Lock()
			for _, task := range b.tasks {
				if task.Enabled && task.LastRun > 0 && now.Sub(time.UnixMilli(task.LastRun)) >= time.Duration(task.EveryHours)*time.Hour {
					// A pause or reschedule cannot slip between selection and launch.
					_ = b.startLocked(task.ID, "run", "")
					break
				}
			}
			b.mu.Unlock()
		case <-b.ctx.Done():
			return
		}
	}
}

func (c *Console) backupsList(w http.ResponseWriter, _ *http.Request) {
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"tasks": b.tasks, "verified": b.verified, "running": b.running, "restic": b.restic != "", "webdav": b.rclone != "", "saveFailed": b.saveFailed})
}

func (c *Console) backupsPreflight(w http.ResponseWriter, r *http.Request) {
	var task backupTask
	if !readJSON(w, r, &task) {
		return
	}
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	if err := b.validateTarget(task); err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	status, err := b.preflight(ctx, task)
	if err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

// Probe without initializing a repository, changing a schedule or creating a target.
func (b *Backups) preflight(ctx context.Context, task backupTask) (string, error) {
	if task.Backend == "local" {
		root, err := os.OpenRoot(b.volume)
		if err != nil {
			return "", errBackup
		}
		defer root.Close()
		info, err := root.Lstat(task.Target)
		if errors.Is(err, os.ErrNotExist) {
			return "new", nil
		}
		if err != nil || !info.IsDir() {
			return "", errBackup
		}
		dir, err := root.Open(task.Target)
		if err != nil {
			return "", errBackup
		}
		defer dir.Close()
		if _, err = dir.ReadDir(1); errors.Is(err, io.EOF) {
			return "new", nil
		} else if err != nil {
			return "", errBackup
		}
	}
	repo, env, err := b.repository(ctx, task, false)
	if err != nil {
		return "", err
	}
	if err = b.run(ctx, repo, env, nil, "--no-lock", "cat", "config"); err != nil {
		return "", errors.New("无法读取已有仓库，请核对目标、凭据和网络。新仓库尚未初始化时也无法验证。")
	}
	return "readable", nil
}

func (c *Console) backupsSave(w http.ResponseWriter, r *http.Request) {
	var task backupTask
	if !readJSON(w, r, &task) {
		return
	}
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	task.Name = strings.TrimSpace(task.Name)
	if err := b.validate(task); err != nil {
		consoleError(w, http.StatusBadRequest, err)
		return
	}
	if task.ID == "" || task.Enabled {
		var allowed bool
		c.withManager(w, r, func(ctx context.Context) {
			root, err := c.spaceRoot(ctx, task.Space)
			if err == nil {
				root.Close()
				allowed = true
			} else {
				consoleError(w, http.StatusBadRequest, errPath)
			}
		})
		if !allowed {
			return
		}
	}
	saved, err := b.save(task)
	if errors.Is(err, errBackupBusy) || errors.Is(err, errBackupIdentity) {
		consoleError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (b *Backups) save(task backupTask) (backupTask, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := append([]backupTask{}, b.tasks...)
	if task.ID == "" {
		task.ID = randomName()
		task.LastRun = time.Now().UnixMilli()
		task.LastStatus, task.LastRestored = "", ""
		task.LastAttempt, task.LastSuccess, task.LastCheck, task.LastRestore = 0, 0, nil, nil
		next = append(next, task)
	} else {
		index := b.index(task.ID)
		if index < 0 || task.ID == b.running {
			return backupTask{}, errBackupBusy
		}
		existing := &next[index]
		if existing.Space != task.Space || existing.Backend != task.Backend || existing.Target != task.Target || existing.Credential != task.Credential {
			return backupTask{}, errBackupIdentity
		}
		existing.Name, existing.EveryHours, existing.Keep, existing.Enabled = task.Name, task.EveryHours, task.Keep, task.Enabled
		task = *existing
	}
	if err := b.persist(next); err != nil {
		return backupTask{}, err
	}
	return task, nil
}

func (c *Console) backupsAction(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Action, Snapshot string }
	if !readJSON(w, r, &input) {
		return
	}
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	if input.Action == "verify-snapshot" || input.Action == "restore" {
		if data, err := hex.DecodeString(input.Snapshot); err != nil || len(data) != 32 {
			consoleError(w, http.StatusBadRequest, errBackup)
			return
		}
	} else if input.Action != "run" && input.Action != "check" {
		consoleError(w, http.StatusBadRequest, errBackup)
		return
	}
	if err := b.start(input.ID, input.Action, input.Snapshot); err != nil {
		consoleError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"running": input.ID})
}

func (c *Console) backupsSnapshots(w http.ResponseWriter, r *http.Request) {
	b := c.Backups
	if b == nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	b.mu.Lock()
	index := b.index(r.URL.Query().Get("id"))
	if index < 0 {
		b.mu.Unlock()
		consoleError(w, http.StatusNotFound, errBackup)
		return
	}
	task := b.tasks[index]
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	repo, env, err := b.repository(ctx, task, false)
	if err == nil {
		if items, listErr := b.snapshots(ctx, repo, env, task); listErr == nil {
			writeJSON(w, http.StatusOK, items)
			return
		}
	}
	consoleError(w, http.StatusServiceUnavailable, errBackup)
}
