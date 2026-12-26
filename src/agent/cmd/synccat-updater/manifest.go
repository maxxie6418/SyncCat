package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"synccat/agent/internal/updatefeed"
)

const manifestName = updatefeed.ManifestName
const maxPackage = updatefeed.MaxPackage

// Injected by the release build.
var publicKey string
var appVersion = "dev"

func releaseFeed(token string) updatefeed.Client {
	return updatefeed.Client{Version: appVersion, PublicKey: publicKey, Token: token}
}

func verifyManifest(raw []byte, expected string) (updatefeed.Manifest, error) {
	return releaseFeed("").VerifyManifest(raw, expected)
}

var errPackageMismatch = errors.New("更新包大小或 SHA-256 校验失败，请重新下载")

func verifiedCopy(dst io.Writer, src io.Reader, pkg updatefeed.Artifact) error {
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, pkg.Size+1))
	if err != nil {
		return err
	}
	if count != pkg.Size || hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(pkg.SHA256) {
		return errPackageMismatch
	}
	return nil
}

func verifyPackage(folder, version, kind string) (string, error) {
	m, err := openOffline(filepath.Join(folder, manifestName), updatefeed.MaxManifest)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(m, updatefeed.MaxManifest+1))
	m.Close()
	if err != nil {
		return "", errors.New("无法复验本地更新清单")
	}
	data, err := verifyManifest(raw, version)
	if err != nil {
		return "", err
	}
	pkg := data.PackageFor(kind)
	if pkg.Name == "" {
		return "", errors.New("所选版本没有签名更新包")
	}
	file := filepath.Join(folder, pkg.Name)
	input, err := openOffline(file, maxPackage)
	if err != nil {
		return "", err
	}
	defer input.Close()
	return file, verifiedCopy(io.Discard, input, pkg)
}

func measureArtifact(path, name string) (updatefeed.Artifact, error) {
	file, err := os.Open(path)
	if err != nil {
		return updatefeed.Artifact{}, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, updatefeed.MaxPackage+1))
	if err != nil || size == 0 || size > updatefeed.MaxPackage {
		return updatefeed.Artifact{}, errors.New("发布包内容不完整或超过大小限制")
	}
	return updatefeed.Artifact{Name: name, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size}, nil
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
	data := updatefeed.Manifest{Version: version, Packages: make(map[string]updatefeed.Artifact)}
	for _, kind := range []string{"installer", "portable"} {
		name := updatefeed.PackageName(version, kind)
		pkg, err := measureArtifact(filepath.Join(folder, name), name)
		if err != nil {
			return err
		}
		data.Packages[kind] = pkg
	}
	if dockerPath != "" {
		name := updatefeed.PackageName(version, "docker")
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
	envelope, err := json.Marshal(updatefeed.SignedManifest{Payload: raw, Signature: ed25519.Sign(key, raw)})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, manifestName), envelope, 0600)
}
