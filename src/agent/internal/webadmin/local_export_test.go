package webadmin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type exportWriter func([]byte) (int, error)

func (write exportWriter) Write(p []byte) (int, error) { return write(p) }

type changedExportSource struct {
	*os.File
	change func()
}

func (s *changedExportSource) Read(p []byte) (int, error) {
	if s.change == nil {
		return s.File.Read(p)
	}
	n, err := s.File.Read(p[:3])
	s.change()
	s.change = nil
	return n, err
}

func TestLocalExportRejectsChangedSource(t *testing.T) {
	for _, name := range []string{"truncate", "rewrite", "short"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "source.txt")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			source := &changedExportSource{file, func() {
				switch name {
				case "truncate":
					err = os.Truncate(path, 3)
				case "rewrite":
					if err = os.WriteFile(path, []byte("modified"), 0600); err == nil {
						err = os.Chtimes(path, time.Unix(1000, 0), time.Unix(1000, 0))
					}
				case "short":
					_, err = file.Seek(0, io.SeekEnd)
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			out := t.TempDir()
			if err := exportLocalFile(t.Context(), source, filepath.Join(out, "copy.txt")); err == nil {
				t.Error("published an incomplete or inconsistent source")
			}
			if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
				t.Fatal("export left a file")
			}
		})
	}
}

func TestLocalExportWriteFailures(t *testing.T) {
	for name, write := range map[string]exportWriter{
		"short":      func(p []byte) (int, error) { return len(p) - 1, nil },
		"full":       func(p []byte) (int, error) { return 0, errors.New("disk full") },
		"disconnect": func(p []byte) (int, error) { return 0, io.ErrClosedPipe },
	} {
		t.Run(name, func(t *testing.T) {
			if err := copyExport(t.Context(), write, bytes.NewReader([]byte("data"))); !errors.Is(err, errExportWrite) {
				t.Fatalf("write failure ignored: %v", err)
			}
		})
	}
}

func TestLocalExportExclusiveCommit(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "result.txt")
	body := bytes.Repeat([]byte("export\x00"), 65536)
	if err := exportLocalFile(t.Context(), bytes.NewReader(body), target); err != nil {
		t.Fatal(err)
	}
	if err := exportLocalFile(t.Context(), bytes.NewReader(nil), target); !errors.Is(err, errExportExists) {
		t.Fatalf("overwrote existing target: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || sha256.Sum256(data) != sha256.Sum256(body) {
		t.Fatal("export content mismatch")
	}
	racing := filepath.Join(dir, "race.txt")
	source, feed := io.Pipe()
	defer source.Close()
	done := make(chan error, 1)
	go func() { done <- exportLocalFile(t.Context(), source, racing) }()
	if _, err := feed.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(racing, []byte("winner"), 0600); err != nil {
		t.Fatal(err)
	}
	feed.Close()
	if err := <-done; !errors.Is(err, errExportExists) {
		t.Fatalf("late collision ignored: %v", err)
	}
	if data, err := os.ReadFile(racing); err != nil || string(data) != "winner" {
		t.Fatal("late collision changed destination")
	}
	failed := filepath.Join(dir, "interrupted.txt")
	source, feed = io.Pipe()
	defer source.Close()
	go func() { done <- exportLocalFile(t.Context(), source, failed) }()
	if _, err := feed.Write(body[:100]); err != nil {
		t.Fatal(err)
	}
	feed.CloseWithError(io.ErrUnexpectedEOF)
	if err := <-done; !errors.Is(err, errExportWrite) {
		t.Fatalf("interrupted read ignored: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("unexpected export debris: %v, %v", files, err)
	}
}

func TestLocalExportResponsiveWhileBlocked(t *testing.T) {
	var c Console
	source, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	target := filepath.Join(t.TempDir(), "result.txt")
	if err := c.startExport(t.Context(), source, target, "ours"); err != nil {
		t.Fatal(err)
	}
	defer c.CloseExport()
	if _, err := c.LocalFile(t.Context(), LocalFileRequest{Action: "export_cancel", Tag: "other"}); err == nil {
		t.Fatal("accepted cancellation for the wrong job")
	}
	for range 10 {
		if status, err := c.LocalFile(t.Context(), LocalFileRequest{Action: "export_status", Tag: "ours"}); err != nil || status != "running" || !c.Exporting() {
			t.Fatal("export blocked status requests")
		}
	}
	if _, err := c.LocalFile(t.Context(), LocalFileRequest{Action: "export_cancel", Tag: "ours"}); err != nil {
		t.Fatal(err)
	}
	feed.Close()
	select {
	case <-c.export.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not release export")
	}
	if status, err := c.exportStatus("ours", false); err != nil || status != "cancelled" || c.Exporting() {
		t.Fatalf("unexpected final status %s: %v", status, err)
	}
}

func TestActivityExportPublishesOnce(t *testing.T) {
	a, err := OpenDesktopActivity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := Console{Activity: a}
	defer c.CloseExport()
	target := filepath.Join(t.TempDir(), "activity.csv")
	c.logFileAction(t.Context(), "s", "note.md", "edit")
	run := func() error {
		count, err := c.ExportActivity(t.Context(), ActivityQuery{}, target, "activity")
		if err != nil || count != 1 {
			t.Fatalf("export activity: %d, %v", count, err)
		}
		select {
		case <-c.export.done:
		case <-time.After(5 * time.Second):
			t.Fatal("stuck CSV export")
		}
		_, err = c.exportStatus("activity", false)
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil || !bytes.Contains(raw, []byte("note.md")) {
		t.Fatal("missing CSV row")
	}
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, errExportExists) {
		t.Fatalf("expected conflict: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "keep" {
		t.Fatal("overwrote existing CSV")
	}
}

func TestLocalExportCancelNeverPublishesPartialFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "result.txt")
	source, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	defer feed.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- exportLocalFile(ctx, source, target) }()
	if _, err := feed.WriteString("partial"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		files, err := os.ReadDir(dir)
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("export did not start: %v", err)
		}
		if len(files) != 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Error("unfinished file was visible at the final path")
	}
	cancel()
	feed.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("cancel ignored: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("cancelled export left a file")
	}
}
