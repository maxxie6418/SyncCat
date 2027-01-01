// Package tunnel manages a dedicated Cloudflare connector. Management grants
// live only in a short-lived setup session. The running connector receives
// only its own tunnel token, never an account or DNS credential.
package tunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	Origin          = "http://127.0.0.1:17681"
	CallbackPath    = "/api/sharing/cloudflare/callback"
	DesktopCallback = "http://127.0.0.1:53684" + CallbackPath
	authorizeURL    = "https://dash.cloudflare.com/oauth2/auth"
	tokenURL        = "https://dash.cloudflare.com/oauth2/token"
	baseURL         = "https://api.cloudflare.com/client/v4"
)

var (
	ErrInvalid    = errors.New("请核对固定域名、授权信息和专用隧道配置。")
	ErrAccess     = errors.New("请从原管理员会话重新授权。")
	errStore      = errors.New("无法保存隧道状态，请检查私有目录权限。")
	errAPI        = errors.New("Cloudflare 请求失败，请核对网络、授权范围和已完成项。")
	errDNS        = errors.New("此域名已存在 DNS 记录，未覆盖。请更换子域名。")
	errMissing    = errors.New("未找到指定的 Cloudflare 资源，请核对当前授权。")
	journalNameRE = regexp.MustCompile(`^synccat-[a-f0-9]{24}$`)
	errRoute      = errors.New("该隧道已有其他路由，未修改。请使用专用隧道。")
	labelRE       = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	idRE          = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
	uuidRE        = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)
	clientRE      = regexp.MustCompile(`^[a-zA-Z0-9_.-]{5,160}$`)
)

func noRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
func token() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func validHost(h string) bool {
	labels := strings.Split(h, ".")
	if len(labels) < 2 || len(h) > 253 || net.ParseIP(h) != nil {
		return false
	}
	for _, label := range labels {
		if !labelRE.MatchString(label) {
			return false
		}
	}
	switch labels[len(labels)-1] {
	case "local", "localhost", "invalid", "internal", "home", "test", "example", "onion":
		return false
	}
	return true
}
func loginURL(client, redirect, state, verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return authorizeURL + "?" + url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect}, "state": {state},
		"scope":                 {"zone.read dns.read dns.write argotunnel.read argotunnel.write"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
	}.Encode()
}

type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
}
type cloud struct {
	client *http.Client
	access string
}

