package cloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Injected from the verified Windows release manifest. Unpackaged builds
// deliberately have no fallback to a binary on the user's PATH.
var ToolSHA256 string

var (
	errCloudTool     = errors.New("网盘组件缺失或校验失败，请重新安装完整的 SyncCat。")
	errCloudNotFound = errors.New("未找到网盘文件或目录，请刷新后重试。")
	errCloudFull     = errors.New("存储空间不足，请检查本机或网盘剩余容量。")
	errCloudRate     = errors.New("网盘请求过于频繁，请稍后重试。")
	errDriveAPI      = errors.New("Google Drive API 尚未启用或未生效。请在 Client ID 所属项目中启用该 API，等待几分钟后重试。")
	errDrivePolicy   = errors.New("组织策略限制了 Google Drive 应用访问，请联系 Google Workspace 管理员。")
	errDriveQuota    = errors.New("Google Drive API 请求配额已用尽。请检查项目配额或等待配额恢复后重试。")
	errDriveDownload = errors.New("该 Google Drive 文件已达到下载限额，请稍后重试。")
	errCloudLimit    = errors.New("网盘返回的内容过大，请缩小范围或下载后查看。")
	errCloudCommand  = errors.New("网盘操作未完成，请刷新后核对目标再重试。")
	rcloneExecutable = func() (string, error) {
		exe, err := os.Executable()
		if err != nil || runtime.GOOS != "windows" {
			return "", errCloudTool
		}
		return filepath.Join(filepath.Dir(exe), "rclone.exe"), nil
	}
)

func verifiedCloudTool() (*os.File, error) {
	path, err := rcloneExecutable()
	if err != nil || !filepath.IsAbs(path) || len(ToolSHA256) != sha256.Size*2 {
		return nil, errCloudTool
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errCloudTool
	}
	f, err := openCloudTool(path)
	if err != nil {
		return nil, errCloudTool
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), ToolSHA256) {
		f.Close()
		return nil, errCloudTool
	}
	return f, nil
}

// The UI polls availability frequently. This cache is informational only.
// Every launch below performs its own independent SHA-256 comparison.
var cloudAvailability struct {
	sync.Mutex
	file   os.FileInfo
	digest string
}

func toolPath() (string, error) {
	path, err := rcloneExecutable()
	if err != nil {
		return "", errCloudTool
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", errCloudTool
	}
	cloudAvailability.Lock()
	defer cloudAvailability.Unlock()
	if prev := cloudAvailability.file; prev != nil && ToolSHA256 == cloudAvailability.digest &&
		os.SameFile(prev, info) && prev.Size() == info.Size() && prev.ModTime().Equal(info.ModTime()) {
		return path, nil
	}
	f, err := verifiedCloudTool()
	if err != nil {
		return "", err
	}
	defer f.Close()
	cloudAvailability.file, cloudAvailability.digest = info, ToolSHA256
	return f.Name(), nil
}

// Do not inherit RCLONE_*, application credentials, proxy commands or
// user-defined logging/remote-control options from the parent environment.
var cloudEnvironment = func() []string {
	var env []string
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "LOCALAPPDATA", "APPDATA", "USERPROFILE", "HOME", "HTTPS_PROXY", "NO_PROXY"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func remoteEnvironment(account Account) ([]string, error) {
	const prefix = "RCLONE_CONFIG_CLOUD_"
	env := cloudEnvironment()
	env = append(env, prefix+"TYPE="+account.Kind)
	switch account.Kind {
	case "webdav":
		u, err := url.Parse(account.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("请填写不含账号或查询参数的 HTTPS WebDAV 目录地址。")
		}
		if account.User == "" || account.Password == "" || strings.ContainsAny(account.User+account.Password, "\r\n\x00") {
			return nil, errors.New("请填写有效的 WebDAV 用户名和密码。")
		}
		// v1.76.1 strips user headers when a redirect changes the host
		// or port. WebDAV's own BasicAuth would follow redirects to a
		// different port on the same host. This env exists only in the
		// one child handling a single, validated WebDAV remote.
		if strings.Contains(account.User, ":") {
			return nil, errCloudAuth
		}
		header := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(account.User+":"+account.Password))
		return append(env, prefix+"VENDOR=other", prefix+"URL="+u.String(), "RCLONE_HEADER="+header), nil
	case "drive", "dropbox":
		if _, err := oauthProvider(account); err != nil {
			return nil, err
		}
		var token oauthToken
		if json.Unmarshal([]byte(account.Token), &token) != nil || token.Access == "" || token.Refresh == "" {
			return nil, errCloudAuth
		}
		env = append(env, prefix+"CLIENT_ID="+account.ClientID, prefix+"CLIENT_SECRET="+account.ClientSecret, prefix+"TOKEN="+account.Token)
		if account.Kind == "drive" {
			// Do not silently convert a native document to an Office file
			// or follow shortcuts when enumerating a selected directory.
			env = append(env, prefix+"SCOPE=drive", prefix+"SKIP_GDOCS=true", prefix+"SKIP_SHORTCUTS=true")
		}
		return env, nil
	}
	return nil, errCloudAuth
}

