// Package updatefeed reads and verifies SyncCat releases for both update clients.
package updatefeed

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const ManifestName = "synccat-update.json"
const repo = "maxxie6418/SyncCat"
const MaxPackage = 256 << 20

type Client struct {
	Version, PublicKey, Token string
	Transport                 http.RoundTripper
}

type Artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version  string              `json:"version"`
	Packages map[string]Artifact `json:"packages"`
	Docker   *Artifact           `json:"docker,omitempty"`
}

func (m Manifest) PackageFor(kind string) Artifact {
	if kind == "docker" && m.Docker != nil {
		return *m.Docker
	}
	return m.Packages[kind]
}

type SignedManifest struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func PackageName(version, kind string) string {
	if kind == "docker" {
		return "SyncCat-" + version + "-linux-amd64-docker.tar.gz"
	}
	suffix := map[string]string{"installer": "-setup.exe", "portable": "-portable.zip"}[kind]
	if suffix == "" {
		return ""
	}
	return "SyncCat-" + version + "-windows-x64" + suffix
}

func ValidVersion(version string) bool {
	return version == semver.Canonical(version) && semver.IsValid(version)
}

func (c Client) VerifyManifest(raw []byte, expected string) (Manifest, error) {
	var data Manifest
	var envelope SignedManifest
	key, err := base64.StdEncoding.DecodeString(c.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return data, errors.New("当前构建未配置更新验签公钥")
	}
	if json.Unmarshal(raw, &envelope) != nil || !ed25519.Verify(key, envelope.Payload, envelope.Signature) {
		return data, errors.New("更新清单验签失败")
	}
	if json.Unmarshal(envelope.Payload, &data) != nil || !ValidVersion(data.Version) ||
		data.Version != expected || len(data.Packages) != 2 {
		return data, errors.New("更新清单与所选版本不匹配")
	}
	for _, kind := range []string{"installer", "portable", "docker"} {
		if kind == "docker" && data.Docker == nil {
			continue
		}
		pkg := data.PackageFor(kind)
		digest, err := hex.DecodeString(pkg.SHA256)
		if pkg.Name != PackageName(data.Version, kind) || err != nil || len(digest) != sha256.Size ||
			pkg.Size <= 0 || pkg.Size > MaxPackage {
			return data, errors.New("更新清单中的安装包信息无效")
		}
	}
	return data, nil
}

type githubAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type release struct {
	Version string        `json:"tag_name"`
	Draft   bool          `json:"draft"`
	Assets  []githubAsset `json:"assets"`
}

func (r release) asset(name string) (githubAsset, bool) {
	for _, asset := range r.Assets {
		if asset.Name == name && asset.ID > 0 {
			return asset, true
		}
	}
	return githubAsset{}, false
}

const releasesAPI = "https://api.github.com/repos/" + repo + "/releases"

func githubURL(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Port() == "" &&
		(u.Host == "api.github.com" || u.Host == "github.com" || strings.HasSuffix(u.Host, ".githubusercontent.com"))
}

func (c Client) request(ctx context.Context, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || !githubURL(req.URL) {
		return nil, errors.New("更新地址无效")
	}
	req.Header.Set("User-Agent", "SyncCat/"+c.Version)
	req.Header.Set("Accept", accept)
	if c.Token != "" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	client := http.Client{
		Timeout:   20 * time.Minute,
		Transport: c.Transport,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !githubURL(next.URL) {
				return errors.New("GitHub 更新重定向无效")
			}
			next.Header.Del("Authorization")
			return nil
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 GitHub 更新服务，请检查网络后重试")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusNotFound:
			return nil, errors.New("更新资源不存在或当前账户没有访问权限")
		case http.StatusForbidden, http.StatusTooManyRequests:
			return nil, errors.New("GitHub 暂时限制了请求，请稍后重试")
		default:
			return nil, fmt.Errorf("GitHub 更新请求失败（%d）", res.StatusCode)
		}
	}
	return res, nil
}

func (c Client) assetResponse(ctx context.Context, r release, name string) (*http.Response, error) {
	asset, ok := r.asset(name)
	if !ok {
		return nil, errors.New("该版本缺少更新文件")
	}
	if c.Token != "" {
		return c.request(ctx, fmt.Sprintf("%s/assets/%d", releasesAPI, asset.ID), "application/octet-stream")
	}
	return c.request(ctx, "https://github.com/"+repo+"/releases/download/"+url.PathEscape(r.Version)+"/"+name, "application/octet-stream")
}

func (c Client) fetchManifest(ctx context.Context, r release) (Manifest, []byte, error) {
	res, err := c.assetResponse(ctx, r, ManifestName)
	if err != nil {
		return Manifest{}, nil, err
	}
	defer res.Body.Close()
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit {
		return Manifest{}, nil, errors.New("更新清单下载不完整")
	}
	data, err := c.VerifyManifest(raw, r.Version)
	return data, raw, err
}

func (c Client) Latest(ctx context.Context, kind, current string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := c.request(ctx, releasesAPI+"?per_page=100", "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var releases []release
	if err := json.NewDecoder(io.LimitReader(res.Body, 6<<20)).Decode(&releases); err != nil {
		return "", errors.New("GitHub 返回的发布列表无法读取")
	}
	sort.Slice(releases, func(i, j int) bool { return semver.Compare(releases[i].Version, releases[j].Version) > 0 })
	for _, item := range releases {
		_, signed := item.asset(ManifestName)
		if item.Draft || !signed || !ValidVersion(item.Version) || semver.Compare(item.Version, current) <= 0 {
			continue
		}
		if semver.Prerelease(current) == "" && semver.Prerelease(item.Version) != "" {
			continue
		}
		data, _, err := c.fetchManifest(ctx, item)
		if err != nil {
			return "", err
		}
		pkg := data.PackageFor(kind)
		if kind == "docker" && pkg.Name == "" {
			continue
		}
		if _, ok := item.asset(pkg.Name); !ok {
			return "", errors.New("该版本尚未提供对应的更新包")
		}
		return data.Version, nil
	}
	return "", nil
}

func (c Client) Package(ctx context.Context, version, kind string) (Artifact, []byte, *http.Response, error) {
	metaCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := c.request(metaCtx, releasesAPI+"/tags/"+url.PathEscape(version), "application/vnd.github+json")
	if err != nil {
		return Artifact{}, nil, nil, err
	}
	var item release
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&item)
	res.Body.Close()
	if err != nil || item.Draft || item.Version != version {
		return Artifact{}, nil, nil, errors.New("GitHub 返回的版本与选定更新不匹配")
	}
	data, raw, err := c.fetchManifest(metaCtx, item)
	if err != nil {
		return Artifact{}, nil, nil, err
	}
	pkg := data.PackageFor(kind)
	if pkg.Name == "" {
		return Artifact{}, nil, nil, errors.New("所选版本没有签名更新包")
	}
	res, err = c.assetResponse(ctx, item, pkg.Name)
	return pkg, raw, res, err
}

// ValidToken accepts the same fine-grained GitHub token format as the desktop form.
func ValidToken(token string) bool {
	suffix, ok := strings.CutPrefix(token, "github_pat_")
	if !ok || suffix == "" || len(token) > 2560 {
		return false
	}
	for _, char := range suffix {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_') {
			return false
		}
	}
	return true
}
