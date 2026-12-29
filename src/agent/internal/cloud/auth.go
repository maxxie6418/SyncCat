package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	driveScope    = "https://www.googleapis.com/auth/drive"
	dropboxScopes = "account_info.read files.metadata.read files.metadata.write files.content.read files.content.write"
)

var (
	errCloudAuth    = errors.New("网盘登录已失效或授权未完成，请核对凭据后重新授权。")
	errCloudOffline = errors.New("无法连接网盘，请检查网络和服务地址后重试。")
	errCloudDenied  = errors.New("当前账号没有所需权限，请检查网盘授权与目录权限。")
	errDriveScope   = errors.New("Google Drive 未授予完整文件访问权限。请重新授权，允许查看和管理所有云端硬盘文件。")
	errDropboxScope = errors.New("Dropbox 应用缺少授权。请在 Permissions 勾选教程中的五项权限，点击 Submit 后重新授权。")
	browserLaunch   = openCloudBrowser
	tokenClient     = &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

// A file operation may wrap an authorization error with details specific
// to that file. Keep only the account-level message on the profile.
func authorizationFailure(err error) error {
	for _, failure := range []error{errCloudAuth, errDriveScope, errDropboxScope} {
		if errors.Is(err, failure) {
			return failure
		}
	}
	return nil
}

type authProvider struct {
	login, token, scope, listen string
}

func oauthProvider(account Account) (authProvider, error) {
	for _, field := range []string{account.ClientID, account.ClientSecret} {
		if strings.TrimSpace(field) == "" || len(field) > 2048 || strings.ContainsAny(field, "\x00\r\n") {
			return authProvider{}, errors.New("请填写有效的应用 ID 和应用密钥。")
		}
	}
	switch account.Kind {
	case "drive":
		return authProvider{"https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token", driveScope, "127.0.0.1:0"}, nil
	case "dropbox":
		return authProvider{"https://www.dropbox.com/oauth2/authorize", "https://api.dropboxapi.com/oauth2/token", dropboxScopes, "127.0.0.1:53682"}, nil
	}
	return authProvider{}, errCloudAuth
}

// Authorize with the user's own desktop client. rclone's shared application
// identity is not an authorization credential for this application.
func authorize(ctx context.Context, account Account) (string, error) {
	p, err := oauthProvider(account)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	listener, err := net.Listen("tcp4", p.listen)
	if err != nil {
		return "", errors.New("无法启动本机授权回调，请结束其他授权后重试。")
	}
	defer listener.Close()
	host := listener.Addr().String()
	redirect := "http://" + host + "/"
	state := rand.Text()
	verifier := base64.RawURLEncoding.EncodeToString(randomPKCEBytes())
	digest := sha256.Sum256([]byte(verifier))
	params := url.Values{
		"client_id": {account.ClientID}, "redirect_uri": {redirect},
		"response_type": {"code"}, "scope": {p.scope}, "state": {state},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])},
	}
	if account.Kind == "drive" {
		params.Set("access_type", "offline")
		params.Set("prompt", "select_account consent")
	} else {
		params.Set("token_access_type", "offline")
	}
	// Ignore browser prefetches, stale callbacks and other local requests.
	// Only a matching, one-use state can complete this session.
	result := make(chan string, 1)
	srv := &http.Server{
		ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			q := r.URL.Query()
			if r.Method != http.MethodGet || r.Host != host || r.URL.Path != "/" || q.Get("state") != state {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			code := q.Get("code")
			if q.Has("error") || len(q["code"]) != 1 || len(code) > 8192 {
				code = ""
			}
			_, _ = io.WriteString(w, "请返回 SyncCat 查看授权结果。可以关闭此页面。")
			_ = http.NewResponseController(w).Flush()
			select {
			case result <- code:
			default:
			}
		}),
	}
	defer srv.Close()
	failed := make(chan struct{})
	go func() {
		_ = srv.Serve(listener)
		close(failed)
	}()
	if browserLaunch(p.login+"?"+params.Encode()) != nil {
		return "", errors.New("无法打开默认浏览器，请检查系统设置后重试。")
	}
	select {
	case code := <-result:
		if code == "" {
			return "", errCloudAuth
		}
		_ = srv.Close()
		return exchangeToken(ctx, account, p, url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
		})
	case <-failed:
		return "", errors.New("本机授权回调已中断，请重试。")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func randomPKCEBytes() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

// Provider responses use expires_in. rclone consumes an absolute UTC expiry.
type oauthToken struct {
	Access  string    `json:"access_token"`
	Type    string    `json:"token_type"`
	Refresh string    `json:"refresh_token"`
	Expiry  time.Time `json:"expiry"`
}

func exchangeToken(ctx context.Context, account Account, p authProvider, form url.Values) (string, error) {
	form.Set("client_id", account.ClientID)
	// Dropbox's desktop PKCE flow uses the verifier in place of a secret.
	if account.Kind == "drive" {
		form.Set("client_secret", account.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.token, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errCloudAuth
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := tokenClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errCloudOffline
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", errors.New("网盘授权服务暂时不可用，请稍后重试。")
	}
	if resp.StatusCode != http.StatusOK {
		return "", errCloudAuth
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	defer clear(data)
	var reply struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Scope   string `json:"scope"`
		Seconds int64  `json:"expires_in"`
	}
	if err != nil || json.Unmarshal(data, &reply) != nil || reply.Access == "" || reply.Seconds <= 0 || reply.Seconds > 365*24*3600 {
		return "", errCloudAuth
	}
	if reply.Scope != "" {
		granted := strings.Fields(reply.Scope)
		for _, scope := range strings.Fields(p.scope) {
			if !slices.Contains(granted, scope) {
				if account.Kind == "dropbox" {
					return "", errDropboxScope
				}
				return "", errDriveScope
			}
		}
	}
	// Only a refresh request may inherit a previous token. Re-authorization
	// can select a different account in the browser.
	if reply.Refresh == "" {
		reply.Refresh = form.Get("refresh_token")
	}
	if reply.Refresh == "" {
		return "", errCloudAuth
	}
	t := oauthToken{reply.Access, "Bearer", reply.Refresh, time.Now().UTC().Add(time.Duration(reply.Seconds) * time.Second)}
	encoded, err := json.Marshal(t)
	if err != nil {
		return "", errCloudAuth
	}
	return string(encoded), nil
}

func refresh(ctx context.Context, account Account) (Account, error) {
	if account.Kind == "webdav" {
		return account, nil
	}
	p, err := oauthProvider(account)
	if err != nil {
		return account, err
	}
	var token oauthToken
	if json.Unmarshal([]byte(account.Token), &token) != nil || token.Refresh == "" {
		return account, errCloudAuth
	}
	if token.Access != "" && time.Until(token.Expiry) > 2*time.Minute {
		return account, nil
	}
	updated, err := exchangeToken(ctx, account, p, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token.Refresh}})
	if err != nil {
		return account, err
	}
	account.Token = updated
	return account, nil
}
