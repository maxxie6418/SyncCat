package webadmin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Only the desktop command loop touches Console.export. The worker publishes
// its result by closing done, without holding the engine or command gate.
type localExport struct {
	tag      string
	cancel   context.CancelFunc
	done     chan struct{}
	err      error
	finished time.Time
}

func (c *Console) Exporting() bool {
	if c.export == nil {
		return false
	}
	select {
	case <-c.export.done:
		return false
	default:
		return true
	}
}

func (c *Console) startExport(ctx context.Context, file *os.File, target, tag string) error {
	return c.startReviewedExport(ctx, file, target, tag, "")
}

func (c *Console) startReviewedExport(ctx context.Context, file *os.File, target, tag, revision string) error {
	err := c.startExportJob(ctx, target, tag, func(worker context.Context) error {
		defer file.Close()
		return exportLocalRevision(worker, file, target, revision)
	})
	if err != nil {
		file.Close()
	}
	return err
}

func (c *Console) startExportJob(ctx context.Context, target, tag string, write func(context.Context) error) error {
	// Give the caller time to collect its result before reusing the single slot.
	if c.Exporting() || (c.export != nil && time.Since(c.export.finished) < 5*time.Second) {
		return errors.New("已有文件正在导出，请稍后重试。")
	}
	if !filepath.IsAbs(target) || tag == "" || len(tag) > 128 {
		return errors.New("请选择本机导出路径。")
	}
	ctx, cancel := context.WithCancel(ctx)
	job := &localExport{tag: tag, cancel: cancel, done: make(chan struct{})}
	c.export = job
	go func() {
		defer close(job.done)
		defer cancel()
		job.err = write(ctx)
		job.finished = time.Now()
	}()
	return nil
}

func (c *Console) exportStatus(tag string, cancel bool) (string, error) {
	job := c.export
	if job == nil || tag != job.tag {
		return "", errors.New("找不到此导出任务。")
	}
	if cancel {
		job.cancel()
		return "cancelling", nil
	}
	if c.Exporting() {
		return "running", nil
	}
	c.export = nil
	if errors.Is(job.err, context.Canceled) {
		return "cancelled", nil
	}
	return "done", job.err
}

func (c *Console) CloseExport() {
	if !c.Exporting() {
		return
	}
	c.export.cancel()
	// A dismounted drive can stall a kernel write. Leave time for normal engine shutdown.
	select {
	case <-c.export.done:
	case <-time.After(time.Second):
	}
}

var errExportExists = errors.New("导出位置已有同名文件，请选择其他名称。")
var errExportWrite = errors.New("无法完成文件导出，请检查目标磁盘和可用空间。")
var errExportSource = errors.New("源文件已变化或无法完整读取，请刷新后重新导出。")

func exportLocalFile(ctx context.Context, source io.Reader, target string) error {
	return exportLocalRevision(ctx, source, target, "")
}

func exportLocalRevision(ctx context.Context, source io.Reader, target, revision string) error {
	if !filepath.IsAbs(target) {
		return errors.New("请选择本机导出路径。")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Read regular files only up to the size of the authorized handle. A short
	// EOF is not a successful export, even if the source grows back afterwards.
	file, _ := source.(fs.File)
	var before fs.FileInfo
	var limited io.LimitedReader
	if file != nil {
		var err error
		before, err = file.Stat()
		if err != nil {
			return errExportSource
		}
		if before.Mode().IsRegular() {
			limited = io.LimitedReader{R: source, N: before.Size()}
			source = &limited
		}
	}
	// Compare the bytes actually written before publishing. A large
	// reviewed export must not block the desktop command loop to hash.
	sum := sha256.New()
	if revision != "" {
		source = io.TeeReader(source, sum)
	}
	return exportToPath(ctx, target, func(out io.Writer) error {
		return copyExport(ctx, out, source)
	}, func() error {
		if revision != "" && hex.EncodeToString(sum.Sum(nil)) != revision {
			return errExportSource
		}
		if limited.R != nil {
			after, err := file.Stat()
			if err != nil || limited.N != 0 || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
				return errExportSource
			}
		}
		return nil
	})
}

func exportToPath(ctx context.Context, target string, write func(io.Writer) error, verify func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return errExportExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return errExportWrite
	}
	name := filepath.Join(filepath.Dir(target), ".syncthing.synccat-"+randomName()+".tmp")
	output, err := newExportFile(name)
	if err != nil {
		return errExportWrite
	}
	defer os.Remove(name)
	defer output.Close()
	if err := write(output); err != nil {
		return err
	}
	if output.Sync() != nil {
		return errExportWrite
	}
	if verify != nil {
		if err := verify(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if finishExportFile(output) != nil {
		return errExportWrite
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := publishExport(name, target); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errExportExists
		}
		return errExportWrite
	}
	return nil
}

func copyExport(ctx context.Context, dst io.Writer, src io.Reader) error {
	buf := make([]byte, 256<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buf)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n > 0 {
			if written, writeErr := dst.Write(buf[:n]); writeErr != nil || written != n {
				return errExportWrite
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errExportWrite
		}
	}
}
