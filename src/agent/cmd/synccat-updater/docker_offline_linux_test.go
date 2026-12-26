//go:build linux

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/updatefeed"
)

// Only the test script can be resolved as docker. No running daemon, project
// or registry is needed to exercise the actual host upgrade and rollback.
func isolatedDockerHost(t *testing.T) *dockerHost {
	t.Helper()
	root := t.TempDir()
	private := filepath.Join(root, ".env")
	if err := os.WriteFile(private, []byte("SYNCCAT_VERSION=0.8.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const script = `#!/bin/sh
set -eu
case "$*" in
  *"ctl status")
    . ./.env
    id=self
    if [ "$SYNCCAT_VERSION" != 0.8.0 ] && [ -f changed ]; then id=other; fi
    printf '{"appVersion":"%s","engineState":"ready","deviceId":"%s"}' "$SYNCCAT_VERSION" "$id" ;;
  *"ctl update-ready") echo true ;;
  *"ps --quiet synccat") echo fixture ;;
  "inspect --format "*) echo '[{"Type":"volume","Destination":"/spaces","Name":"files","RW":true}]' ;;
  *"config --format json") echo '{"services":{"synccat":{"volumes":[{"type":"volume","target":"/spaces","source":"files"}]}},"volumes":{"files":{"name":"files"}}}' ;;
  "image load") /bin/cat > "$TMPDIR/loaded" ;;
  "image inspect synccat:v0.8.0"|"image inspect synccat:v0.8.1") ;;
  *"up --detach "*) echo "$SYNCCAT_VERSION" >> "$TMPDIR/applied" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("TMPDIR", root)
	t.Setenv("SYNCCAT_UPDATE_GITHUB_TOKEN", "")
	return &dockerHost{project: "test", envFile: private, compose: []string{filepath.Join(root, "compose.yaml")}}
}

