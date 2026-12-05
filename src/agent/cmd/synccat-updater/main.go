package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/mod/semver"
)

type output struct {
	Version    string `json:"version,omitempty"`
	Downloaded int64  `json:"downloaded,omitempty"`
	Total      int64  `json:"total,omitempty"`
	Error      string `json:"error,omitempty"`
	Ready      bool   `json:"ready,omitempty"`
}

type progressWriter struct {
	report func(output) error
	count  int64
	total  int64
	last   time.Time
}

func (p *progressWriter) Write(chunk []byte) (int, error) {
	p.count += int64(len(chunk))
	if p.count >= p.total || time.Since(p.last) >= 200*time.Millisecond {
		p.last = time.Now()
		if err := p.report(output{Downloaded: p.count, Total: p.total}); err != nil {
			return 0, err
		}
	}
	return len(chunk), nil
}

func download(ctx context.Context, folder, version, kind string, report func(output) error) error {
	metaCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := request(metaCtx, releasesAPI+"/tags/"+version, "application/vnd.github+json")
	if err != nil {
		return err
	}
	var item release
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&item)
	res.Body.Close()
	if err != nil || item.Draft || item.Version != version {
		return errors.New("GitHub 返回的版本与选定更新不匹配")
	}
	data, raw, err := fetchManifest(metaCtx, item)
	if err != nil {
		return err
	}
	pkg := data.packageFor(kind)
	if pkg.Name == "" {
		return errors.New("所选版本没有签名更新包")
	}
	res, err = assetResponse(ctx, item, pkg.Name)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != pkg.Size {
		return errors.New("更新包长度异常，请重新下载")
	}
	progress := &progressWriter{report: report, total: pkg.Size, last: time.Now()}
	if err := report(output{Total: pkg.Size}); err != nil {
		return err
	}
	temp, err := os.CreateTemp(folder, "download-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	err = verifiedCopy(io.MultiWriter(temp, progress), res.Body, pkg)
	closeErr := temp.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err := os.Rename(temp.Name(), filepath.Join(folder, pkg.Name)); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, manifestName), raw, 0600)
}

func keygen(path string) error {
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(base64.StdEncoding.EncodeToString(private.Seed()))
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(key))
	return nil
}

func run(updates *json.Encoder) error {
	if len(os.Args) < 2 {
		return errors.New("缺少更新操作")
	}
	action := os.Args[1]
	if action == "docker-host" {
		return serveDockerHost(os.Args[2:])
	}
	args := flag.NewFlagSet(action, flag.ContinueOnError)
	args.SetOutput(io.Discard)
	folder := args.String("stage", "", "private staging directory")
	kind := args.String("kind", "", "installer or portable")
	version := args.String("version", "", "release tag")
	privateFile := args.String("private-file", "", "new file for the signing seed")
	dockerPath := args.String("docker", "", "Docker release archive to sign")
	executable := args.String("app", "", "current SyncCat executable")
	pid := args.Uint("pid", 0, "desktop process")
	if err := args.Parse(os.Args[2:]); err != nil {
		return err
	}
	if action == "keygen" && *privateFile != "" {
		return keygen(*privateFile)
	}
	if action == "sign" && validVersion(*version) && filepath.IsAbs(*folder) {
		return writeManifest(*folder, *version, *dockerPath)
	}
	if !validVersion("v"+appVersion) || packageName("", *kind) == "" {
		return errors.New("当前更新程序的版本或安装类型无效")
	}
	ctx := context.Background()
	if action == "check" {
		found, err := latestRelease(ctx, *kind, "v"+appVersion)
		if err != nil {
			return err
		}
		return updates.Encode(output{Version: found})
	}
	if action == "check-credential" {
		if os.Getenv("SYNCCAT_UPDATE_GITHUB_TOKEN") == "" {
			return errors.New("请先提供 GitHub 更新令牌")
		}
		found, err := latestRelease(ctx, *kind, "")
		if err != nil {
			return err
		}
		if found == "" {
			return errors.New("没有找到可验证的正式更新包")
		}
		return updates.Encode(output{Version: found})
	}
	if !validVersion(*version) || semver.Compare(*version, "v"+appVersion) <= 0 || !filepath.IsAbs(*folder) {
		return errors.New("更新版本或暂存位置无效")
	}
	switch action {
	case "download":
		return download(ctx, *folder, *version, *kind, func(progress output) error { return updates.Encode(progress) })
	case "apply":
		if *pid == 0 || *pid > 1<<32-1 || !filepath.IsAbs(*executable) {
			return errors.New("无法定位当前桌面程序")
		}
		return apply(*folder, *version, *kind, *executable, uint32(*pid), updates)
	default:
		return errors.New("无效的更新操作")
	}
}

func main() {
	updates := json.NewEncoder(os.Stdout)
	if err := run(updates); err != nil {
		_ = updates.Encode(output{Error: err.Error()})
		os.Exit(1)
	}
}
