package webadmin

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestInterruptedOperationArchive(t *testing.T) {
	c, root, _ := recoveryFixture(t, "original", "other")
	source, info, e := openRegular(root, recoveryName)
	if e != nil {
		t.Fatal(e)
	}
	defer source.Close()
	if _, e = source.Seek(2, 0); e != nil {
		t.Fatal(e)
	}
	if e = c.archive(t.Context(), "sample", recoveryName, "edit", source, info); e == nil {
		t.Fatal("accepted truncated copy")
	}
	entries, e := os.ReadDir(filepath.Join(c.State, "web-file-versions"))
	if e != nil || len(entries) != 0 {
		t.Fatal("partial archive remains", e)
	}
	checkSample(t, root, recoveryName, "original")
}

func TestRestoreCopy(t *testing.T) {
	c, root, review := recoveryFixture(t, "original", "other")
	source, _, e := openRegular(root, recoveryCopy)
	if e != nil {
		t.Fatal(e)
	}
	defer source.Close()
	review.Target = missingTarget
	restore := func(name string) error {
		source.Seek(0, 0)
		return c.replaceReviewed(t.Context(), root, "sample", name, source, review, "restore", nil)
	}
	if restore(recoveryName) == nil {
		t.Fatal("replaced existing file")
	}
	if restore("missing/copy.txt") == nil {
		t.Fatal("wrote into missing parent")
	}
	if e = restore("copy.txt"); e != nil {
		t.Fatal(e)
	}
	checkSample(t, root, recoveryName, "original")
	checkSample(t, root, "copy.txt", "other")
}

func BenchmarkSmallArchives(b *testing.B) {
	dir := b.TempDir()
	dest := dir
	if path := os.Getenv("SYNCCAT_TEST_ARCHIVE_PARENT"); path != "" {
		var err error
		dest, err = os.MkdirTemp(path, "synccat-archive-bench-")
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { os.RemoveAll(dest) })
	}
	c := &Console{State: dest}
	path := filepath.Join(dir, "source")
	if e := os.WriteFile(path, bytes.Repeat([]byte("a"), 4096), 0600); e != nil {
		b.Fatal(e)
	}
	source, e := os.Open(path)
	if e != nil {
		b.Fatal(e)
	}
	defer source.Close()
	info, e := source.Stat()
	if e != nil {
		b.Fatal(e)
	}
	for b.Loop() {
		source.Seek(0, 0)
		if e = c.archive(b.Context(), "sample", "source", "edit", source, info); e != nil {
			b.Fatal(e)
		}
	}
}
