//go:build linux

package main

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"synccat/agent/internal/updatefeed"
)

const (
	maxOfflineUpload = updatefeed.MaxPackage + updatefeed.MaxManifest + (64 << 10)
	offlineTimeout   = 10 * time.Minute
)

// Reserve the same task slot as online installation before reading any files.
// The Web container supplies bytes only. Staging and verification stay on the
// host, outside both the mounted socket directory and the Compose project.
func (h *dockerHost) handleOffline(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxOfflineUpload {
		writeDockerError(w, http.StatusRequestEntityTooLarge, errors.New("Docker 离线更新文件超过大小限制"))
		return
	}
	if _, start := h.beginTask(); !start {
		writeDockerError(w, http.StatusConflict, errors.New("宿主机更新器正在执行任务，请稍后重试"))
		return
	}
	fail := func(code int, err error) {
		h.finishTask(err)
		writeDockerError(w, code, err)
	}

	// The socket normally has a five-second write timeout. Only this endpoint
	// may wait for a large upload before returning its initial status.
	ctrl := http.NewResponseController(w)
	deadline := time.Now().Add(offlineTimeout)
	if err := errors.Join(ctrl.SetReadDeadline(deadline), ctrl.SetWriteDeadline(deadline.Add(5*time.Second))); err != nil {
		fail(http.StatusInternalServerError, errors.New("无法设置离线上传时限"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOfflineUpload)
	node, err := h.nodeStatus(r.Context())
	if err != nil {
		fail(http.StatusServiceUnavailable, err)
		return
	}
	stage, err := os.MkdirTemp("", "synccat-docker-offline-")
	if err != nil {
		fail(http.StatusInsufficientStorage, errors.New("宿主机无法创建离线更新暂存目录"))
		return
	}
	version, err := receiveDockerUpload(r, stage, node.Version)
	if err != nil {
		os.RemoveAll(stage)
		fail(http.StatusBadRequest, err)
		return
	}

	// Only a complete, authenticated upload can outlive the HTTP request.
	h.setStatus("checking", version)
	go func() {
		err := h.upgrade(context.Background(), false, stage, version, updatefeed.Client{})
		os.RemoveAll(stage)
		h.finishTask(err)
	}()
	writeDockerStatus(w, dockerStatus{Phase: "checking", output: output{Version: version}})
}

func receiveDockerUpload(r *http.Request, stage, current string) (string, error) {
	format, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || format != "multipart/form-data" || params["boundary"] == "" {
		return "", errors.New("请上传签名清单和 Docker 离线包")
	}
	reader := multipart.NewReader(r.Body, params["boundary"])
	manifest, name, err := dockerUploadPart(reader, "manifest")
	if err != nil || name != manifestName {
		return "", errors.New("请先上传 synccat-update.json 签名清单")
	}
	raw, err := io.ReadAll(io.LimitReader(manifest, updatefeed.MaxManifest+1))
	if err != nil || len(raw) > updatefeed.MaxManifest {
		return "", errors.New("签名清单不完整或超过大小限制")
	}
	data, err := releaseFeed("").VerifyLatestManifest(raw)
	if err != nil {
		return "", err
	}
	pkg := data.PackageFor("docker")
	archive, name, err := dockerUploadPart(reader, "package")
	if err != nil || name != pkg.Name {
		return "", errors.New("Docker 离线包与签名清单中的文件名不匹配")
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(stage, &stat) != nil || stat.Bsize <= 0 {
		return "", errors.New("无法检查宿主机暂存目录的可用空间")
	}
	if stat.Bavail < uint64((pkg.Size+int64(len(raw)))/int64(stat.Bsize))+2 {
		return "", errors.New("宿主机暂存空间不足，请清理后重试")
	}
	version, err := stageOffline(stage, "docker", current, raw, name, archive)
	if err != nil {
		return "", err
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		return "", errors.New("离线更新只接受一份签名清单和一个完整的 Docker 离线包")
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil || r.Context().Err() != nil {
		return "", errors.New("离线更新上传已中断，请重新上传")
	}
	return version, nil
}

func dockerUploadPart(reader *multipart.Reader, field string) (*multipart.Part, string, error) {
	part, err := reader.NextRawPart()
	if err != nil {
		return nil, "", err
	}
	// FileName strips path components. Validate the original disposition so
	// even an otherwise correct basename cannot be sent as a path.
	kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	name := params["filename"]
	if err != nil || kind != "form-data" || params["name"] != field || name == "" ||
		strings.ContainsAny(name, "/\\") || len(part.Header.Values("Content-Disposition")) != 1 {
		return nil, "", errors.New("离线更新文件字段无效")
	}
	return part, name, nil
}
