package webadmin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path"

	"synccat/agent/internal/syncthing"
)

type LocalRecoveryRequest struct {
	Action      string               `json:"action"`
	Space       string               `json:"space"`
	Path        string               `json:"path"`
	ID          string               `json:"id"`
	Revision    string               `json:"revision"`
	Target      string               `json:"target"`
	Keep        string               `json:"keep"`
	Destination string               `json:"destination"`
	Tag         string               `json:"tag"`
	Items       []conflictExportItem `json:"items"`
	Review      recoveryReview       `json:"review"`
}

// LocalRecovery is private desktop IPC. Resolve the space afresh on every
// request, including writes, and never accept a caller-provided source root.
func (c *Console) LocalRecovery(ctx context.Context, req LocalRecoveryRequest) (any, error) {
	if c.Activity != nil && !c.Activity.desktop {
		return nil, errPath
	}
	if req.Action == "poll" {
		return c.recoveryPoll(req.Tag)
	}
	location, err := c.localSpacePath(ctx, req.Space)
	if err != nil {
		return nil, errPath
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return nil, errPath
	}
	if req.Action == "export_conflicts" {
		err := c.startExportJob(ctx, req.Destination, req.Tag, func(worker context.Context) error {
			defer root.Close()
			return exportToPath(worker, req.Destination, func(out io.Writer) error {
				return conflictZIP(worker, root, req.Items, out, nil)
			}, nil)
		})
		if err != nil {
			root.Close()
		}
		return nil, err
	}
	if req.Action != "export" && c.Gate != nil {
		return c.queueRecovery(ctx, root, req)
	}
	defer root.Close()
	return c.localRecoveryAt(ctx, root, req)
}

func (c *Console) localRecoveryAt(ctx context.Context, root *os.Root, req LocalRecoveryRequest) (any, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch req.Action {
	case "versions", "conflicts":
		var engine []versionEntry
		var policy syncthing.Versioning
		var err error
		if req.Action == "versions" && c.Manager != nil {
			unlock, e := c.lockRecoveryEngine(ctx)
			if e != nil {
				return nil, e
			}
			engine, policy, err = c.engineVersions(ctx, req.Space)
			unlock()
		}
		return c.recoveryListing(ctx, root, req.Space, req.Action, engine, policy, true, err != nil)
	case "restore":
		if req.ID == "" {
			return nil, errPath
		}
		return c.commitRestore(ctx, root, req.Space, req.ID, req.Target, req.Review)
	case "resolve":
		name, original, err := conflictPaths(req.Path)
		if err != nil {
			return nil, errPath
		}
		return c.commitConflict(ctx, root, req.Space, name, original, req.Keep, req.Review)
	case "review", "preview", "export":
		if req.Action != "review" && req.Revision == "" {
			return nil, errChanged
		}
	default:
		return nil, errPath
	}

	var file *os.File
	var name, original string
	var err error
	if req.ID != "" {
		var version versionEntry
		file, _, version, err = c.openVersion(ctx, root, req.Space, req.ID)
		name, original = version.Path, version.Path
	} else {
		if req.Action == "review" {
			name, original, err = conflictPaths(req.Path)
		} else {
			name, err = relativePath(req.Path, false)
		}
		if err != nil {
			return nil, errPath
		}
		dir, e := openDirectory(root, path.Dir(name))
		if e != nil {
			return nil, errChanged
		}
		defer dir.Close()
		file, _, err = openRegular(dir, path.Base(name))
	}
	if err != nil {
		return nil, errChanged
	}
	if req.Action == "export" {
		// The worker owns this authorized handle; LocalFile export_status
		// and export_cancel share its existing tag and lifecycle.
		return nil, c.startReviewedExport(ctx, file, req.Destination, req.Tag, req.Revision)
	}
	defer file.Close()
	if req.Action == "review" {
		review, err := reviewFiles(root, original, file)
		if err != nil {
			return nil, errChanged
		}
		info, e := file.Stat()
		if e != nil {
			return nil, errChanged
		}
		record := map[string]any{"source": review.Source, "target": review.Target, "sourceSize": info.Size(), "sourceModified": info.ModTime().UnixMilli()}
		if review.Target != missingTarget {
			dir, e := openDirectory(root, path.Dir(original))
			if e != nil {
				return nil, errChanged
			}
			defer dir.Close()
			target, e := dir.Lstat(path.Base(original))
			if e != nil || !target.Mode().IsRegular() {
				return nil, errChanged
			}
			record["targetSize"], record["targetModified"] = target.Size(), target.ModTime().UnixMilli()
		}
		return record, nil
	}
	return recoveryPreview(file, name, req.Revision)
}

func recoveryPreview(file *os.File, name, revision string) (map[string]string, error) {
	data, err := io.ReadAll(io.LimitReader(file, maxText+1))
	if err != nil {
		return nil, errChanged
	}
	if len(data) > maxText {
		return nil, errors.New("预览上限为 1 MiB，请导出后查看。")
	}
	sum := sha256.Sum256(data)
	if revision != "" && hex.EncodeToString(sum[:]) != revision {
		return nil, errChanged
	}
	switch previewKind(name) {
	case "text":
		text, err := parseEditableText(data)
		if err != nil {
			return nil, err
		}
		return map[string]string{"text": string(text.body)}, nil
	case "image":
		mime := http.DetectContentType(data)
		switch mime {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			return map[string]string{"image": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
		}
	}
	return nil, errors.New("此格式暂不支持预览，请导出后查看。")
}
