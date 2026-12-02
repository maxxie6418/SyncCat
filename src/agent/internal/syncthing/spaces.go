package syncthing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Space struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Path       string `json:"path"`
	Paused     bool   `json:"paused"`
	State      string `json:"state"`
	Issue      string `json:"issue,omitempty"`
	LocalFiles *int64 `json:"localFiles,omitempty"`
	LocalBytes *int64 `json:"localBytes,omitempty"`
}

type Request struct {
	Action string `json:"action"`
	ID     string `json:"id"`
	Path   string `json:"path"`
	Label  string `json:"label"`
	Paused *bool  `json:"paused"`
}

func (m *Manager) spaces(ctx context.Context, withStatus bool) ([]Space, error) {
	folders := []Space{}
	if err := m.rest(ctx, "GET", "config/folders", nil, &folders); err != nil {
		return nil, err
	}
	for i := range folders {
		f := &folders[i]
		if f.Label == "" {
			f.Label = f.ID
		}
	}
	if withStatus {
		m.readStates(ctx, folders)
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Label < folders[j].Label })
	return folders, nil
}

// Limit concurrent calls and share the snapshot deadline across every folder.
func (m *Manager) readStates(ctx context.Context, folders []Space) {
	jobs := make(chan *Space, len(folders))
	for i := range folders {
		f := &folders[i]
		f.State = "unknown"
		if f.Paused {
			f.State = "paused"
		}
		jobs <- f
	}
	close(jobs)
	var workers sync.WaitGroup
	for i := 0; i < min(4, len(folders)); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for f := range jobs {
				if ctx.Err() != nil {
					return
				}
				f.Issue = checkFolderPath(ctx, f.Path)
				if !f.Paused {
					m.readFolderStatus(ctx, f)
				}
			}
		}()
	}
	workers.Wait()
	for i := range folders {
		f := &folders[i]
		job := m.scans[f.ID]
		if job == nil || f.Paused {
			continue
		}
		select {
		case <-job.done:
			if job.err != nil {
				f.State = "error"
				if f.Issue == "" {
					f.Issue = "引擎未完成上次手动扫描，请重试。"
				}
			}
		default:
			if f.State == "idle" || f.State == "unknown" {
				f.State = "scan-waiting"
			}
		}
	}
}

// A disconnected network volume can block an OS directory open beyond the
// snapshot deadline. Bound outstanding probes even across successive refreshes.
var directoryProbes = make(chan struct{}, 4)

func checkFolderPath(ctx context.Context, path string) string {
	select {
	case directoryProbes <- struct{}{}:
		if ctx.Err() != nil {
			<-directoryProbes
			return ""
		}
	case <-ctx.Done():
		return ""
	}
	done := make(chan error, 1)
	go func() {
		defer func() { <-directoryProbes }()
		dir, err := os.Open(path)
		if err == nil {
			info, statErr := dir.Stat()
			_ = dir.Close()
			err = statErr
			if err == nil && !info.IsDir() {
				err = errors.New("not a directory")
			}
		}
		done <- err
	}()
	select {
	case <-ctx.Done():
		return "本地目录访问检查超时，请确认磁盘连接并刷新。"
	case err := <-done:
		switch {
		case err == nil:
			return ""
		case errors.Is(err, os.ErrNotExist):
			return "本地目录不存在，请确认目录位置或磁盘是否已连接。"
		case errors.Is(err, os.ErrPermission):
			return "无权读取本地目录，请检查目录权限。"
		default:
			return "本地目录不可访问，请检查目录位置、磁盘和读取权限。"
		}
	}
}

func (m *Manager) readFolderStatus(ctx context.Context, f *Space) {
	var status struct {
		State, Error, WatchError string
		Errors                   int
		LocalFiles, LocalBytes   *int64
	}
	if err := m.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(f.ID), nil, &status); err == nil {
		f.LocalFiles, f.LocalBytes = status.LocalFiles, status.LocalBytes
		if status.State != "" {
			f.State = status.State
		}
		if f.Issue == "" {
			switch {
			case strings.Contains(strings.ToLower(status.Error), "folder marker missing"):
				f.Issue = "空间标记缺失，请确认当前目录和磁盘。"
			case status.Error != "" || status.State == "error":
				f.Issue = "引擎报告空间运行异常，请检查目录并重新扫描。"
			case status.Errors > 0:
				f.Issue = fmt.Sprintf("引擎报告 %d 项文件处理错误。", status.Errors)
			case status.WatchError != "":
				f.Issue = "引擎报告文件监听异常，请检查目录访问权限。"
			}
		}
	}
	if f.Issue != "" && (f.State == "idle" || f.State == "unknown") {
		f.State = "error"
	}
}

type scanJob struct {
	done chan struct{}
	err  error // read only after done closes
}