func (c *cloud) exchange(ctx context.Context, clientID, redirect, code, verifier string) error {
	data := url.Values{"client_id": {clientID}, "grant_type": {"authorization_code"}, "redirect_uri": {redirect}, "code": {code}, "code_verifier": {verifier}}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(data.Encode()))
	if e != nil {
		return errAPI
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, e := c.client.Do(req)
	if e != nil {
		return errAPI
	}
	defer res.Body.Close()
	var v struct {
		Token string `json:"access_token"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&v) != nil || v.Token == "" {
		return ErrAccess
	}
	c.access = v.Token
	return nil
}

type paging struct {
	Pages int `json:"total_pages"`
	Count int `json:"total_count"`
}

func (c cloud) api(ctx context.Context, method, route string, body, dest any) (paging, error) {
	var pg paging
	if c.access == "" {
		return pg, ErrAccess
	}
	var data io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return pg, errAPI
		}
		data = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, baseURL+route, data)
	if e != nil {
		return pg, errAPI
	}
	req.Header.Set("Authorization", "Bearer "+c.access)
	req.Header.Set("Content-Type", "application/json")
	res, e := c.client.Do(req)
	if e != nil {
		return pg, errAPI
	}
	defer res.Body.Close()
	var v struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Info    paging          `json:"result_info"`
	}
	if res.StatusCode == 404 {
		return pg, errMissing
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return pg, ErrAccess
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v) != nil || !v.Success {
		return pg, errAPI
	}
	if dest != nil && json.Unmarshal(v.Result, dest) != nil {
		return pg, errAPI
	}
	return v.Info, nil
}
func (c cloud) zones(ctx context.Context) ([]Zone, error) {
	var result []Zone
	for i := 1; i <= 100; i++ {
		var rows []Zone
		pg, e := c.api(ctx, "GET", "/zones?status=active&per_page=50&page="+strconv.Itoa(i), nil, &rows)
		if e != nil {
			return nil, e
		}
		for _, z := range rows {
			if idRE.MatchString(z.ID) && idRE.MatchString(z.Account.ID) && validHost(z.Name) {
				result = append(result, z)
			}
		}
		if i >= pg.Pages {
			break
		}
	}
	if len(result) == 0 {
		return nil, errors.New("未找到有权限的有效域名，请检查 Cloudflare 授权。")
	}
	return result, nil
}

type journal struct {
	Account, Zone, Name, Host, ID string
	Requested, Route, DNS         bool
}

func newJournal(z Zone, h string) journal {
	var r [12]byte
	rand.Read(r[:])
	return journal{Account: z.Account.ID, Zone: z.ID, Host: h, Name: "synccat-" + hex.EncodeToString(r[:])}
}

type record struct {
	Name, Content, Type string
	Proxied             bool
}

func (c cloud) checkDNS(ctx context.Context, j journal) (bool, error) {
	var records []record
	pg, e := c.api(ctx, "GET", "/zones/"+j.Zone+"/dns_records?name="+url.QueryEscape(j.Host), nil, &records)
	if e != nil {
		return false, e
	}
	if len(records) == 0 && pg.Count == 0 {
		return false, nil
	}
	if j.ID != "" && len(records) == 1 && pg.Count <= 1 {
		r := records[0]
		if r.Name == j.Host && r.Type == "CNAME" && r.Proxied && strings.TrimSuffix(r.Content, ".") == j.ID+".cfargotunnel.com" {
			return true, nil
		}
	}
	return false, errDNS
}

type ingress struct {
	Host    string `json:"hostname,omitempty"`
	Service string `json:"service"`
	Path    string `json:"path,omitempty"`
}
type connector struct{ ID, Name string }

// Only the random, durably recorded name generated by this setup may be
// resumed. Never take possession of an existing user-named tunnel.
func (c cloud) provision(ctx context.Context, j journal, recordProgress func(journal) error) (string, error) {
	if !idRE.MatchString(j.Account) || !idRE.MatchString(j.Zone) || j.Host != "" && !validHost(j.Host) || !journalNameRE.MatchString(j.Name) || j.ID != "" && !uuidRE.MatchString(j.ID) {
		return "", ErrInvalid
	}
	base := "/accounts/" + j.Account + "/cfd_tunnel"
	if j.Host != "" {
		if _, e := c.checkDNS(ctx, j); e != nil {
			return "", e
		}
	}
	var found []connector
	_, e := c.api(ctx, "GET", base+"?is_deleted=false&name="+url.QueryEscape(j.Name), nil, &found)
	if e != nil {
		return "", e
	}
	var tunnel connector
	switch len(found) {
	case 0:
		if j.ID != "" {
			return "", errRoute
		}
		j.Requested = true
		if e = recordProgress(j); e != nil {
			return "", e
		}
		_, e = c.api(ctx, "POST", base, map[string]string{"name": j.Name, "config_src": "cloudflare"}, &tunnel)
		if e != nil {
			return "", e
		}
	case 1:
		if !j.Requested {
			return "", errRoute
		}
		tunnel = found[0]
	default:
		return "", errRoute
	}
	if !uuidRE.MatchString(tunnel.ID) || tunnel.Name != j.Name || j.ID != "" && tunnel.ID != j.ID {
		return "", errRoute
	}
	j.ID = tunnel.ID
	if e = recordProgress(j); e != nil {
		return "", e
	}
	item := base + "/" + j.ID
	if j.Host == "" {
		var secret string
		if _, e = c.api(ctx, "GET", item+"/token", nil, &secret); e != nil {
			return "", e
		}
		if !validRuntime(secret, j.ID) {
			return "", errAPI
		}
		return secret, nil
	}
	var active struct {
		Config struct {
			Ingress []ingress `json:"ingress"`
		} `json:"config"`
	}
	desired := []ingress{{Host: j.Host, Service: Origin}, {Service: "http_status:404"}}
	// Cloudflare may initialize a blank tunnel with a 404-only catch-all.
	if len(found) > 0 {
		if _, e = c.api(ctx, "GET", item+"/configurations", nil, &active); e != nil && (j.Route || !errors.Is(e, errMissing)) {
			return "", e
		}
	}
	routes := active.Config.Ingress
	if len(routes) == 0 || len(routes) == 1 && routes[0] == desired[1] {
		if j.Route {
			return "", errRoute
		}
		_, e = c.api(ctx, "PUT", item+"/configurations", map[string]any{"config": map[string]any{"ingress": desired}}, nil)
		if e != nil {
			return "", e
		}
	} else if len(routes) != 2 || routes[0] != desired[0] || routes[1] != desired[1] {
		return "", errRoute
	}
	j.Route = true
	if e = recordProgress(j); e != nil {
		return "", e
	}
	exists, e := c.checkDNS(ctx, j)
	if e != nil {
		return "", e
	}
	if !exists {
		_, e = c.api(ctx, "POST", "/zones/"+j.Zone+"/dns_records", map[string]any{"name": j.Host, "type": "CNAME", "content": j.ID + ".cfargotunnel.com", "proxied": true, "ttl": 1}, nil)
		if e != nil {
			return "", e
		}
	}
	j.DNS = true
	if e = recordProgress(j); e != nil {
		return "", e
	}
	var secret string
	if _, e = c.api(ctx, "GET", item+"/token", nil, &secret); e != nil {
		return "", e
	}
	if !validRuntime(secret, j.ID) {
		return "", errAPI
	}
	return secret, nil
}

func validRuntime(raw, id string) bool {
	if len(raw) < 32 || len(raw) > 8192 || strings.ContainsAny(raw, "\r\n\t ") {
		return false
	}
	b, e := base64.StdEncoding.DecodeString(raw)
	var t struct {
		Account string `json:"a"`
		Tunnel  string `json:"t"`
		Secret  []byte `json:"s"`
	}
	return e == nil && json.Unmarshal(b, &t) == nil && idRE.MatchString(t.Account) && uuidRE.MatchString(t.Tunnel) && (id == "" || id == t.Tunnel) && len(t.Secret) >= 16
}

func validateCallback(origin string) string {
	u, e := url.Parse(origin)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return ""
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		return ""
	}
	return fmt.Sprintf("%s://%s%s", u.Scheme, u.Host, CallbackPath)
}

var defaultClient = &http.Client{CheckRedirect: noRedirect, Timeout: 12 * time.Second}
