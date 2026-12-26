package webadmin

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"synccat/agent/internal/syncthing"
)

const recoveryName = "sample.txt"
const recoveryCopy = "sample.sync-conflict-20260101-121212-ABCDEFG.txt"

func recoveryFixture(t *testing.T, target, source string) (*Console, *os.Root, recoveryReview) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if target != "" {
		writeSample(t, root, recoveryName, target)
	}
	writeSample(t, root, recoveryCopy, source)
	file, _, err := openRegular(root, recoveryCopy)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	review, err := reviewFiles(root, recoveryName, file)
	if err != nil {
		t.Fatal(err)
	}
	return &Console{State: t.TempDir()}, root, review
}

func writeSample(t *testing.T, root *os.Root, name, content string) {
	t.Helper()
	if content == "" {
		if err := root.Remove(name); err != nil {
			t.Fatal(err)
		}
	} else if err := root.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkSample(t *testing.T, root *os.Root, name, want string) {
	t.Helper()
	got, err := root.ReadFile(name)
	if want == "" && errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || string(got) != want || want == "" {
		t.Fatalf("%s: unexpected file after recovery (%d bytes, %v)", name, len(got), err)
	}
}

func applyRecovery(t *testing.T, c *Console, root *os.Root, review recoveryReview, action string) error {
	return applyRecoveryWithContext(t.Context(), t, c, root, review, action)
}

func applyRecoveryWithContext(ctx context.Context, t *testing.T, c *Console, root *os.Root, review recoveryReview, action string) error {
	t.Helper()
	if action != "restore" {
		return c.resolveReviewedConflict(ctx, root, "space", recoveryCopy, recoveryName, action, review)
	}
	file, _, err := openRegular(root, recoveryCopy)
	if err != nil {
		return err
	}
	defer file.Close()
	return c.restoreFile(ctx, root, "space", recoveryName, file, review)
}

func TestRecoveryStale(t *testing.T) {
	for _, action := range []string{"restore", "original", "conflict"} {
		for _, test := range []struct{ name, before, target, source string }{
			{"changed", "one", "two", "src"},
			{"deleted", "one", "", "src"},
			{"created", "", "two", "src"},
			{"source-changed", "one", "one", "new"},
			{"source-deleted", "one", "one", ""},
		} {
			t.Run(action+"/"+test.name, func(t *testing.T) {
				c, root, review := recoveryFixture(t, test.before, "src")
				writeSample(t, root, recoveryName, test.target)
				writeSample(t, root, recoveryCopy, test.source)
				if err := applyRecovery(t, c, root, review, action); err == nil {
					t.Fatal("stale recovery accepted")
				}
				checkSample(t, root, recoveryName, test.target)
				checkSample(t, root, recoveryCopy, test.source)
			})
		}
	}
}

func TestRecoveryBatchWithSharedOriginal(t *testing.T) {
	// Both copies were reviewed together. Applying the first changes the
	// original, so the second must await a fresh review before any removal.
	c, root, first := recoveryFixture(t, "main", "edit")
	const second = "sample.sync-conflict-20260102-121212-HIJKLMN.txt"
	writeSample(t, root, second, "next")
	reviewSecond := func() recoveryReview {
		t.Helper()
		file, _, err := openRegular(root, second)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		review, err := reviewFiles(root, recoveryName, file)
		if err != nil {
			t.Fatal(err)
		}
		return review
	}
	stale := reviewSecond()
	ctx := t.Context()
	applied, err := c.commitConflict(ctx, root, "space", recoveryCopy, recoveryName, "conflict", first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.commitConflict(ctx, root, "space", second, recoveryName, "original", stale); !errors.Is(err, errChanged) {
		t.Fatalf("second item reused a stale review: %v", err)
	}
	checkSample(t, root, recoveryName, "edit")
	checkSample(t, root, recoveryCopy, "")
	checkSample(t, root, second, "next")
	retried, err := c.commitConflict(ctx, root, "space", second, recoveryName, "original", reviewSecond())
	if err != nil {
		t.Fatal(err)
	}
	checkSample(t, root, recoveryName, "edit")
	checkSample(t, root, second, "")
	archive, err := c.archiveRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	before, after := applied["archives"].([]versionEntry), retried["archives"].([]versionEntry)
	if len(before) != 2 || len(after) != 1 {
		t.Fatal("unexpected per-item archive count")
	}
	checkSample(t, archive, before[0].ID+".data", "edit")
	checkSample(t, archive, before[1].ID+".data", "main")
	checkSample(t, archive, after[0].ID+".data", "next")
}

func TestRecoveryArchivesFirst(t *testing.T) {
	for _, action := range []string{"restore", "original", "conflict"} {
		t.Run(action+"/unavailable", func(t *testing.T) {
			c, root, review := recoveryFixture(t, "one", "src")
			if err := os.WriteFile(filepath.Join(c.State, "web-file-versions"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := applyRecovery(t, c, root, review, action); err == nil {
				t.Fatal("recovery proceeded despite archive failure")
			}
			checkSample(t, root, recoveryName, "one")
			checkSample(t, root, recoveryCopy, "src")
		})
		t.Run(action+"/success", func(t *testing.T) {
			c, root, review := recoveryFixture(t, "one", "src")
			var created []versionEntry
			ctx := context.WithValue(t.Context(), createdArchivesKey{}, &created)
			if err := applyRecoveryWithContext(ctx, t, c, root, review, action); err != nil {
				t.Fatal(err)
			}
			want := map[string][]string{"restore": {"one"}, "original": {"src"}, "conflict": {"one", "src"}}[action]
			checkSample(t, root, recoveryName, map[string]string{"original": "one", "conflict": "src", "restore": "src"}[action])
			checkSample(t, root, recoveryCopy, map[string]string{"restore": "src"}[action])
			archive, err := c.archiveRoot()
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			if len(created) != len(want) {
				t.Fatal("wrong number of archive links")
			}
			for i, link := range created {
				entry, err := readVersion(archive, link.ID, "space")
				if err != nil || entry != link {
					t.Fatal("archive link does not match stored entry")
				}
				checkSample(t, archive, link.ID+".data", want[len(want)-1-i])
			}
			names, err := fs.Glob(archive.FS(), "*.json")
			if err != nil || len(names) != len(want) {
				t.Fatalf("archive count %d, %v", len(names), err)
			}
			var got []string
			for _, name := range names {
				entry, err := readVersion(archive, strings.TrimSuffix(name, ".json"), "space")
				if err != nil || entry.Path != recoveryName {
					t.Fatal("wrong recovery path in archive")
				}
				data, err := archive.ReadFile(entry.ID + ".data")
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, string(data))
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatal("archived data mismatch")
			}
		})
	}
}

func TestRecoveryMissingAndLarge(t *testing.T) {
	for _, action := range []string{"restore", "conflict"} {
		c, root, review := recoveryFixture(t, "", "src")
		if review.Target != missingTarget {
			t.Fatal("missing target was not captured")
		}
		if err := applyRecovery(t, c, root, review, action); err != nil {
			t.Fatal(err)
		}
		checkSample(t, root, recoveryName, "src")
	}
	prefix := strings.Repeat("\x00", maxText+10)
	c, root, review := recoveryFixture(t, prefix+"a", "src")
	writeSample(t, root, recoveryName, prefix+"b")
	if err := applyRecovery(t, c, root, review, "restore"); !errors.Is(err, errChanged) {
		t.Fatalf("did not check full binary file: %v", err)
	}
	review.Target, _ = recoveryTarget(root, recoveryName)
	if err := applyRecovery(t, c, root, review, "restore"); err != nil {
		t.Fatal(err)
	}
	checkSample(t, root, recoveryName, "src")
}

func TestRecoveryRequiresBothVersions(t *testing.T) {
	for _, review := range []recoveryReview{{}, {Source: "x"}, {Target: missingTarget}} {
		w := httptest.NewRecorder()
		if review.required(w) || w.Code != http.StatusPreconditionRequired {
			t.Fatal("accepted incomplete or legacy verification")
		}
	}
	for _, policy := range []syncthing.Versioning{{Type: "simple"}, {FSType: "external"}, {FSPath: "custom"}, {Type: "trashcan"}} {
		if _, _, editable := policyInfo(policy); editable != policy.CanEdit() {
			t.Fatal("version policy visibility disagrees between entry points")
		}
	}
}
