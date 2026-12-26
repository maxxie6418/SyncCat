package webadmin

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalRecoveryLifecycle(t *testing.T) {
	for _, keep := range []string{"original", "conflict"} {
		t.Run(keep, func(t *testing.T) {
			c, root, want := recoveryFixture(t, "first", "second")
			var err error
			c.Activity, err = OpenDesktopActivity(c.State)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Activity.Close()
			run := func(req LocalRecoveryRequest) any {
				t.Helper()
				if req.Space == "" {
					req.Space = "s1"
				}
				result, err := c.localRecoveryAt(t.Context(), root, req)
				if err != nil {
					t.Fatal(req.Action, err)
				}
				return result
			}
			getReview := func(req LocalRecoveryRequest) recoveryReview {
				record := run(req).(map[string]any)
				if record["sourceSize"] == nil || record["sourceModified"] == nil || record["targetSize"] == nil || record["targetModified"] == nil {
					t.Fatal("missing metadata")
				}
				return recoveryReview{record["source"].(string), record["target"].(string)}
			}
			conflicts := run(LocalRecoveryRequest{Action: "conflicts"}).(map[string]any)["conflicts"].([]conflictEntry)
			if len(conflicts) != 1 || conflicts[0].Path != recoveryCopy || conflicts[0].Original != recoveryName {
				t.Fatal("unexpected conflict list")
			}
			review := getReview(LocalRecoveryRequest{Action: "review", Path: recoveryCopy})
			if review != want {
				t.Fatal("review differs from Web")
			}
			for _, side := range []struct{ name, revision, body string }{{recoveryCopy, review.Source, "second"}, {recoveryName, review.Target, "first"}} {
				data := run(LocalRecoveryRequest{Action: "preview", Path: side.name, Revision: side.revision}).(map[string]string)
				if data["text"] != side.body {
					t.Fatal("preview")
				}
			}
			change := run(LocalRecoveryRequest{Action: "resolve", Path: recoveryCopy, Keep: keep, Review: review}).(map[string]any)
			archives := change["archives"].([]versionEntry)
			if len(archives) == 0 || change["path"] != recoveryName {
				t.Fatal("missing archive")
			}
			checkSample(t, root, recoveryCopy, "")
			checkSample(t, root, recoveryName, map[string]string{"original": "first", "conflict": "second"}[keep])
			var logged int
			if err := c.Activity.db.QueryRow("SELECT COUNT(*) FROM activity WHERE action='conflict' AND space='s1'").Scan(&logged); err != nil || logged != 1 {
				t.Fatal("activity not recorded", err)
			}
			versions := run(LocalRecoveryRequest{Action: "versions"}).(map[string]any)["versions"].([]versionEntry)
			if len(versions) != len(archives) {
				t.Fatal("archive listing")
			}
			if other := run(LocalRecoveryRequest{Action: "versions", Space: "s2"}).(map[string]any)["versions"].([]versionEntry); len(other) != 0 {
				t.Fatal("leaked version")
			}
			id := archives[0].ID
			if _, err := c.localRecoveryAt(t.Context(), root, LocalRecoveryRequest{Action: "review", ID: id, Space: "s2"}); err == nil {
				t.Fatal("wrong space")
			}
			review = getReview(LocalRecoveryRequest{Action: "review", ID: id})
			for _, action := range []string{"preview", "export"} {
				if _, err := c.localRecoveryAt(t.Context(), root, LocalRecoveryRequest{Action: action, ID: id, Space: "s1"}); !errors.Is(err, errChanged) {
					t.Fatal("version request skipped review", action, err)
				}
			}
			data := run(LocalRecoveryRequest{Action: "preview", ID: id, Revision: review.Source}).(map[string]string)
			if data["text"] != "second" {
				t.Fatal("archive preview")
			}
			dst := filepath.Join(t.TempDir(), "archive.txt")
			export := LocalRecoveryRequest{Action: "export", ID: id, Revision: review.Source, Tag: "sample", Destination: dst, Path: "ignored.txt"}
			finish := func() error {
				t.Helper()
				run(export)
				select {
				case <-c.export.done:
				case <-time.After(5 * time.Second):
					t.Fatal("export blocked")
				}
				_, err := c.LocalFile(t.Context(), LocalFileRequest{Action: "export_status", Tag: "sample"})
				return err
			}
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(dst); err != nil || string(raw) != "second" {
				t.Fatal("export mismatch")
			}
			if err := finish(); !errors.Is(err, errExportExists) {
				t.Fatal("overwrite", err)
			}
			export.Revision = want.Target
			export.Destination = dst + ".stale"
			if err := finish(); !errors.Is(err, errExportSource) {
				t.Fatal("stale export", err)
			}
			if _, err := os.Stat(export.Destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("published stale file")
			}
			restore := LocalRecoveryRequest{Action: "restore", ID: id, Review: review, Target: "copy.txt", Space: "s1"}
			run(restore)
			checkSample(t, root, "copy.txt", "second")
			if _, err := c.localRecoveryAt(t.Context(), root, restore); err == nil {
				t.Fatal("overwrote restore copy")
			}
			restore.Target = ""
			writeSample(t, root, recoveryName, "changed")
			if _, err := c.localRecoveryAt(t.Context(), root, restore); !errors.Is(err, errChanged) {
				t.Fatal("stale restore", err)
			}
			checkSample(t, root, recoveryName, "changed")
			restore.Review = getReview(LocalRecoveryRequest{Action: "review", ID: id})
			restored := run(restore).(map[string]any)
			checkSample(t, root, recoveryName, "second")
			if len(restored["archives"].([]versionEntry)) != 1 {
				t.Fatal("previous version not archived")
			}
		})
	}
}

