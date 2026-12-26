package webadmin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"time"
)

// A missing target is an explicit create-only condition. An omitted condition
// from an older page must never be inferred from the current filesystem.
const missingTarget = "missing"

type recoveryReview struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

func (review recoveryReview) required(w http.ResponseWriter) bool {
	if review.Source == "" || review.Target == "" {
		consoleError(w, http.StatusPreconditionRequired, errors.New("缺少文件版本，请刷新页面后重新核对。"))
		return false
	}
	return true
}

// Recovery also handles binary files and files larger than the editor limit.
// Always rewind the file for subsequent preview, archiving or replacement.
func recoveryTag(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	_, err := file.Seek(0, io.SeekStart)
	return hex.EncodeToString(hash.Sum(nil)), err
}

func recoveryTarget(root *os.Root, name string) (string, error) {
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return missingTarget, nil
	}
	dir, err := openDirectory(root, path.Dir(name))
	if err != nil {
		return "", err
	}
	defer dir.Close()
	file, _, err := openRegular(dir, path.Base(name))
	if err != nil {
		return "", err
	}
	defer file.Close()
	return recoveryTag(file)
}

func reviewFiles(root *os.Root, original string, source *os.File) (recoveryReview, error) {
	target, err := recoveryTarget(root, original)
	if err != nil {
		return recoveryReview{}, err
	}
	tag, err := recoveryTag(source)
	return recoveryReview{Source: tag, Target: target}, err
}

// Hash only the selected pair, never the entire version or conflict list.
func (c *Console) reviewRecovery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var source *os.File
	var authorized *os.Root
	var original string
	c.withSpace(w, r, func(ctx context.Context, space string, root *os.Root) {
		var err error
		switch q.Get("review") {
		case "restore":
			var version versionEntry
			source, _, version, err = c.openVersion(ctx, root, space, q.Get("id"))
			original = version.Path
		case "conflict":
			var name string
			name, original, err = conflictPaths(q.Get("path"))
			if err != nil {
				consoleError(w, http.StatusBadRequest, errPath)
				return
			}
			dir, openErr := openDirectory(root, path.Dir(name))
			if openErr != nil {
				consoleError(w, http.StatusConflict, errChanged)
				return
			}
			defer dir.Close()
			source, _, err = openRegular(dir, path.Base(name))
		default:
			consoleError(w, http.StatusBadRequest, errPath)
			return
		}
		if err != nil {
			consoleError(w, http.StatusConflict, errChanged)
			return
		}
		authorized, err = root.OpenRoot(".")
		if err != nil {
			source.Close()
			consoleError(w, http.StatusConflict, errChanged)
		}
	})
	if authorized == nil {
		return
	}
	defer authorized.Close()
	defer source.Close()
	// Reading large files must not monopolize the engine's command gate.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
	review, err := reviewFiles(authorized, original, source)
	if err != nil {
		consoleError(w, http.StatusConflict, errChanged)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

func (c *Console) replaceReviewed(ctx context.Context, root *os.Root, space, name string, source *os.File, review recoveryReview, reason string, checkCopy func() error) error {
	// Check the exact bytes staged, even if the source changed during the copy.
	hash := sha256.New()
	return c.replaceFileChecked(ctx, root, space, name, io.TeeReader(recoveryReader{ctx, source}, hash), review.Target, review.Target == missingTarget, reason, func() error {
		if hex.EncodeToString(hash.Sum(nil)) != review.Source {
			return errChanged
		}
		if checkCopy != nil {
			if err := checkCopy(); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}
