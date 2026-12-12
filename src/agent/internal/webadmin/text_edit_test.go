package webadmin

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTextEditingRoundTrip(t *testing.T) {
	for _, tc := range []struct{ name, raw, preview, saved string }{
		{"UTF8", "中文\nnext", "中文\nnext", "中文\nnext!\n"},
		{"BOM", "\ufeffa\nb", "a\nb", "\ufeffa\nb!\n"},
		{"CRLF", "a\r\nb", "a\nb", "a\r\nb!\r\n"},
		{"both", "\ufeff中文\r\nb", "中文\nb", "\ufeff中文\r\nb!\r\n"},
		{"empty", "", "", "!\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, c, web := textFixture(t, tc.raw)
			local, err := readLocalPreview(root, "note.csv")
			tag := fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(tc.raw)))
			if err != nil || local.Text != tc.preview || web.Code != 200 || web.Body.String() != local.Text || local.Tag != tag || web.Header().Get("ETag") != tag {
				t.Fatalf("inconsistent previews: %d, %v", web.Code, err)
			}
			if err := c.replaceFile(t.Context(), root, "s", "note.csv", strings.NewReader(local.Text+"!\n"), tag, false, "edit"); err != nil {
				t.Fatal(err)
			}
			if data, err := root.ReadFile("note.csv"); err != nil || string(data) != tc.saved {
				t.Fatal("lost text formatting")
			}
			archive, err := c.archiveRoot()
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			files, err := fs.Glob(archive.FS(), "*.data")
			if err != nil || len(files) != 1 {
				t.Fatal("archive missing")
			}
			if data, err := archive.ReadFile(files[0]); err != nil || string(data) != tc.raw {
				t.Fatal("raw archive altered")
			}
		})
	}
}
func TestRejectLossyTextEditing(t *testing.T) {
	for _, raw := range []string{"\xd6\xd0\xce\xc4", "\xff\xfeA\x00", "A\x00B\x00", "a\r\nb\n", "a\rb", "\ufeff\ufeffa"} {
		root, c, web := textFixture(t, raw)
		if web.Code != 415 || web.Header().Get("ETag") != "" {
			t.Errorf("lossy preview accepted: %d", web.Code)
		}
		if _, err := readLocalPreview(root, "note.csv"); err == nil {
			t.Error("lossy desktop preview accepted")
		}
		tag := fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(raw)))
		if c.replaceFile(t.Context(), root, "s", "note.csv", strings.NewReader("changed"), tag, false, "edit") == nil {
			t.Error("saved unsupported file with valid tag")
		}
		file, info, err := openRegular(root, "note.csv")
		if err != nil {
			t.Fatal(err)
		}
		out := httptest.NewRecorder()
		serveFile(out, httptest.NewRequest("GET", "/file", nil), file, "note.csv", info)
		file.Close()
		if out.Code != 200 || out.Body.String() != raw {
			t.Error("raw download changed")
		}
	}
}

func TestEditRejectsConcurrentWriteWithOriginalTimestamp(t *testing.T) {
	root, c, web := textFixture(t, "old")
	info, err := root.Stat("note.csv")
	if err != nil {
		t.Fatal(err)
	}
	err = c.replaceFileChecked(t.Context(), root, "s", "note.csv", strings.NewReader("draft"), web.Header().Get("ETag"), false, "edit", func() error {
		if err := root.WriteFile("note.csv", []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		return root.Chtimes("note.csv", info.ModTime(), info.ModTime())
	})
	if !errors.Is(err, errChanged) {
		t.Fatalf("stale edit returned %v", err)
	}
	if got, err := root.ReadFile("note.csv"); err != nil || string(got) != "new" {
		t.Fatal("external update lost")
	}
}

func TestValidateSubmittedText(t *testing.T) {
	root, c, web := textFixture(t, "\ufeffa\r\nb")
	for _, draft := range [][]byte{{0xff}, {0x00}, []byte("\ufeffnew"), bytes.Repeat([]byte("\n"), maxText/2)} {
		if err := c.replaceFile(t.Context(), root, "s", "note.csv", bytes.NewReader(draft), web.Header().Get("ETag"), false, "edit"); err == nil {
			t.Error("saved invalid or oversized text")
		}
	}
}
func textFixture(t *testing.T, raw string) (*os.Root, *Console, *httptest.ResponseRecorder) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if err := root.WriteFile("note.csv", []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	file, info, err := openRegular(root, "note.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out := httptest.NewRecorder()
	serveFile(out, httptest.NewRequest("GET", "/file?view=preview", nil), file, "note.csv", info)
	return root, &Console{State: t.TempDir()}, out
}
