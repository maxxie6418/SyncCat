package webadmin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"time"

	"golang.org/x/mod/semver"
	"synccat/agent/internal/updatefeed"
)

const maxOfflineRequest = updatefeed.MaxPackage + updatefeed.MaxManifest + (64 << 10)

// Only the authenticated Web endpoint accepts a password. Forward two
// validated parts to the private Unix socket, never browser headers or paths.
func (a *webAdmin) offlineUpdate(feed updatefeed.Client, host *http.Client, hostStatus func(context.Context) nodeUpdateStatus) http.HandlerFunc {
	gate := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > maxOfflineRequest {
			consoleError(w, http.StatusRequestEntityTooLarge, errors.New("离线更新文件超过大小限制"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxOfflineRequest)
		reader, err := r.MultipartReader()
		if err != nil {
			consoleError(w, http.StatusBadRequest, errors.New("请提交管理员密码、签名清单和 Docker 离线包"))
			return
		}
		pwd, err := updatePart(reader, "password", "")
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		password, err := io.ReadAll(io.LimitReader(pwd, 4097))
		if err != nil || len(password) > 4096 {
			consoleError(w, http.StatusBadRequest, errors.New("管理员密码格式无效"))
			return
		}
		if _, ok := a.verifyPasswordUntil(w, r, string(password)); !ok {
			return
		}
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		default:
			consoleError(w, http.StatusConflict, errors.New("已有离线更新正在上传"))
			return
		}
		status := hostStatus(r.Context())
		if !status.Available || !status.OfflineImport {
			consoleError(w, http.StatusServiceUnavailable, errors.New("请先接入或升级支持离线导入的宿主机更新器"))
			return
		}
		if !updatefeed.ValidVersion("v"+feed.Version) || feed.PublicKey == "" {
			consoleError(w, http.StatusServiceUnavailable, errors.New("当前构建无法校验离线更新"))
			return
		}
		deadline := time.Now().Add(10 * time.Minute)
		ctrl := http.NewResponseController(w)
		_ = ctrl.SetReadDeadline(deadline)
		_ = ctrl.SetWriteDeadline(deadline.Add(5 * time.Second))
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		manifest, err := updatePart(reader, "manifest", updatefeed.ManifestName)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(manifest, updatefeed.MaxManifest+1))
		if err != nil || len(raw) > updatefeed.MaxManifest {
			consoleError(w, http.StatusBadRequest, errors.New("签名清单不完整或超过大小限制"))
			return
		}
		data, err := feed.VerifyLatestManifest(raw)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		if data.Docker == nil || semver.Compare(data.Version, "v"+feed.Version) <= 0 {
			consoleError(w, http.StatusBadRequest, errors.New("请选择高于当前版本的正式 Docker 离线包和对应签名清单"))
			return
		}
		archive, err := updatePart(reader, "package", data.Docker.Name)
		if err != nil {
			consoleError(w, http.StatusBadRequest, err)
			return
		}
		client := *host
		client.Timeout = 0 // the request deadline covers streaming and verification
		result, code, err := forwardOffline(ctx, &client, raw, *data.Docker, archive, func() error {
			if _, err := reader.NextRawPart(); err != io.EOF {
				return errors.New("仅接受一份签名清单和一个 Docker 离线包")
			}
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return errors.New("离线上传不完整或超过大小限制")
			}
			if !a.auth.session(cookie(r)).SignedIn {
				return errSession
			}
			return nil
		})
		if err != nil {
			consoleError(w, code, err)
			return
		}
		result.Supported, result.Available, result.CanCheck, result.CanInstall = true, true, true, true
		writeJSON(w, http.StatusOK, result)
	}
}

func updatePart(reader *multipart.Reader, field, filename string) (*multipart.Part, error) {
	part, err := reader.NextRawPart()
	if err == nil {
		kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err == nil && kind == "form-data" && len(part.Header.Values("Content-Disposition")) == 1 && params["name"] == field && params["filename"] == filename {
			return part, nil
		}
	}
	return nil, errors.New("请按顺序提交管理员密码、签名清单和对应的 Docker 离线包，保留原文件名")
}

// Stream directly into the host's isolated staging area. The last multipart
// boundary commits the upload only after checking length, fields and session.
func forwardOffline(ctx context.Context, client *http.Client, raw []byte, pkg updatefeed.Artifact, archive io.Reader, finish func() error) (nodeUpdateStatus, int, error) {
	input, output := io.Pipe()
	writer := multipart.NewWriter(output)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/offline", input)
	if err != nil {
		return nodeUpdateStatus{}, http.StatusInternalServerError, errors.New("无法构造离线更新请求")
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	type response struct {
		status nodeUpdateStatus
		code   int
	}
	done := make(chan response, 1)
	go func() {
		defer input.Close()
		var result response
		res, err := client.Do(req)
		if err == nil {
			defer res.Body.Close()
			if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&result.status) == nil {
				result.code = res.StatusCode
			}
		}
		done <- result
	}()
	send := func() error {
		p, err := writer.CreateFormFile("manifest", updatefeed.ManifestName)
		if err != nil {
			return err
		}
		if _, err = p.Write(raw); err != nil {
			return err
		}
		p, err = writer.CreateFormFile("package", pkg.Name)
		if err != nil {
			return err
		}
		n, err := io.Copy(p, io.LimitReader(archive, pkg.Size+1))
		if err != nil {
			return err
		}
		if n != pkg.Size {
			return errors.New("Docker 离线包大小与清单不符")
		}
		if err = finish(); err != nil {
			return err
		}
		return writer.Close()
	}
	err = send()
	output.CloseWithError(err)
	reply := <-done
	if errors.Is(err, errSession) {
		return nodeUpdateStatus{}, http.StatusUnauthorized, errSession
	}
	if reply.code >= 400 && reply.code < 600 && reply.status.Error != "" {
		return nodeUpdateStatus{}, reply.code, errors.New(reply.status.Error)
	}
	if err != nil && !errors.Is(err, io.ErrClosedPipe) {
		return nodeUpdateStatus{}, http.StatusBadRequest, errors.New("离线更新文件不完整、大小不符或包含多余字段")
	}
	if reply.code != http.StatusOK || err != nil || !reply.status.OfflineImport {
		return nodeUpdateStatus{}, http.StatusBadGateway, errors.New("宿主机未确认离线更新，请检查更新器状态和上传连接")
	}
	return reply.status, http.StatusOK, nil
}
