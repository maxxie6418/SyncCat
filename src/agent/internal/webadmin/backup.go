package webadmin

import (
	"bytes"
	"context"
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
	ID           string `json:"id"`
	Name         string `json:"name"`
	Space        string `json:"space"`
	Backend      string `json:"backend"`
	Target       string `json:"target"`
	Credential   string `json:"credential"`
	EveryHours   int    `json:"everyHours"`
	Keep         int    `json:"keep"`
	Enabled      bool   `json:"enabled"`
	LastRun      int64  `json:"lastRun,omitempty"`
	LastStatus   string `json:"lastStatus,omitempty"`
	LastRestored string `json:"lastRestored,omitempty"`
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
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
}

type Backups struct {
	mu                    sync.Mutex
	console               *Console
	file, volume, secrets string
	restic, rclone        string
	ctx                   context.Context
	tasks                 []backupTask
	running               string
	wg                    sync.WaitGroup
}

var backupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
var errBackup = errors.New("冷备任务或仓库无法访问。")
var errBackupBusy = errors.New("另一个备份操作正在运行。")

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
	return b, nil
}

func (b *Backups) Close() {
	b.mu.Lock()
	b.mu.Unlock()
	b.wg.Wait()
}

func (b *Backups) persist(tasks []backupTask) error {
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

func (b *Backups) setting(ctx context.Context, task backupTask) (string, []string, error) {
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
		if err := root.Mkdir(task.Target, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", nil, errBackup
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
		if strings.ContainsAny(secret.WebDAVPassword, "\r\n\x00") {
			return "", nil, errBackup
		}
		command := exec.CommandContext(ctx, b.rclone, "obscure", "-")
		command.Stdin = strings.NewReader(secret.WebDAVPassword + "\n")
		command.Env = env[:3:3]
		obscured, err := command.Output()
		if err != nil {
			return "", nil, errBackup
		}
		env = append(env, "RCLONE_CONFIG=/dev/null", "RCLONE_CONFIG_SYNCCAT_TYPE=webdav", "RCLONE_CONFIG_SYNCCAT_URL="+task.Target,
			"RCLONE_CONFIG_SYNCCAT_USER="+secret.WebDAVUser, "RCLONE_CONFIG_SYNCCAT_PASS="+strings.TrimSpace(string(obscured)))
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
	return b.run(ctx, repo, env, nil, "forget", "--keep-last", strconv.Itoa(task.Keep), "--tag", tag, "--group-by", "tags")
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
	if b.running != "" || b.ctx.Err() != nil {
		return errBackupBusy
	}
	index := b.index(id)
	if index < 0 {
		return errBackup
	}
	task := b.tasks[index]
	b.running = id
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		ctx, cancel := context.WithTimeout(b.ctx, 12*time.Hour)
		defer cancel()
		repo, env, err := b.setting(ctx, task)
		var restored string
		if err == nil {
			switch action {
			case "run":
				err = b.backup(ctx, repo, env, task)
			case "check":
				err = b.run(ctx, repo, env, nil, "check")
			case "restore":
				restored, err = b.restore(ctx, repo, env, task, snapshot)
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.running = ""
		next := append([]backupTask(nil), b.tasks...)
		index := b.index(task.ID)
		if index < 0 {
			return
		}
		if action == "run" {
			next[index].LastRun = time.Now().UnixMilli()
		}
		next[index].LastStatus = "success"
		if err != nil {
			next[index].LastStatus = "failed"
		}
		if restored != "" {
			next[index].LastRestored = restored
		}
		_ = b.persist(next)
	}()
	return nil
}

func (b *Backups) Schedule() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case now := <-ticker.C:
			b.mu.Lock()
			var id string
			for _, task := range b.tasks {
				if task.Enabled && task.LastRun > 0 && now.Sub(time.UnixMilli(task.LastRun)) >= time.Duration(task.EveryHours)*time.Hour {
					id = task.ID
					break
				}
			}
			b.mu.Unlock()
			if id != "" {
				_ = b.start(id, "run", "")
			}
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
	writeJSON(w, http.StatusOK, map[string]any{"tasks": b.tasks, "running": b.running, "restic": b.restic != "", "webdav": b.rclone != ""})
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
	b.mu.Lock()
	defer b.mu.Unlock()
	next := append([]backupTask{}, b.tasks...)
	if task.ID == "" {
		task.ID = randomName()
		task.LastRun = time.Now().UnixMilli()
		task.LastStatus, task.LastRestored = "", ""
		next = append(next, task)
	} else {
		index := b.index(task.ID)
		if index < 0 || task.ID == b.running {
			consoleError(w, http.StatusConflict, errBackupBusy)
			return
		}
		task.LastRun, task.LastStatus, task.LastRestored = next[index].LastRun, next[index].LastStatus, next[index].LastRestored
		next[index] = task
	}
	if err := b.persist(next); err != nil {
		consoleError(w, http.StatusServiceUnavailable, errBackup)
		return
	}
	writeJSON(w, http.StatusOK, task)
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
	if input.Action != "run" && input.Action != "check" && input.Action != "restore" {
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
	repo, env, err := b.setting(ctx, task)
	if err == nil {
		if items, listErr := b.snapshots(ctx, repo, env, task); listErr == nil {
			writeJSON(w, http.StatusOK, items)
			return
		}
	}
	consoleError(w, http.StatusServiceUnavailable, errBackup)
}