func TestLocalRecoveryCanceledBeforeCommit(t *testing.T) {
	for _, action := range []string{"original", "conflict", "restore"} {
		t.Run(action, func(t *testing.T) {
			c, root, review := recoveryFixture(t, "original", "second")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := applyRecoveryWithContext(ctx, t, c, root, review, action); err == nil {
				t.Fatal("accepted cancelled recovery")
			}
			checkSample(t, root, recoveryName, "original")
			checkSample(t, root, recoveryCopy, "second")
			list, err := c.localRecoveryAt(t.Context(), root, LocalRecoveryRequest{Action: "versions", Space: "space"})
			if err != nil || len(list.(map[string]any)["versions"].([]versionEntry)) != 0 {
				t.Fatal("partial archive published")
			}
		})
	}
}

func TestLocalRecoveryGuards(t *testing.T) {
	c, root, review := recoveryFixture(t, "first", "second")
	if _, err := c.LocalRecovery(t.Context(), LocalRecoveryRequest{Action: "versions", Space: "unknown"}); !errors.Is(err, errPath) {
		t.Fatal("unconfigured space")
	}
	for _, req := range []LocalRecoveryRequest{
		{Action: "review", Path: recoveryName},
		{Action: "preview", Path: recoveryName},
		{Action: "preview", Path: recoveryName, Revision: review.Source},
		{Action: "preview", Path: "../secret", Revision: review.Source},
		{Action: "export", Path: ".syncCat/secret", Revision: review.Source},
		{Action: "resolve", Path: recoveryCopy, Keep: "invalid", Review: review},
		{Action: "resolve", Path: recoveryCopy, Keep: "conflict"},
		{Action: "restore", Target: "../secret", Review: review},
	} {
		if _, err := c.localRecoveryAt(t.Context(), root, req); err == nil {
			t.Fatal("accepted", req.Action)
		}
	}
	checkSample(t, root, recoveryName, "first")
	checkSample(t, root, recoveryCopy, "second")
	for _, sample := range []struct {
		name, body string
		image      bool
	}{
		{"big.txt", strings.Repeat("a", maxText+1), false},
		{"binary.txt", "a\x00b", false},
		{"html.png", "<html><script>", false},
		{"test.png", string([]byte{137, 80, 78, 71, 13, 10, 26, 10}), true},
	} {
		writeSample(t, root, sample.name, sample.body)
		file, _, err := openRegular(root, sample.name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := recoveryPreview(file, sample.name, "")
		file.Close()
		if sample.image && (err != nil || !strings.HasPrefix(got["image"], "data:image/png;base64,")) || !sample.image && err == nil {
			t.Fatal(sample.name, err)
		}
	}
}

func TestLocalRecoveryRejectsLinkedParent(t *testing.T) {
	c, root, review := recoveryFixture(t, "first", "second")
	if err := root.Mkdir("dir", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("dir", "alias"); err != nil {
		t.Skip("platform symlink permission unavailable")
	}
	file, _, err := openRegular(root, recoveryCopy)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	review.Target = missingTarget
	if err := c.restoreFile(t.Context(), root, "s1", "alias/sub/sample.txt", file, review); err == nil {
		t.Fatal("linked parent")
	}
	if _, err := root.Lstat("dir/sub"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created through link")
	}
	if err := c.restoreFile(t.Context(), root, "s1", "dir/sub/sample.txt", file, review); err != nil {
		t.Fatal(err)
	}
	raw, err := root.ReadFile("dir/sub/sample.txt")
	if err != nil || !bytes.Equal(raw, []byte("second")) {
		t.Fatal("missing parent restore")
	}
}
