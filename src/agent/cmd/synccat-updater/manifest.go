package main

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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const manifestName = "synccat-update.json"
const repo = "maxxie6418/SyncCat"
const maxPackage = 256 << 20

// Set at build time. Clients never receive the signing key.
var publicKey string
var appVersion = "dev"

type artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type manifest struct {
	Version  string              `json:"version"`
	Packages map[string]artifact `json:"packages"`
	Docker   *artifact           `json:"docker,omitempty"`
}

func (m manifest) packageFor(kind string) artifact {
	if kind == "docker" && m.Docker != nil {
		return *m.Docker
	}
	return m.Packages[kind]
}

type signedManifest struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func packageName(version, kind string) string {
	if kind == "docker" {
		return "SyncCat-" + version + "-linux-amd64-docker.tar.gz"
	}
	suffix := map[string]string{"installer": "-setup.exe", "portable": "-portable.zip"}[kind]
	if suffix == "" {
		return ""
	}
	return "SyncCat-" + version + "-windows-x64" + suffix
}

func validVersion(version string) bool {
	return version == semver.Canonical(version) && semver.IsValid(version)
}

func verifyManifest(raw []byte, expected string) (manifest, error) {
	var data manifest
	var envelope signedManifest
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return data, errors.New("当前构建未配置更新验签公钥")
	}
	if json.Unmarshal(raw, &envelope) != nil || !ed25519.Verify(key, envelope.Payload, envelope.Signature) {
		return data, errors.New("更新清单验签失败")
	}
	if json.Unmarshal(envelope.Payload, &data) != nil || !validVersion(data.Version) ||
		data.Version != expected || len(data.Packages) != 2 {
		return data, errors.New("更新清单与所选版本不匹配")
	}
	for _, kind := range []string{"installer", "portable", "docker"} {
		if kind == "docker" && data.Docker == nil {
			continue
		}
		pkg := data.packageFor(kind)
		digest, err := hex.DecodeString(pkg.SHA256)
		if pkg.Name != packageName(data.Version, kind) || err != nil || len(digest) != sha256.Size ||
			pkg.Size <= 0 || pkg.Size > maxPackage {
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

func request(ctx context.Context, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || !githubURL(req.URL) {
		return nil, errors.New("更新地址无效")
	}
	req.Header.Set("User-Agent", "SyncCat/"+appVersion)
	req.Header.Set("Accept", accept)
	if token := os.Getenv("SYNCCAT_UPDATE_GITHUB_TOKEN"); token != "" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := http.Client{
		Timeout: 20 * time.Minute,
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
		case http.StatusNotFound:
			return nil, errors.New("更新资源不存在或当前账户没有访问权限")
		case http.StatusForbidden, http.StatusTooManyRequests:
			return nil, errors.New("GitHub 暂时限制了请求，请稍后重试")
		default:
			return nil, fmt.Errorf("GitHub 更新请求失败（%d）", res.StatusCode)
		}
	}
	return res, nil
}

func assetResponse(ctx context.Context, r release, name string) (*http.Response, error) {
	asset, ok := r.asset(name)
	if !ok {
		return nil, errors.New("该版本缺少更新文件")
	}
	if os.Getenv("SYNCCAT_UPDATE_GITHUB_TOKEN") != "" {
		return request(ctx, fmt.Sprintf("%s/assets/%d", releasesAPI, asset.ID), "application/octet-stream")
	}
	return request(ctx, "https://github.com/"+repo+"/releases/download/"+url.PathEscape(r.Version)+"/"+name, "application/octet-stream")
}

func fetchManifest(ctx context.Context, r release) (manifest, []byte, error) {
	res, err := assetResponse(ctx, r, manifestName)
	if err != nil {
		return manifest{}, nil, err
	}
	defer res.Body.Close()
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit {
		return manifest{}, nil, errors.New("更新清单下载不完整")
	}
	data, err := verifyManifest(raw, r.Version)
	return data, raw, err
}

func latestRelease(ctx context.Context, kind, current string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := request(ctx, releasesAPI+"?per_page=100", "application/vnd.github+json")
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
		_, signed := item.asset(manifestName)
		if item.Draft || !signed || !validVersion(item.Version) || semver.Compare(item.Version, current) <= 0 {
			continue
		}
		if semver.Prerelease(current) == "" && semver.Prerelease(item.Version) != "" {
			continue
		}
		data, _, err := fetchManifest(ctx, item)
		if err != nil {
			return "", err
		}
		pkg := data.packageFor(kind)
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

func verifiedCopy(dst io.Writer, src io.Reader, pkg artifact) error {
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, pkg.Size+1))
	if err != nil {
		return err
	}
	if count != pkg.Size || hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(pkg.SHA256) {
		return errors.New("更新包校验失败，请重新下载")
	}
	return nil
}

func verifyPackage(folder, version, kind string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(folder, manifestName))
	if err != nil {
		return "", err
	}
	data, err := verifyManifest(raw, version)
	if err != nil {
		return "", err
	}
	pkg := data.packageFor(kind)
	if pkg.Name == "" {
		return "", errors.New("所选版本没有签名更新包")
	}
	file := filepath.Join(folder, pkg.Name)
	input, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer input.Close()
	return file, verifiedCopy(io.Discard, input, pkg)
}

func measureArtifact(path, name string) (artifact, error) {
	file, err := os.Open(path)
	if err != nil {
		return artifact{}, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, maxPackage+1))
	if err != nil || size == 0 || size > maxPackage {
		return artifact{}, errors.New("发布包内容不完整或超过大小限制")
	}
	return artifact{Name: name, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size}, nil
}

func writeManifest(folder, version, dockerPath string) error {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("SYNCCAT_UPDATE_SIGNING_KEY")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("未配置有效的 GitHub 更新签名密钥")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != publicKey {
		return errors.New("发布密钥与客户端固定的更新公钥不匹配")
	}
	data := manifest{Version: version, Packages: make(map[string]artifact)}
	for _, kind := range []string{"installer", "portable"} {
		name := packageName(version, kind)
		pkg, err := measureArtifact(filepath.Join(folder, name), name)
		if err != nil {
			return err
		}
		data.Packages[kind] = pkg
	}
	if dockerPath != "" {
		name := packageName(version, "docker")
		if filepath.Base(dockerPath) != name {
			return errors.New("Docker 发布包名称与版本不匹配")
		}
		pkg, err := measureArtifact(dockerPath, name)
		if err != nil {
			return err
		}
		data.Docker = &pkg
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	envelope, err := json.Marshal(signedManifest{Payload: raw, Signature: ed25519.Sign(key, raw)})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, manifestName), envelope, 0600)
}