func signedDockerFixture(t *testing.T) (manifest, archive []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	prev := publicKey
	publicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { publicKey = prev })
	t.Setenv("SYNCCAT_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(priv.Seed()))
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tarball := tar.NewWriter(gz)
	if err = tarball.WriteHeader(&tar.Header{Name: "image.tar", Typeflag: tar.TypeReg, Size: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err = tarball.Write([]byte("image")); err != nil {
		t.Fatal(err)
	}
	if tarball.Close() != nil || gz.Close() != nil {
		t.Fatal("could not create test archive")
	}
	const version = "v0.8.1"
	dir := t.TempDir()
	for _, kind := range []string{"installer", "portable", "docker"} {
		if err := os.WriteFile(filepath.Join(dir, updatefeed.PackageName(version, kind)), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeManifest(dir, version, filepath.Join(dir, updatefeed.PackageName(version, "docker"))); err != nil {
		t.Fatal(err)
	}
	manifest, err = os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	return manifest, buf.Bytes()
}

type dockerUploadFile struct {
	field, name string
	data        []byte
}

func dockerUploadRequest(t *testing.T, endpoint string, files ...dockerUploadFile) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for _, file := range files {
		p, err := writer.CreateFormFile(file.field, file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write(file.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequestWithContext(t.Context(), "POST", endpoint, &buf)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", writer.FormDataContentType())
	return r
}

func TestHostRejectsUnverifiedOfflineFiles(t *testing.T) {
	raw, pkg := signedDockerFixture(t)
	manifest := dockerUploadFile{"manifest", manifestName, raw}
	archive := dockerUploadFile{"package", updatefeed.PackageName("v0.8.1", "docker"), pkg}
	for _, tc := range []struct {
		label string
		files []dockerUploadFile
	}{
		{"missing", []dockerUploadFile{manifest}},
		{"order", []dockerUploadFile{archive, manifest}},
		{"extra", []dockerUploadFile{manifest, archive, archive}},
		{"traversal", []dockerUploadFile{manifest, {"package", "../" + archive.name, pkg}}},
		{"path", []dockerUploadFile{{"manifest", "/tmp/" + manifestName, raw}, archive}},
		{"invalid signature", []dockerUploadFile{{"manifest", manifestName, []byte("{}")}, archive}},
		{"wrong platform", []dockerUploadFile{manifest, {"package", updatefeed.PackageName("v0.8.1", "portable"), pkg}}},
		{"manifest too large", []dockerUploadFile{{"manifest", manifestName, make([]byte, updatefeed.MaxManifest+1)}, archive}},
		{"short", []dockerUploadFile{manifest, {"package", archive.name, pkg[1:]}}},
		{"extra byte", []dockerUploadFile{manifest, {"package", archive.name, append(bytes.Clone(pkg), 0)}}},
		{"corrupt", []dockerUploadFile{manifest, {"package", archive.name, make([]byte, len(pkg))}}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			r := dockerUploadRequest(t, "http://localhost/offline", tc.files...)
			if _, err := receiveDockerUpload(r, t.TempDir(), "v0.8.0"); err == nil {
				t.Fatal("accepted invalid upload")
			}
		})
	}
	for _, current := range []string{"v0.8.1", "v0.9.0"} {
		r := dockerUploadRequest(t, "http://localhost/offline", manifest, archive)
		if _, err := receiveDockerUpload(r, t.TempDir(), current); err == nil {
			t.Fatalf("accepted replay on %s", current)
		}
	}
}

func waitDockerTask(t *testing.T, h *dockerHost) dockerStatus {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		h.mu.Lock()
		busy, status := h.busy, h.status
		h.mu.Unlock()
		if !busy {
			return status
		}
	}
	t.Fatal("host task did not finish")
	return dockerStatus{}
}

func TestHostOfflineInstallAndRollback(t *testing.T) {
	raw, pkg := signedDockerFixture(t)
	for _, rollback := range []bool{false, true} {
		t.Run(fmt.Sprintf("rollback-%t", rollback), func(t *testing.T) {
			h := isolatedDockerHost(t)
			root := filepath.Dir(h.envFile)
			if rollback {
				if err := os.WriteFile(filepath.Join(root, "changed"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(http.HandlerFunc(h.handleOffline))
			defer server.Close()
			send := func(data []byte, want int) dockerStatus {
				t.Helper()
				r := dockerUploadRequest(t, server.URL+"/offline", dockerUploadFile{"manifest", manifestName, raw},
					dockerUploadFile{"package", updatefeed.PackageName("v0.8.1", "docker"), data})
				res, err := server.Client().Do(r)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				var result dockerStatus
				if json.NewDecoder(res.Body).Decode(&result) != nil || res.StatusCode != want || !result.OfflineImport || !result.PinnedUpdate {
					t.Fatalf("unexpected response %d %+v", res.StatusCode, result)
				}
				return result
			}
			h.beginTask()
			send(pkg, http.StatusConflict)
			h.finishTask(nil)
			send(pkg[1:], http.StatusBadRequest)
			if _, err := os.Stat(filepath.Join(root, "loaded")); !os.IsNotExist(err) {
				t.Fatal("loaded image before validation")
			}
			started := send(pkg, http.StatusOK)
			status := waitDockerTask(t, h)
			if started.Phase != "checking" || started.Version != "v0.8.1" {
				t.Fatalf("invalid accepted task %+v", started)
			}
			wantVersion, wantActions := "0.8.1", "0.8.1\n"
			if rollback {
				wantVersion, wantActions = "0.8.0", "0.8.1\n0.8.0\n"
				if status.Phase != "idle" || !strings.Contains(status.Error, "已回退") {
					t.Fatalf("missing rollback %+v", status)
				}
			} else if status.Phase != "complete" || status.Version != "v0.8.1" {
				t.Fatalf("failed to apply validated image %+v", status)
			}
			for name, want := range map[string]string{".env": "SYNCCAT_VERSION=" + wantVersion + "\n", "loaded": "image", "applied": wantActions} {
				if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
					t.Fatalf("%s: got %q, want %q, err %v", name, got, want, err)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(root, "synccat-docker-offline-*")); len(left) != 0 {
				t.Fatal("host kept a staged upload")
			}
		})
	}
}

type hostTransport func(*http.Request) (*http.Response, error)

func (f hostTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostUpdatePinsSelectedVersion(t *testing.T) {
	raw, pkg := signedDockerFixture(t)
	h := isolatedDockerHost(t)
	for _, value := range []string{"", "v0.8.1-rc.1", "../v0.8.1"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/update", nil)
		r.Header.Set("X-SyncCat-Version", value)
		h.handleUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid pin accepted %q", value)
		}
	}
	var requests []string
	feed := h.releaseFeed()
	feed.Transport = hostTransport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path)
		const prefix = "/maxxie6418/SyncCat/releases/download/v0.8.1/"
		var data []byte
		switch r.URL.Path {
		case prefix + manifestName:
			data = raw
		case prefix + updatefeed.PackageName("v0.8.1", "docker"):
			data = pkg
		default:
			return nil, fmt.Errorf("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
	})
	if err := h.upgrade(t.Context(), false, "", "v0.8.0", feed); err == nil || len(requests) != 0 {
		t.Fatal("attempted download of existing version")
	}
	if err := h.upgrade(t.Context(), false, "", "v0.8.1-rc.1", feed); err == nil || len(requests) != 0 {
		t.Fatal("attempted pre-release download from a stable node")
	}
	if err := h.upgrade(t.Context(), false, "", "v0.8.1", feed); err != nil || len(requests) != 2 {
		t.Fatalf("did not use pinned release: %v %v", requests, err)
	}
}

func TestHostLocalBootstrapRejectsPrerelease(t *testing.T) {
	h := isolatedDockerHost(t)
	if err := os.WriteFile(h.envFile, []byte("SYNCCAT_VERSION=0.7.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// An empty stage ensures that any attempt to load the archive, even
	// without installing it, yields a different error.
	err := h.upgrade(t.Context(), true, t.TempDir(), "v0.8.1-rc.1", h.releaseFeed())
	if err == nil || !strings.Contains(err.Error(), "正式发布版本") {
		t.Fatalf("expected stable channel check before archive lookup, got %v", err)
	}
}
