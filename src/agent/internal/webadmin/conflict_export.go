package webadmin

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const maxConflictZIPBytes = 1 << 30

type conflictExportItem struct {
	Path   string         `json:"path"`
	Review recoveryReview `json:"review"`
}

var errConflictZIP = errors.New("请先核对同一空间内的 1 到 50 组冲突，导出原件总计不超过 1 GiB。")

// Write only to a private temporary destination. The caller publishes the
// archive only after every included file matches its reviewed revision.
func conflictZIP(ctx context.Context, root *os.Root, items []conflictExportItem, out io.Writer, authorize func() error) error {
	if len(items) == 0 || len(items) > 50 {
		return errConflictZIP
	}
	archive := zip.NewWriter(out)
	type selected struct{ name, revision string }
	seen := map[string]selected{}
	var total int64
	for _, item := range items {
		conflict, original, err := conflictPaths(item.Path)
		if err != nil || item.Review.Source == "" || item.Review.Target == "" || item.Review.Target == missingTarget {
			return errConflictZIP
		}
		if authorize != nil {
			if err := authorize(); err != nil {
				return err
			}
		}
		for i, source := range []selected{{original, item.Review.Target}, {conflict, item.Review.Source}} {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			key := strings.ToLower(source.name)
			if old, ok := seen[key]; ok {
				if i == 0 && old == source {
					continue
				}
				return errConflictZIP
			}
			seen[key] = source
			for part := range strings.SplitSeq(source.name, "/") {
				if strings.TrimRight(part, " .") != part {
					return errPath
				}
			}
			dir, err := openDirectory(root, path.Dir(source.name))
			if err != nil {
				return errChanged
			}
			f, info, err := openRegular(dir, path.Base(source.name))
			dir.Close()
			if err != nil {
				return errChanged
			}
			if info.Size() > maxConflictZIPBytes-total {
				f.Close()
				return errConflictZIP
			}
			total += info.Size()
			entry, err := archive.CreateHeader(&zip.FileHeader{Name: source.name, Method: zip.Store, Modified: info.ModTime()})
			if err != nil {
				f.Close()
				return errExportWrite
			}
			hash := sha256.New()
			err = copyExport(ctx, io.MultiWriter(entry, hash), io.LimitReader(f, info.Size()+1))
			after, statErr := f.Stat()
			f.Close()
			if err != nil {
				return err
			}
			if statErr != nil || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) || hex.EncodeToString(hash.Sum(nil)) != source.revision {
				return errChanged
			}
		}
	}
	if authorize != nil {
		if err := authorize(); err != nil {
			return err
		}
	}
	if archive.Close() != nil {
		return errExportWrite
	}
	return ctx.Err()
}

func (c *Console) exportConflictZIP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Items []conflictExportItem `json:"items"`
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	decoder.DisallowUnknownFields()
	if kind != "application/json" || decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		consoleError(w, http.StatusBadRequest, errConflictZIP)
		return
	}
	var opened *os.Root
	space := r.URL.Query().Get("space")
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) {
		var err error
		opened, err = root.OpenRoot(".")
		if err != nil {
			consoleError(w, http.StatusNotFound, errPath)
		}
	})
	if opened == nil {
		return
	}
	defer opened.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
	// Stage the ZIP outside the space; unlink immediately on Linux so a
	// disconnected browser or an interrupted server leaves no readable copy.
	tmp, err := os.CreateTemp("", "synccat-export-*.zip")
	if err != nil {
		consoleError(w, http.StatusInsufficientStorage, errExportWrite)
		return
	}
	if os.Remove(tmp.Name()) != nil {
		defer os.Remove(tmp.Name())
	}
	defer tmp.Close()
	check := func() error {
		mode, err := c.accessMode(ctx, space)
		if err != nil || mode != "read" && mode != "write" {
			return errPath
		}
		return nil
	}
	if err = conflictZIP(ctx, opened, input.Items, tmp, check); err != nil {
		consoleError(w, http.StatusConflict, err)
		return
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		consoleError(w, http.StatusInsufficientStorage, errExportWrite)
		return
	}
	// Re-resolve the space and verify its identity before releasing the ZIP.
	ok := false
	c.withSpace(w, r, func(_ context.Context, _ string, root *os.Root) {
		first, e1 := opened.Stat(".")
		current, e2 := root.Stat(".")
		ok = e1 == nil && e2 == nil && os.SameFile(first, current)
		if !ok {
			consoleError(w, http.StatusConflict, errChanged)
		}
	})
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="SyncCat-conflicts.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, tmp)
}