// args are assembled by the cloud service, never parsed from a UI string.
func run(ctx context.Context, account Account, args []string, outputLimit int64, progress func(int64, int64)) ([]byte, error) {
	if len(args) == 0 {
		return nil, errCloudCommand
	}
	timeout := 2 * time.Minute
	switch args[0] {
	case "lsjson", "about", "cat", "mkdir", "deletefile", "rmdir":
	case "copyto", "moveto", "copy", "move", "purge":
		timeout = 24 * time.Hour
	default:
		return nil, errCloudCommand
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	f, err := verifiedCloudTool()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	env, err := remoteEnvironment(account)
	if err != nil {
		return nil, err
	}
	return cloudCommand(ctx, f.Name(), env, args, outputLimit, progress)
}

type limitedOutput struct {
	data     bytes.Buffer
	limit    int64
	cancel   context.CancelFunc
	exceeded bool
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	if int64(w.data.Len())+int64(len(p)) > w.limit {
		w.exceeded = true
		w.cancel()
		return 0, errCloudLimit
	}
	return w.data.Write(p)
}

func cloudCommand(ctx context.Context, tool string, env, args []string, limit int64, progress func(int64, int64)) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// An empty config means in-memory only, including long-running token
	// refreshes. Never read or modify a user's existing rclone configuration.
	flags := []string{"--config=", "--ask-password=false", "--use-json-log", "--log-level=NOTICE",
		"--retries=1", "--low-level-retries=2", "--contimeout=15s", "--timeout=90s"}
	if progress != nil {
		flags = append(flags, "--stats=1s", "--stats-log-level=ERROR")
	} else {
		flags = append(flags, "--stats=0")
	}
	cmd := exec.CommandContext(ctx, tool, append(flags, args...)...)
	hideCloudWindow(cmd)
	cmd.Env = env
	cmd.Dir = filepath.Dir(tool)

	cmd.WaitDelay = 3 * time.Second
	out := &limitedOutput{limit: limit, cancel: cancel}
	logs := &cloudDiagnostics{progress: progress}
	cmd.Stdout, cmd.Stderr = out, logs
	err := cmd.Run()
	if out.exceeded {
		return nil, errCloudLimit
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if logs.failure != nil {
			return nil, logs.failure
		}
		if cmd.ProcessState == nil {
			return nil, errCloudTool
		}
		switch cmd.ProcessState.ExitCode() {
		case 3, 4:
			return nil, errCloudNotFound
		case 5:
			return nil, errCloudOffline
		}
		return nil, errCloudCommand
	}
	return out.data.Bytes(), nil
}

// Stream bounded, structured progress. Provider messages can contain paths,
// URLs and tokens. Never return, print or persist those messages.
type cloudDiagnostics struct {
	line     []byte
	skip     bool
	failure  error
	progress func(int64, int64)
}

func (d *cloudDiagnostics) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) != 0 {
		line, tail, complete := bytes.Cut(p, []byte{'\n'})
		p = tail
		if len(d.line)+len(line) > 64<<10 {
			d.skip = true
		}
		if !d.skip {
			d.line = append(d.line, line...)
		}
		if complete {
			if !d.skip {
				d.consume()
			}
			d.line, d.skip = d.line[:0], false
		}
	}
	return n, nil
}

func (d *cloudDiagnostics) consume() {
	var event struct {
		Msg   string
		Stats *struct{ Bytes, TotalBytes int64 }
	}
	if json.Unmarshal(d.line, &event) != nil {
		return
	}
	if event.Stats != nil {
		if d.progress != nil {
			d.progress(event.Stats.Bytes, event.Stats.TotalBytes)
		}
		return
	}
	if d.failure != nil {
		return
	}
	msg := strings.ToLower(event.Msg)
	// A single Google 403 covers configuration, quota, account and file
	// errors. Check its reason before looking for bare HTTP codes, which
	// may occur in the project number or the URL inside the message.
	if _, detail, ok := strings.Cut(msg, "googleapi: error 403:"); ok {
		d.failure = driveForbidden(detail)
		return
	}
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(msg, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("missing_scope"):
		d.failure = errDropboxScope
	case has("googleapi: error 429:", "rate limit", "ratelimitexceeded"):
		d.failure = errCloudRate
	case has("401", "invalid_grant", "unauthorized", "expired_access_token", "invalid_access_token", "invalid credentials", "invalid_client", "token has been expired"):
		d.failure = errCloudAuth
	case has("quotaexceeded", "507 insufficient", "no space left", "storagequotaexceeded", "insufficient_space"):
		d.failure = errCloudFull
	case has("403", "forbidden", "permission denied", "access denied", "insufficientpermissions"):
		d.failure = errCloudDenied
	case has("404", "not found", "not_found"):
		d.failure = errCloudNotFound
	case has("certificate", "x509:"):
		d.failure = errors.New("网盘证书验证失败，请检查 HTTPS 地址和证书。")
	case has("429"):
		d.failure = errCloudRate
	case has("timeout", "connection", "dial tcp", "no such host", "network", "eof", "502 bad gateway", "503 service unavailable", "504 gateway timeout"):
		d.failure = errCloudOffline
	}
}

func driveForbidden(detail string) error {
	switch {
	case strings.Contains(detail, "accessnotconfigured"), strings.Contains(detail, "service_disabled"), strings.Contains(detail, "google drive api has not been used"):
		return errDriveAPI
	case strings.Contains(detail, "insufficientpermissions"), strings.Contains(detail, "access_token_scope_insufficient"), strings.Contains(detail, "insufficient authentication scopes"):
		return errDriveScope
	case strings.Contains(detail, "domainpolicy"):
		return errDrivePolicy
	case strings.Contains(detail, "storagequotaexceeded"):
		return errCloudFull
	case strings.Contains(detail, "downloadquotaexceeded"):
		return errDriveDownload
	case strings.Contains(detail, "ratelimitexceeded"), strings.Contains(detail, "rate limit"):
		return errCloudRate
	case strings.Contains(detail, "dailylimitexceeded"), strings.Contains(detail, "quotaexceeded"):
		return errDriveQuota
	default:
		return errCloudDenied
	}
}
