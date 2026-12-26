//go:build linux

package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/mod/semver"

	"synccat/agent/internal/updatefeed"
)

const updateGroup = 10001
const maxDockerImage = 2 << 30

type dockerStatus struct {
	output
	Phase                 string `json:"phase"`
	CredentialInput       bool   `json:"credentialInput"`
	EnvironmentCredential bool   `json:"environmentCredential"`
	OfflineImport         bool   `json:"offlineImport"`
	PinnedUpdate          bool   `json:"pinnedUpdate"`
}

type dockerHost struct {
	project, envFile, socketDir string
	compose                     []string
	cache                       updatefeed.Cache
	mu                          sync.Mutex
	status                      dockerStatus
	busy                        bool
}

func serveDockerHost(args []string) error {
	host := dockerHost{status: dockerStatus{Phase: "idle"}}
	flags := flag.NewFlagSet("docker-host", flag.ContinueOnError)
	flags.StringVar(&host.project, "project", "synccat", "existing Compose project name")
	flags.Func("compose", "absolute path to an existing Compose file, repeat in deployment order", func(file string) error {
		if !filepath.IsAbs(file) {
			return errors.New("Compose 文件必须使用绝对路径")
		}
		host.compose = append(host.compose, file)
		return nil
	})
	flags.StringVar(&host.envFile, "env-file", "", "absolute path to the existing private .env file")
	flags.StringVar(&host.socketDir, "socket-dir", "", "absolute path to a dedicated directory for the update socket")
	bootstrap := flags.Bool("bootstrap", false, "perform the first upgrade from an idle server without the host update integration")
	stage := flags.String("stage", "", "directory of a signed local release to use for bootstrap")
	version := flags.String("version", "", "tag of the locally staged bootstrap release")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || len(host.compose) == 0 || !filepath.IsAbs(host.envFile) ||
		!filepath.IsAbs(host.socketDir) || !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`).MatchString(host.project) ||
		((*stage != "" || *version != "") && (!*bootstrap || !filepath.IsAbs(*stage) || !updatefeed.ValidVersion(*version))) {
		return errors.New("请指定现有 Compose 项目、配置文件和独立的更新套接字目录")
	}
	if err := host.prepareSocketDir(); err != nil {
		return err
	}
	lock, err := os.OpenFile(host.envFile+".update.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("已有宿主机更新器占用此部署配置")
	}
	if *bootstrap {
		return host.upgrade(context.Background(), true, *stage, *version, host.releaseFeed())
	}

	socket := filepath.Join(host.socketDir, "host.sock")
	if info, err := os.Lstat(socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("更新套接字路径已被其他文件占用")
		}
		if err := os.Remove(socket); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chown(socket, os.Geteuid(), updateGroup); err != nil {
		return err
	}
	if err = os.Chmod(socket, 0660); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", host.handleStatus)
	mux.HandleFunc("POST /check", host.handleCheck)
	mux.HandleFunc("POST /update", host.handleUpdate)
	mux.HandleFunc("POST /offline", host.handleOffline)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second}
	return server.Serve(listener)
}

func (h *dockerHost) prepareSocketDir() error {
	err := os.Mkdir(h.socketDir, 0750)
	if err == nil {
		return os.Chown(h.socketDir, os.Geteuid(), updateGroup)
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(h.socketDir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || stat.Uid != uint32(os.Geteuid()) || stat.Gid != updateGroup || info.Mode().Perm() != 0750 {
		return errors.New("更新套接字目录必须归宿主机更新用户和容器组 10001 所有，权限为 0750")
	}
	return nil
}

func (h *dockerHost) handleStatus(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	status := h.status
	h.mu.Unlock()
	writeDockerStatus(w, status)
}

func (h *dockerHost) handleCheck(w http.ResponseWriter, r *http.Request) {
	refresh := r.Header.Get("X-SyncCat-Refresh") == "1"
	h.startTask(w, func() error { return h.checkRelease(refresh) })
}

func (h *dockerHost) releaseFeed() updatefeed.Client {
	feed := releaseFeed(os.Getenv("SYNCCAT_UPDATE_GITHUB_TOKEN"))
	feed.Cache = &h.cache
	return feed
}

func (h *dockerHost) handleUpdate(w http.ResponseWriter, r *http.Request) {
	feed := h.releaseFeed()
	if header := r.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || !updatefeed.ValidToken(token) {
			writeDockerError(w, http.StatusBadRequest, errors.New("更新凭据格式无效"))
			return
		}
		feed.Token = token
	}
	// Old Web clients have no header. A malformed pin must never turn into
	// a request for the latest (potentially different) release.
	version := r.Header.Get("X-SyncCat-Version")
	if values := r.Header.Values("X-SyncCat-Version"); len(values) != 0 &&
		(len(values) != 1 || !updatefeed.ValidVersion(version) || semver.Prerelease(version) != "") {
		writeDockerError(w, http.StatusBadRequest, errors.New("请选择有效的正式发布版本"))
		return
	}
	h.startTask(w, func() error { return h.upgrade(context.Background(), false, "", version, feed) })
}

func (h *dockerHost) beginTask() (dockerStatus, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busy {
		return h.status, false
	}
	h.busy = true
	h.status = dockerStatus{Phase: "checking"}
	return h.status, true
}

func (h *dockerHost) finishTask(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy = false
	if err != nil {
		h.status = dockerStatus{Phase: "idle", output: output{Error: err.Error(), RetryAt: updatefeed.RetryAt(err)}}
	}
}

func (h *dockerHost) startTask(w http.ResponseWriter, run func() error) {
	status, start := h.beginTask()
	if start {
		go func() { h.finishTask(run()) }()
	}
	writeDockerStatus(w, status)
}

func (h *dockerHost) checkRelease(refresh bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	current, err := h.nodeStatus(ctx)
	if err != nil {
		return err
	}
	feed := h.releaseFeed()
	check := feed.Latest
	if refresh {
		check = feed.Refresh
	}
	version, err := check(ctx, "docker", current.Version)
	if err != nil {
		return err
	}
	if version == "" {
		h.setStatus("current", current.Version)
	} else {
		h.setStatus("available", version)
	}
	return nil
}

func writeDockerStatus(w http.ResponseWriter, status dockerStatus) {
	writeDockerResponse(w, http.StatusOK, status)
}

func writeDockerError(w http.ResponseWriter, code int, err error) {
	writeDockerResponse(w, code, dockerStatus{Phase: "idle", output: output{Error: err.Error(), RetryAt: updatefeed.RetryAt(err)}})
}

func writeDockerResponse(w http.ResponseWriter, code int, status dockerStatus) {
	status.CredentialInput, status.OfflineImport, status.PinnedUpdate = true, true, true
	status.EnvironmentCredential = os.Getenv("SYNCCAT_UPDATE_GITHUB_TOKEN") != ""
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

func (h *dockerHost) setStatus(phase, version string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status = dockerStatus{Phase: phase, output: output{Version: version}}
}

func (h *dockerHost) upgrade(parent context.Context, bootstrap bool, stage, version string, feed updatefeed.Client) error {
	ctx, cancel := context.WithTimeout(parent, 45*time.Minute)
	defer cancel()
	before, err := h.nodeStatus(ctx)
	if err != nil {
		return err
	}
	if bootstrap && semver.Compare(before.Version, "v0.7.1") >= 0 {
		return errors.New("首次接入命令只用于尚未支持宿主机更新的旧服务节点")
	}
	if version == "" {
		version, err = feed.Latest(ctx, "docker", before.Version)
		if err != nil {
			return err
		}
		if version == "" {
			h.setStatus("current", before.Version)
			if bootstrap {
				return errors.New("当前没有可用于首次接入的签名 Docker 版本")
			}
			return nil
		}
	}
	// A local bootstrap archive bypasses discovery. Keep it on the stable
	// channel, and never switch a stable node to a pre-release on upgrade.
	if !updatefeed.ValidVersion(version) || (semver.Prerelease(version) != "" &&
		(stage != "" || semver.Prerelease(before.Version) == "")) {
		return errors.New("请选择有效的正式发布版本")
	}
	if semver.Compare(version, before.Version) <= 0 {
		return errors.New("所选 Docker 版本没有高于运行中的版本")
	}
	if stage == "" {
		stage, err = os.MkdirTemp("", "synccat-docker-update-")
		if err != nil {
			return errors.New("无法创建 Docker 更新暂存目录")
		}
		defer os.RemoveAll(stage)
		h.setStatus("downloading", version)
		err = download(ctx, stage, version, "docker", feed, func(progress output) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.status.Downloaded, h.status.Total = progress.Downloaded, progress.Total
			return nil
		})
		if err != nil {
			return err
		}
	}
	archive, err := verifyPackage(stage, version, "docker")
	if err != nil {
		return err
	}
	if err = h.loadImage(ctx, archive, version); err != nil {
		return err
	}
	if !bootstrap {
		h.setStatus("waiting", version)
		if err = h.waitForIdle(ctx); err != nil {
			return err
		}
	}
	h.setStatus("installing", version)
	if err = h.replaceContainer(ctx, before, version, bootstrap); err != nil {
		return err
	}
	h.setStatus("complete", version)
	if bootstrap {
		fmt.Println("SyncCat", version, "已就绪")
	}
	return nil
}

type dockerNode struct {
	Version  string `json:"appVersion"`
	DeviceID string `json:"deviceId"`
	Engine   string `json:"engineState"`
}

func (h *dockerHost) composeCommand(ctx context.Context, version string, includeUpdater bool, args ...string) ([]byte, error) {
	dir := filepath.Dir(h.compose[0])
	updateFile := filepath.Join(dir, "compose.update.yaml")
	options := []string{"compose", "--project-directory", dir, "--project-name", h.project,
		"--env-file", h.envFile}
	for _, file := range h.compose {
		if filepath.Clean(file) != updateFile {
			options = append(options, "-f", file)
		}
	}
	if includeUpdater {
		options = append(options, "-f", updateFile)
	}
	cmd := exec.CommandContext(ctx, "docker", append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "SYNCCAT_UPDATE_SOCKET_DIR="+h.socketDir)
	if version != "" {
		cmd.Env = append(cmd.Env, "SYNCCAT_VERSION="+strings.TrimPrefix(version, "v"))
	}
	return cmd.Output()
}

func (h *dockerHost) nodeStatus(ctx context.Context) (dockerNode, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var node dockerNode
	raw, err := h.composeCommand(ctx, "", false, "exec", "-T", "synccat", "synccat-server", "ctl", "status")
	if err != nil || json.Unmarshal(raw, &node) != nil || node.DeviceID == "" || node.Engine != "ready" {
		return dockerNode{}, errors.New("无法确认现有容器的版本、设备身份或引擎状态")
	}
	if !strings.HasPrefix(node.Version, "v") {
		node.Version = "v" + node.Version
	}
	if !updatefeed.ValidVersion(node.Version) {
		return dockerNode{}, errors.New("运行中的容器版本无效")
	}
	return node, nil
}

func (h *dockerHost) waitForIdle(ctx context.Context) error {
	for ctx.Err() == nil {
		check, cancel := context.WithTimeout(ctx, 30*time.Second)
		raw, err := h.composeCommand(check, "", false, "exec", "-T", "synccat", "synccat-server", "ctl", "update-ready")
		cancel()
		if err == nil && strings.TrimSpace(string(raw)) == "true" {
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	return errors.New("等待同步空闲超时，当前服务未切换")
}

func (h *dockerHost) loadImage(ctx context.Context, archive, version string) error {
	file, err := os.Open(archive)
	if err != nil {
		return errors.New("无法打开已验证的 Docker 发布包")
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		return errors.New("Docker 发布包格式无效")
	}
	defer z.Close()
	reader := tar.NewReader(z)
	for {
		entry, err := reader.Next()
		if err != nil {
			return errors.New("Docker 发布包缺少镜像")
		}
		if entry.Name != "image.tar" {
			continue
		}
		if entry.Typeflag != tar.TypeReg || entry.Size <= 0 || entry.Size > maxDockerImage {
			return errors.New("Docker 发布包中的镜像无效")
		}
		load := exec.CommandContext(ctx, "docker", "image", "load")
		load.Stdin = reader
		if err = load.Run(); err != nil {
			return errors.New("无法导入新版镜像")
		}
		if _, err = exec.CommandContext(ctx, "docker", "image", "inspect", "synccat:"+version).Output(); err != nil {
			return errors.New("导入的镜像缺少目标版本标签")
		}
		return nil
	}
}

func (h *dockerHost) replaceContainer(ctx context.Context, before dockerNode, version string, bootstrap bool) error {
	if err := h.checkVolumeBindings(ctx, version); err != nil {
		return err
	}
	if err := exec.CommandContext(ctx, "docker", "image", "inspect", "synccat:"+before.Version).Run(); err != nil {
		return errors.New("缺少当前版本的镜像，无法保留回退入口")
	}
	original, err := readPrivateEnv(h.envFile)
	if err != nil {
		return err
	}
	if err = writePrivateEnv(h.envFile, withVersion(original, version)); err != nil {
		return errors.New("无法保存新版 Compose 版本")
	}
	up := []string{"up", "--detach", "--no-deps", "--no-build", "--pull", "never", "--wait", "--wait-timeout", "100", "synccat"}
	if _, err = h.composeCommand(ctx, version, true, up...); err == nil {
		node, statusErr := h.nodeStatus(ctx)
		if statusErr == nil && node.Version == version && node.DeviceID == before.DeviceID {
			return nil
		}
	}
	rollback, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	saveErr := writePrivateEnv(h.envFile, original)
	_, upErr := h.composeCommand(rollback, before.Version, !bootstrap, up...)
	node, statusErr := h.nodeStatus(rollback)
	if saveErr != nil || upErr != nil || statusErr != nil || node.Version != before.Version || node.DeviceID != before.DeviceID {
		return errors.New("新版健康核对失败，自动回退未能确认，请在宿主机检查原项目")
	}
	return errors.New("新版健康核对失败，已回退到 " + before.Version)
}

var versionAssignment = regexp.MustCompile(`(?m)^[\t ]*(?:export[\t ]+)?SYNCCAT_VERSION[\t ]*=[^\r\n]*`)

func withVersion(original []byte, version string) []byte {
	line := []byte("SYNCCAT_VERSION=" + strings.TrimPrefix(version, "v"))
	if versionAssignment.Match(original) {
		return versionAssignment.ReplaceAll(original, line)
	}
	if len(original) != 0 && original[len(original)-1] != '\n' {
		original = append(original, '\n')
	}
	return append(append(original, line...), '\n')
}

func readPrivateEnv(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errors.New("无法读取现有 Compose 私有配置")
	}
	return os.ReadFile(path)
}

func writePrivateEnv(path string, contents []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("Compose 环境文件必须是普通文件")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".synccat-env-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	owner := info.Sys().(*syscall.Stat_t)
	if err = file.Chown(int(owner.Uid), int(owner.Gid)); err == nil {
		err = file.Chmod(info.Mode().Perm())
	}
	if err == nil {
		_, err = file.Write(contents)
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if err = errors.Join(err, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