// The official scan endpoint responds when the scan finishes, which can take minutes.
func (m *Manager) queueScan(id string) {
	if job := m.scans[id]; job != nil {
		select {
		case <-job.done:
		default:
			return
		}
	}
	job := &scanJob{done: make(chan struct{})}
	m.scans[id] = job
	api := m.engineAPI
	api.client = &http.Client{Transport: api.client.Transport, CheckRedirect: api.client.CheckRedirect}
	ctx := m.scanCtx
	go func() {
		job.err = api.rest(ctx, "POST", "db/scan?folder="+url.QueryEscape(id), nil, nil)
		close(job.done)
	}()
}

func containsDir(parent, child string) bool {
	if runtime.GOOS == "windows" {
		parent = strings.ToLower(parent)
		child = strings.ToLower(child)
	}
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func overlap(a, b string) bool { return containsDir(a, b) || containsDir(b, a) }

func (m *Manager) allowedDir(input string) (string, error) {
	if !filepath.IsAbs(input) {
		return "", errors.New("请选择已有的绝对目录。")
	}
	p, err := filepath.EvalSymlinks(input)
	if err != nil {
		return "", errors.New("所选目录不存在或不可访问。")
	}
	p = filepath.Clean(p)
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return "", errors.New("请选择已有文件夹。")
	}
	if filepath.Dir(p) == p || overlap(m.root, p) {
		return "", errors.New("无法选择磁盘根目录、应用数据目录或其上级目录。")
	}
	return p, nil
}

func (m *Manager) Add(ctx context.Context, path string) error {
	p, err := m.allowedDir(path)
	if err != nil {
		return err
	}
	folders, err := m.spaces(ctx, false)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		existing := folder.Path
		if resolved, err := filepath.EvalSymlinks(existing); err == nil {
			existing = resolved
		}
		if containsDir(p, existing) && containsDir(existing, p) {
			return nil
		}
		if overlap(existing, p) {
			return errors.New("目录与已配置的同步空间重叠。")
		}
	}
	var folder map[string]any
	if err = m.rest(ctx, "GET", "config/defaults/folder", nil, &folder); err != nil {
		return err
	}
	id, err := randomToken(10)
	if err != nil {
		return errors.New("无法生成空间标识。")
	}
	folder["id"] = "space-" + id
	folder["path"] = p
	folder["label"] = filepath.Base(p)
	folder["paused"] = false
	folder["devices"] = []any{map[string]string{"deviceID": m.device}}
	return m.rest(ctx, "POST", "config/folders", folder, nil)
}

var errSpaceAbsent = errors.New("同步空间不存在，请刷新。")

func (m *Manager) find(ctx context.Context, id string) (Space, error) {
	spaces, err := m.spaces(ctx, false)
	if err != nil {
		return Space{}, err
	}
	for _, space := range spaces {
		if space.ID == id {
			return space, nil
		}
	}
	return Space{}, errSpaceAbsent
}
func (m *Manager) Action(ctx context.Context, req Request) (any, error) {
	action, id := req.Action, req.ID
	if action == "snapshot" {
		return m.Snapshot(ctx), nil
	}
	if action == "restart_engine" {
		if err := m.Start(ctx); err != nil {
			return nil, err
		}
		return m.Snapshot(ctx), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if state, _ := m.status(ctx); state != "ready" {
		return nil, errUnavailable
	}
	if action == "add_space" {
		if err := m.Add(ctx, req.Path); err != nil {
			return nil, err
		}
		return m.Snapshot(ctx), nil
	}
	if id == "" {
		return nil, errors.New("缺少同步空间标识。")
	}
	space, err := m.find(ctx, id)
	if action == "remove_space" && errors.Is(err, errSpaceAbsent) {
		return m.Snapshot(ctx), nil
	}
	if err != nil {
		return nil, err
	}
	switch action {
	case "space_path":
		p, err := m.allowedDir(space.Path)
		if err != nil {
			return nil, err
		}
		if !containsDir(p, space.Path) || !containsDir(space.Path, p) {
			return nil, errors.New("目录实际位置已变化，请核查。")
		}
		return p, nil
	case "set_paused":
		if req.Paused == nil {
			return nil, errors.New("缺少暂停状态。")
		}
		err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]bool{"paused": *req.Paused}, nil)
	case "rename_space":
		label := strings.TrimSpace(req.Label)
		if label == "" || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return nil, errors.New("请输入有效的单行空间名称。")
		}
		if label != space.Label {
			err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]string{"label": label}, nil)
		}
	case "remove_space":
		// Only detach this configuration. Never operate on the folder's path or contents.
		err = m.rest(ctx, "DELETE", "config/folders/"+url.PathEscape(id), nil, nil)
		if err == nil {
			delete(m.scans, id)
		}
	case "scan":
		if space.Paused {
			return nil, errors.New("请先恢复已暂停的空间。")
		}
		m.queueScan(id)
	default:
		return nil, errors.New("未知的应用操作。")
	}
	if err != nil {
		return nil, err
	}
	return m.Snapshot(ctx), nil
}
