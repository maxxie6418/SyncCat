package syncthing

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Space struct {
	PriorityUntil      int64          `json:"priorityUntil,omitempty"`
	PriorityCandidate  bool           `json:"priorityCandidate,omitempty"`
	ReceiveOnlyChanged *int64         `json:"receiveOnlyChanged,omitempty"`
	ErrorCount         int            `json:"errorCount,omitempty"`
	ErrorsPending      bool           `json:"errorsPending,omitempty"`
	WatchFailed        bool           `json:"watchFailed,omitempty"`
	WatchRecovered     int64          `json:"watchRecovered,omitempty"`
	Scan               *ScanSample    `json:"scan,omitempty"`
	ContainerPath      string         `json:"containerPath,omitempty"`
	Storage            string         `json:"storage,omitempty"`
	ID                 string         `json:"id"`
	Label              string         `json:"label"`
	Path               string         `json:"path"`
	MarkerName         string         `json:"markerName"`
	Mode               string         `json:"type"`
	Paused             bool           `json:"paused"`
	State              string         `json:"state"`
	Issue              string         `json:"issue,omitempty"`
	LocalFiles         *int64         `json:"localFiles,omitempty"`
	LocalBytes         *int64         `json:"localBytes,omitempty"`
	Members            []folderMember `json:"devices,omitempty"`
	Peers              []PeerProgress `json:"peers,omitempty"`
	Watcher            *bool          `json:"fsWatcherEnabled,omitempty"`
	ScanEvery          *int           `json:"rescanIntervalS,omitempty"`
	needItems          int64
	needFiles          bool
}

type Request struct {
	Native          *NativeRequest   `json:"native"`
	Resources       *ResourceChange  `json:"resources"`
	Sub             string           `json:"sub"`
	Action          string           `json:"action"`
	ID              string           `json:"id"`
	Path            string           `json:"path"`
	Label           string           `json:"label"`
	Paused          *bool            `json:"paused"`
	DeviceID        string           `json:"deviceId"`
	Mode            string           `json:"mode"`
	Watcher         *bool            `json:"fsWatcherEnabled"`
	ScanEvery       *int             `json:"rescanIntervalS"`
	Ignore          []string         `json:"ignore"`
	Previous        []string         `json:"previousIgnore"`
	VersionSettings *VersionSettings `json:"versionSettings"`
}

