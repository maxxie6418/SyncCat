package webadmin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"synccat/agent/internal/updatefeed"
)

func TestNodeUpdateOfflineAuthorizationAndForwarding(t *testing.T) {
	root := t.TempDir()
	// Keep the Unix socket path below Darwin's sockaddr_un limit.
	sockets, err := os.MkdirTemp("", "sc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockets)
	socket := filepath.Join(sockets, "h")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("Unix socket unavailable: %v", err)
	}
	defer listener.Close()
	const version = "v0.8.1"
	const contents = "isolated docker release"
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkg := func(kind string) updatefeed.Artifact {
		return updatefeed.Artifact{Name: updatefeed.PackageName(version, kind), Size: int64(len(contents)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))}
	}
	docker := pkg("docker")
	payload, err := json.Marshal(updatefeed.Manifest{Version: version, Docker: &docker, Packages: map[string]updatefeed.Artifact{"installer": pkg("installer"), "portable": pkg("portable")}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(updatefeed.SignedManifest{Payload: payload, Signature: ed25519.Sign(key, payload)})
	if err != nil {
		t.Fatal(err)
	}
	var legacy atomic.Bool
	var installs, uploads, completed atomic.Int32
	host := http.NewServeMux()
	host.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, nodeUpdateStatus{Phase: "idle", OfflineImport: !legacy.Load(), PinnedUpdate: !legacy.Load()})
	})
	host.HandleFunc("POST /update", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-SyncCat-Version") != version {
			t.Error("lost selected version")
		}
		installs.Add(1)
		writeJSON(w, 200, nodeUpdateStatus{Phase: "checking", PinnedUpdate: true})
	})
	host.HandleFunc("POST /offline", func(w http.ResponseWriter, r *http.Request) {
		uploads.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected credentials")
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		for _, expected := range []struct{ field, name, body string }{{"manifest", updatefeed.ManifestName, string(raw)}, {"package", docker.Name, contents}} {
			part, err := reader.NextRawPart()
			if err != nil {
				http.Error(w, "aborted", 400)
				return
			}
			if part.FormName() != expected.field || part.FileName() != expected.name {
				t.Error("unexpected forwarded fields")
			}
			data, err := io.ReadAll(part)
			if err != nil {
				http.Error(w, "aborted", 400)
				return
			}
			if string(data) != expected.body {
				t.Error("forwarded wrong file")
			}
		}
		if _, err := reader.NextRawPart(); err != io.EOF {
			http.Error(w, "aborted", 400)
			return
		}
		completed.Add(1)
		writeJSON(w, 200, nodeUpdateStatus{Phase: "checking", Version: version, OfflineImport: true, PinnedUpdate: true})
	})
	server := http.Server{Handler: host}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	feed := updatefeed.Client{Version: "0.8.0", PublicKey: base64.StdEncoding.EncodeToString(pub), Transport: releaseTransport(func(*http.Request) (*http.Response, error) {
		t.Error("offline upload contacted GitHub")
		return nil, io.EOF
	})}
	handler, err := New(filepath.Join(root, "auth.json"), root, "", testCode, nil, &Console{State: root, UpdateSocket: socket, UpdateFeed: feed})
	if err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	request := func(path, contentType string, body io.Reader, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/api/"+path, body)
		r.Header.Set("Content-Type", contentType)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), testPassword) {
			t.Fatalf("%s returned %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	upload := func(password string, manifest []byte, name, body string, extra bool, want int) {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		mw.WriteField("password", password)
		m, _ := mw.CreateFormFile("manifest", updatefeed.ManifestName)
		m.Write(manifest)
		p, _ := mw.CreateFormFile("package", name)
		io.WriteString(p, body)
		if extra {
			mw.WriteField("unexpected", "blocked")
		}
		mw.Close()
		request("console/update/offline", mw.FormDataContentType(), &buf, want)
	}
	upload(testPassword, raw, docker.Name, contents, false, 401)
	activated := request("auth/activate", "application/json", strings.NewReader(`{"code":"`+testCode+`","username":"owner","password":"`+testPassword+`"}`), 200)
	session = activated.Result().Cookies()[0]
	upload("incorrect", raw, docker.Name, contents, false, 422)
	legacy.Store(true)
	upload(testPassword, raw, docker.Name, contents, false, 503)
	request("console/update", "application/json", strings.NewReader(`{"password":"`+testPassword+`","version":"`+version+`","requirePinned":true}`), 409)
	legacy.Store(false)
	upload(testPassword, []byte("bad"), docker.Name, contents, false, 400)
	upload(testPassword, raw, "../"+docker.Name, contents, false, 400)
	if uploads.Load() != 0 {
		t.Fatal("invalid upload reached host")
	}
	upload(testPassword, raw, docker.Name, contents, true, 400)
	upload(testPassword, raw, docker.Name, contents[:5], false, 400)
	if completed.Load() != 0 {
		t.Fatal("invalid multipart completed")
	}
	upload(testPassword, raw, docker.Name, contents, false, 200)
	if completed.Load() != 1 {
		t.Fatal("valid multipart not completed")
	}
	for _, v := range []string{"", "v0.8.0", "v0.9.0-beta.1", version} {
		code := 400
		if v == version {
			code = 200
		}
		request("console/update", "application/json", strings.NewReader(`{"password":"`+testPassword+`","version":"`+v+`"}`), code)
	}
	if installs.Load() != 1 {
		t.Fatalf("started %d online installs", installs.Load())
	}
}
