package webadmin

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"

	"synccat/agent/internal/syncthing"
)

// Leave room for base64 and JSON in the desktop sidecar reply.
const maxLocalImage = 4 << 20

type LocalFileRequest struct {
	EventID int64  `json:"eventId"`
	Action  string `json:"action"`
	Space   string `json:"space"`
	Path    string `json:"path"`
	Offset  int    `json:"offset"`
	Query   string `json:"q"`
	Text    string `json:"text"`
	Tag     string `json:"tag"`
	Target  string `json:"target"`
}

type localPreview struct {
	Text  string `json:"text"`
	Tag   string `json:"tag,omitempty"`
	Image []byte `json:"image,omitempty"`
	MIME  string `json:"mime,omitempty"`
}

func (c *Console) localSpacePath(ctx context.Context, space string) (string, error) {
	if c.Manager == nil {
		return "", errPath
	}
	result, err := c.Manager.Action(ctx, syncthing.Request{Action: "space_path", ID: space})
	location, ok := result.(string)
	if err != nil || !ok || !filepath.IsAbs(location) {
		return "", errPath
	}
	return location, nil
}

// LocalFile is called through the desktop's private sidecar. Configure the root
// through the engine before this operation can read or modify a relative path.
func (c *Console) LocalFile(ctx context.Context, req LocalFileRequest) (any, error) {
	if req.Action == "export_status" || req.Action == "export_cancel" {
		return c.exportStatus(req.Tag, req.Action == "export_cancel")
	}
	name, err := relativePath(req.Path, req.Action == "list" || req.Action == "open_directory")
	if err != nil {
		return nil, err
	}
	location, err := c.localSpacePath(ctx, req.Space)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return nil, errPath
	}
	defer root.Close()
	switch req.Action {
	case "availability":
		return c.fileAvailability(ctx, root, req.Space, name, req.EventID)
	case "list":
		return c.directories.list(root, name, req.Query, req.Offset)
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
		if req.Action == "export" {
			// The worker owns the already-authorized descriptor, never a path to reopen.
			return nil, c.startExport(ctx, file, req.Target, req.Tag)
		}
		defer file.Close()
		if req.Action == "open_file" {
			return filepath.Join(location, filepath.FromSlash(name)), nil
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
	text, err := parseEditableText(content)
	if err != nil {
		return localPreview{}, err
	}
	return localPreview{Text: string(text.body), Tag: text.tag}, nil
}
