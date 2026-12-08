package webadmin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"synccat/agent/internal/syncthing"
)

// Leave room for base64 and JSON in the desktop sidecar reply.
const maxLocalImage = 4 << 20

type LocalFileRequest struct {
	Action string `json:"action"`
	Space  string `json:"space"`
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Query  string `json:"q"`
	Text   string `json:"text"`
	Tag    string `json:"tag"`
	Target string `json:"target"`
}

type localPreview struct {
	Text  string `json:"text"`
	Tag   string `json:"tag,omitempty"`
	Image []byte `json:"image,omitempty"`
	MIME  string `json:"mime,omitempty"`
}

// LocalFile is called through the desktop's private sidecar. Configure the root
// through the engine before this operation can read or modify a relative path.
func (c *Console) LocalFile(ctx context.Context, req LocalFileRequest) (any, error) {
	name, err := relativePath(req.Path, req.Action == "list" || req.Action == "open_directory")
	if err != nil {
		return nil, err
	}
	result, err := c.Manager.Action(ctx, syncthing.Request{Action: "space_path", ID: req.Space})
	location, ok := result.(string)
	if err != nil || !ok || !filepath.IsAbs(location) {
		return nil, errPath
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return nil, errPath
	}
	defer root.Close()
	switch req.Action {
	case "list":
		return listDirectory(root, name, req.Query, req.Offset)
	case "open_directory":
		dir, err := openDirectory(root, name)
		if err != nil {
			return nil, errPath
		}
		defer dir.Close()
		return filepath.Join(location, filepath.FromSlash(name)), nil
	case "info", "open_file", "export":
		dir, err := openDirectory(root, path.Dir(name))
		if err != nil {
			return nil, errPath
		}
		defer dir.Close()
		file, info, err := openRegular(dir, path.Base(name))
		if err != nil {
			return nil, errPath
		}
		defer file.Close()
		if req.Action == "open_file" {
			return filepath.Join(location, filepath.FromSlash(name)), nil
		}
		if req.Action == "export" {
			return nil, exportLocalFile(ctx, file, req.Target)
		}
		return c.describeFile(ctx, req.Space, name, file, info), nil
	case "preview":
		return readLocalPreview(root, name)
	case "save":
		if req.Tag == "" || previewKind(name) != "text" || len(req.Text) > maxText {
			return nil, errors.New("编辑文本前请读取文件版本，文本上限为 1 MiB。")
		}
		err := c.replaceFile(ctx, root, req.Space, name, strings.NewReader(req.Text), req.Tag, false, "edit")
		if errors.Is(err, errChanged) {
			return map[string]bool{"changed": true}, nil
		}
		if err != nil {
			return nil, err
		}
		c.logFileAction(ctx, req.Space, name, "edit")
		return map[string]bool{"changed": false}, nil
	default:
		return nil, errors.New("不支持的文件操作。")
	}
}

func exportLocalFile(ctx context.Context, file *os.File, target string) error {
	if !filepath.IsAbs(target) || ctx.Err() != nil {
		return errors.New("请选择本机导出路径。")
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("导出位置已有同名文件，请选择其他名称。")
		}
		return errors.New("无法在所选目录创建导出文件。")
	}
	_, copyErr := io.Copy(output, file)
	closeErr := output.Close()
	if errors.Join(copyErr, closeErr) != nil {
		_ = os.Remove(target)
		return errors.New("无法完成文件导出。")
	}
	return nil
}

func readLocalPreview(root *os.Root, name string) (localPreview, error) {
	kind := previewKind(name)
	if kind == "" {
		return localPreview{}, errors.New("此格式暂不支持页内预览。")
	}
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return localPreview{}, errPath
	}
	defer dir.Close()
	file, info, err := openRegular(dir, path.Base(name))
	if err != nil {
		return localPreview{}, errPath
	}
	defer file.Close()
	limit := int64(maxText)
	if kind == "image" {
		limit = maxLocalImage
	}
	if info.Size() > limit {
		return localPreview{}, errors.New("文件超过预览大小上限，可在本机目录打开。")
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(content)) > limit {
		return localPreview{}, errChanged
	}
	if kind == "image" {
		return localPreview{Image: content, MIME: mime.TypeByExtension(strings.ToLower(path.Ext(name)))}, nil
	}
	if !utf8.Valid(content) {
		return localPreview{}, errors.New("此文本编码暂不支持页内编辑，请从本机目录打开。")
	}
	return localPreview{Text: string(content), Tag: fmt.Sprintf("\"%x\"", sha256.Sum256(content))}, nil
}