type AddSpaceResult struct {
	Snapshot
	SpaceID string `json:"spaceId"`
	Created bool   `json:"created"`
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
		m.reviewMarkers(ctx, folders)
		m.readStates(ctx, folders)
		if m.folderIcon != "" {
			for _, folder := range folders {
				if ctx.Err() != nil {
					break
				}
				if folder.Mode != "receiveencrypted" {
					m.reviewFolderIcon(ctx, folder)
				}
			}
		}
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
				if f.Issue == "" {
					f.Issue = checkFolderPath(ctx, f.Path)
				}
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

func (m engineAPI) readFolderStatus(ctx context.Context, f *Space) {
	var status struct {
		State, Error, WatchError  string
		Errors                    int
		LocalFiles, LocalBytes    *int64
		NeedTotalItems, NeedFiles int64
		ReceiveOnlyTotalItems     *int64
	}
	if err := m.rest(ctx, "GET", "db/status?folder="+url.QueryEscape(f.ID), nil, &status); err == nil {
		f.LocalFiles, f.LocalBytes = status.LocalFiles, status.LocalBytes
		f.needItems = status.NeedTotalItems
		f.needFiles = status.NeedFiles > 0
		if f.Mode == "receiveonly" {
			f.ReceiveOnlyChanged = status.ReceiveOnlyTotalItems
		}
		waiting := m.classifyErrors(ctx, f, status.Errors)
		f.WatchFailed = status.WatchError != ""
		if status.State != "" {
			f.State = status.State
		}
		if f.Issue == "" {
			switch {
			case strings.Contains(strings.ToLower(status.Error), "folder marker missing"):
				f.Issue = "空间标记缺失，请确认当前目录和磁盘。"
			case status.Error != "" || status.State == "error":
				f.Issue = "引擎报告空间运行异常，请检查目录并重新扫描。"
			case f.ErrorCount > 0:
				f.Issue = fmt.Sprintf("引擎报告 %d 项文件处理错误。", f.ErrorCount)
				if f.ErrorsPending {
					f.Issue = "已确认部分文件处理失败，请查看文件状态。"
				}
			case status.WatchError != "":
				f.Issue = "引擎报告文件监听异常，请检查目录访问权限。"
			case waiting && (f.State == "idle" || f.State == "sync-waiting" || f.State == "unknown"):
				f.State = sourceWaiting
			case f.ErrorsPending && f.State == "idle":
				f.State = "sync-waiting"
			}
		}
	}
	if f.Issue != "" && (f.State == "idle" || f.State == "unknown") {
		f.State = "error"
	}
}

func (m *Manager) validateScanPath(space Space, sub string) error {
	invalid := errors.New("请在空间内选择已有文件或子目录。")
	if sub == "." || len(sub) > 4096 || !fs.ValidPath(sub) || strings.ContainsAny(sub, "\\:") || strings.IndexFunc(sub, unicode.IsControl) >= 0 {
		return invalid
	}
	resolved, err := m.allowedDir(space.Path)
	if err != nil || !containsDir(space.Path, resolved) || !containsDir(resolved, space.Path) {
		return invalid
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return invalid
	}
	defer root.Close()
	name := ""
	for part := range strings.SplitSeq(sub, "/") {
		if strings.HasPrefix(part, ".") || len(part) > 255 || strings.TrimRight(part, ". ") != part {
			return invalid
		}
		name = filepath.Join(name, part)
		info, e := root.Lstat(name)
		if e != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return invalid
		}
	}
	return nil
}

type scanJob struct {
	sub  string
	done chan struct{}
	err  error // read only after done closes
}

func (m *Manager) queuePath(id, sub string) error {
	if job := m.scans[id]; job != nil {
		select {
		case <-job.done:
		default:
			if job.sub == "" || job.sub == sub || strings.HasPrefix(sub, job.sub+"/") {
				return nil
			}
			return errors.New("此空间正在扫描其他路径，请稍后重试。")
		}
	}
	// Syncthing promotes a nested scan to an ancestor if its immediate
	// parent is absent from the local index. Do not scan sibling paths
	// just because a new directory already exists on disk.
	if slash := strings.LastIndexByte(sub, '/'); slash >= 0 {
		q := url.Values{"folder": {id}, "file": {sub[:slash]}}
		var indexed struct{ Local indexedFile }
		check, cancel := context.WithTimeout(m.scanCtx, 2*time.Second)
		err := m.rest(check, "GET", "db/file?"+q.Encode(), nil, &indexed)
		cancel()
		p := indexed.Local
		if err != nil || p.Type != "FILE_INFO_TYPE_DIRECTORY" || p.Deleted || p.Invalid || p.Ignored || p.MustRescan {
			return errors.New("未能确认上级目录已建立本机索引。为避免扩大扫描范围，本次未扫描，请稍后重试。")
		}
	}
	// The scan endpoint responds only when the scan finishes, which can take minutes.
	job := &scanJob{sub: sub, done: make(chan struct{})}
	m.scans[id] = job
	api := m.engineAPI
	api.client = &http.Client{Transport: api.client.Transport, CheckRedirect: api.client.CheckRedirect}
	ctx := m.scanCtx
	go func() {
		endpoint := "db/scan?folder=" + url.QueryEscape(id)
		if sub != "" {
			endpoint += "&sub=" + url.QueryEscape(sub)
		}
		job.err = api.rest(ctx, "POST", endpoint, nil, nil)
		close(job.done)
	}()
	return nil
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
	if m.spaceRoot != "" {
		root := m.ServiceStorageRoot(p)
		if root == "" || filepath.Clean(input) != p || (root == m.spaceRoot && filepath.Dir(p) != root) {
			return "", errNAS
		}
		if root == m.nasSpaceRoot {
			rel, err := filepath.Rel(root, p)
			if err != nil || !validNASPath(filepath.ToSlash(rel)) {
				return "", errNAS
			}
		}
	}
	return p, nil
}

var spaceIDEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func newSpaceID(folders []Space) (string, error) {
	for range 8 {
		var seed [8]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return "", errors.New("无法生成空间标识。")
		}
		id := "sp-" + spaceIDEncoding.EncodeToString(seed[:])[:12]
		if !slices.ContainsFunc(folders, func(space Space) bool { return space.ID == id }) {
			return id, nil
		}
	}
	return "", errors.New("无法生成可用空间标识，请重试。")
}

func spaceDirectory(space Space) string {
	if resolved, err := filepath.EvalSymlinks(space.Path); err == nil {
		return resolved
	}
	return space.Path
}

func (m *Manager) addSpace(ctx context.Context, path, label string) (string, bool, error) {
	label = strings.TrimSpace(label)
	if strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return "", false, errors.New("请输入有效的单行空间名称。")
	}
	p, err := m.allowedDir(path)
	if err != nil {
		return "", false, err
	}
	if err := m.checkArchiveOverlap(p); err != nil {
		return "", false, err
	}
	folders, err := m.spaces(ctx, false)
	if err != nil {
		return "", false, err
	}
	for _, folder := range folders {
		existing := spaceDirectory(folder)
		if containsDir(p, existing) && containsDir(existing, p) {
			if folder.MarkerName == pendingMarker {
				if err := m.finishMarker(ctx, &folder); err != nil {
					return "", false, err
				}
			}
			return folder.ID, false, nil
		}
		if overlap(existing, p) {
			return "", false, errors.New("目录与已配置的同步空间重叠。")
		}
	}
	id, err := newSpaceID(folders)
	if err != nil {
		return "", false, err
	}
	if label == "" {
		label = filepath.Base(p)
	}
	if err = m.registerFolder(ctx, id, p, label, modeTwoWay, []folderMember{{DeviceID: m.device}}); err != nil {
		return "", false, err
	}
	return id, true, nil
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
	if action == "close_pairing" {
		m.pairingUntil = time.Time{}
		return m.Snapshot(ctx), nil
	}
	if action == "restart_engine" {
		if err := m.Start(ctx); err != nil {
			return nil, err
		}
		return m.Snapshot(ctx), nil
	}
	timeout := 8 * time.Second
	if action == "native" && req.Native != nil && req.Native.Kind == "revert" {
		timeout = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if state, _ := m.status(ctx); state != "ready" {
		return nil, errUnavailable
	}
	if action == "set_paused" || action == "set_transfer_paused" || action == "remove_space" || action == "set_space_mode" {
		if m.loadPriority() == nil && m.priority != nil && (id == m.priority.Target || id == m.priority.Other || action == "set_transfer_paused") {
			_ = m.releasePriority(ctx)
		}
	}
	if action == "native" {
		return m.Native(ctx, req.Native)
	}
	if action != "node_resources" && action != "space_resources" {
		if err := m.prepareNetwork(ctx); err != nil {
			return nil, err
		}
	}
	if action == "inspect_exit" {
		return m.observeExit(ctx, req.DeviceID)
	}
	switch action {
	case "set_transfer_paused":
		if req.Paused == nil {
			return nil, errors.New("缺少暂停状态。")
		}
		if err := m.setTransferPaused(ctx, *req.Paused); err != nil {
			return nil, err
		}
		return m.Snapshot(ctx), nil
	case "node_resources":
		if id != "" {
			return nil, errors.New("本机设置不能指定空间。")
		}
		return m.resourceSettings(ctx, "", req.Resources)
	case "open_pairing":
		if !m.pairingOpen() {
			m.pairingUntil = time.Now().Add(pairingDuration)
		}
		return m.Snapshot(ctx), nil
	case "rename_device":
		if err := m.renameDevice(ctx, req); err != nil {
			return nil, err
		}
		return m.Snapshot(ctx), nil
	case "add_device", "confirm_device", "remove_device", "set_device_paused", "share_space", "stop_sharing", "accept_space", "reject_space":
		return m.peerAction(ctx, req)
	}
	if action == "add_space" {
		spaceID, created, err := m.addSpace(ctx, req.Path, req.Label)
		if err != nil {
			return nil, err
		}
		return AddSpaceResult{Snapshot: m.Snapshot(ctx), SpaceID: spaceID, Created: created}, nil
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
		if space.Mode == "receiveencrypted" {
			return nil, errSpaceMode
		}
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
		if space.MarkerName == pendingMarker {
			return nil, errMarkerPending
		}
		err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]bool{"paused": *req.Paused}, nil)
		if err == nil {
			err = m.forgetTransferPause(id)
		}
	case "set_space_mode":
		err = m.setSpaceMode(ctx, space, req.Mode)
	case "space_ignores":
		return m.spaceIgnores(ctx, space, req.Previous, req.Ignore)
	case "space_version_settings":
		if space.MarkerName == pendingMarker {
			return nil, errMarkerPending
		}
		return m.SpaceVersionSettings(ctx, id, req.VersionSettings)
	case "space_resources":
		if space.MarkerName == pendingMarker {
			return nil, errMarkerPending
		}
		return m.resourceSettings(ctx, id, req.Resources)
	case "set_scan_options":
		if req.Watcher == nil || req.ScanEvery == nil || *req.ScanEvery < 0 || *req.ScanEvery > 365*24*60*60 {
			return nil, errors.New("请输入有效的文件监听状态和扫描间隔，范围为 0 到 31536000 秒。")
		}
		if space.MarkerName == pendingMarker {
			return nil, errMarkerPending
		}
		err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]any{
			"fsWatcherEnabled": *req.Watcher, "rescanIntervalS": *req.ScanEvery,
		}, nil)
	case "rename_space":
		label := strings.TrimSpace(req.Label)
		if label == "" || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return nil, errors.New("请输入有效的单行空间名称。")
		}
		if label != space.Label {
			err = m.rest(ctx, "PATCH", "config/folders/"+url.PathEscape(id), map[string]string{"label": label}, nil)
		}
	case "remove_space":
		// Restore only the app-owned Explorer decoration, never user files.
		if m.folderIcon != "" {
			delete(m.iconReviews, id)
			m.detachFolderIcon(ctx, space)
		}
		err = m.rest(ctx, "DELETE", "config/folders/"+url.PathEscape(id), nil, nil)
		if err == nil {
			delete(m.scans, id)
			delete(m.resourceUndo, id)
			delete(m.markerReviews, id)
			err = errors.Join(m.forgetTransferPause(id), m.forgetFocus(id))
		}
	case "scan", "scan_path":
		if space.Paused {
			return nil, errors.New("请先恢复已暂停的空间。")
		}
		if action == "scan_path" {
			if space.MarkerName == pendingMarker {
				return nil, errMarkerPending
			}
			if err := m.validateScanPath(space, req.Sub); err != nil {
				return nil, err
			}
		} else if req.Sub != "" {
			return nil, errors.New("请使用局部扫描。")
		}
		err = m.queuePath(id, req.Sub)
	default:
		return nil, errors.New("未知的应用操作。")
	}
	if err != nil {
		return nil, err
	}
	return m.Snapshot(ctx), nil
}

// NoteLocation checks the live folder mode for every desktop note operation.
func (m *Manager) NoteLocation(ctx context.Context, id string) (string, bool, error) {
	s, err := m.find(ctx, id)
	if err != nil || id == "" || s.MarkerName == pendingMarker || s.Paused || !supportedMode(s.Mode) {
		return "", true, errPathNote
	}
	dir, err := m.allowedDir(s.Path)
	if err != nil || !containsDir(dir, s.Path) || !containsDir(s.Path, dir) {
		return "", true, errPathNote
	}
	return dir, s.Mode == modeReceive, nil
}

var errPathNote = errors.New("无法使用此空间的笔记。")
