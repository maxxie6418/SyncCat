package webadmin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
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

func TestNodeUpdateAvailability(t *testing.T) {
	statusFrom := func(socket string) nodeUpdateStatus {
		t.Helper()
		mux := http.NewServeMux()
		(&webAdmin{}).registerNodeUpdate(mux, &Console{UpdateSocket: socket, State: t.TempDir()})
		reply := httptest.NewRecorder()
		mux.ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "/api/console/update", nil))
		var status nodeUpdateStatus
		if reply.Code != http.StatusOK || json.NewDecoder(reply.Body).Decode(&status) != nil {
			t.Fatalf("unexpected updater status response %d", reply.Code)
		}
		return status
	}
	if status := statusFrom(""); status.Supported || status.Available {
		t.Fatalf("unconfigured host reported as available: %+v", status)
	}
	socket := filepath.Join(t.TempDir(), "host.sock")
	if status := statusFrom(socket); !status.Supported || status.Available || !strings.Contains(status.HostError, "未找到更新套接字") || status.CanInstall {
		t.Fatalf("unreachable host reported as available: %+v", status)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("Unix sockets unavailable in this test directory: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "idle"})
	})}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	if status := statusFrom(socket); !status.Supported || !status.Available || status.Phase != "idle" {
		t.Fatalf("reachable host reported as unavailable: %+v", status)
	}
}

func TestNodeUpdateCheckAuth(t *testing.T) {
	root := t.TempDir()
	socket := filepath.Join(root, "host.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skipf("Unix sockets unavailable in this test directory: %v", err)
	}
	var checks, installs atomic.Int32
	var oldHost, credentialInput atomic.Bool
	const stored = "github_pat_test_only"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "idle", CredentialInput: credentialInput.Load()})
	})
	mux.HandleFunc("POST /check", func(w http.ResponseWriter, r *http.Request) {
		if oldHost.Load() {
			http.NotFound(w, r)
			return
		}
		checks.Add(1)
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "available", Version: "v0.7.3"})
	})
	mux.HandleFunc("POST /update", func(w http.ResponseWriter, r *http.Request) {
		if credentialInput.Load() && r.Header.Get("Authorization") != "Bearer "+stored {
			t.Error("installation did not receive the locally saved credential")
		}
		installs.Add(1)
		writeJSON(w, http.StatusOK, nodeUpdateStatus{Phase: "checking"})
	})
	server := &http.Server{Handler: mux}
	defer server.Close()
	go func() { _ = server.Serve(listener) }()

	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	handler, err := New(filepath.Join(root, "auth.json"), root, "", testCode,
		func(context.Context) (Status, error) { return Status{}, nil }, &Console{UpdateSocket: socket, State: root})
	if err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	post := func(path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if session != nil {
			req.AddCookie(session)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Fatalf("POST %s: got %d, want %d: %s", path, reply.Code, want, reply.Body.String())
		}
		return reply
	}
	post("/api/console/update/check", "{}", http.StatusUnauthorized)
	activation := post("/api/auth/activate", `{"code":"`+testCode+`","username":"owner","password":"`+testPassword+`"}`, http.StatusOK)
	session = activation.Result().Cookies()[0]
	status := post("/api/console/update/check", "{}", http.StatusOK)
	if !strings.Contains(status.Body.String(), `"phase":"available"`) || checks.Load() != 1 || installs.Load() != 0 {
		t.Fatalf("check should only discover the new release: %s", status.Body.String())
	}
	post("/api/console/update", "{}", http.StatusUnprocessableEntity)
	oldHost.Store(true)
	post("/api/console/update/check", "{}", http.StatusNotImplemented)
	if installs.Load() != 0 {
		t.Fatal("read-only checks or missing password started an installation")
	}
	post("/api/console/update", `{"password":"`+testPassword+`"}`, http.StatusOK)
	if installs.Load() != 1 {
		t.Fatal("password-confirmed installation did not reach the host")
	}
	if err := saveUpdateToken(filepath.Join(root, "web-update-credential"), stored); err != nil {
		t.Fatal(err)
	}
	post("/api/console/update", `{"password":"`+testPassword+`"}`, http.StatusServiceUnavailable)
	credentialInput.Store(true)
	post("/api/console/update", `{"password":"`+testPassword+`"}`, http.StatusOK)
	if installs.Load() != 2 {
		t.Fatal("only compatible host received the password-confirmed installation")
	}
}

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestNodeUpdateCredentialWithoutHost(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "web.html"), []byte("<title>SyncCat</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	pub, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const version = "v0.7.4"
	const token = "github_pat_saved_test"
	artifact := func(kind string) updatefeed.Artifact {
		return updatefeed.Artifact{Name: updatefeed.PackageName(version, kind), SHA256: strings.Repeat("a", 64), Size: 128}
	}
	docker := artifact("docker")
	payload, err := json.Marshal(updatefeed.Manifest{Version: version, Docker: &docker,
		Packages: map[string]updatefeed.Artifact{"installer": artifact("installer"), "portable": artifact("portable")}})
	if err != nil {
		t.Fatal(err)
	}
	signed, err := json.Marshal(updatefeed.SignedManifest{Payload: payload, Signature: ed25519.Sign(signer, payload)})
	if err != nil {
		t.Fatal(err)
	}
	feed := updatefeed.Client{Version: "0.7.3", PublicKey: base64.StdEncoding.EncodeToString(pub), Transport: releaseTransport(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, string(signed)
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+token {
			status, body = http.StatusNotFound, "{}"
		} else if strings.HasSuffix(r.URL.Path, "/releases") {
			body = `[{"tag_name":"` + version + `","assets":[{"id":1,"name":"synccat-update.json"},{"id":2,"name":"` + docker.Name + `"}]}]`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	handler, err := New(filepath.Join(root, "auth.json"), root, "", testCode,
		func(context.Context) (Status, error) { return Status{}, nil }, &Console{State: root, UpdateFeed: feed})
	if err != nil {
		t.Fatal(err)
	}
	var session *http.Cookie
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if session != nil {
			req.AddCookie(session)
		}
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, req)
		if reply.Code != want || strings.Contains(reply.Body.String(), token) {
			t.Fatalf("%s %s returned %d, expected %d with no credential disclosure", method, path, reply.Code, want)
		}
		return reply
	}
	const credential = "/api/console/update/credential"
	call(http.MethodPost, credential, `{"token":"`+token+`"}`, http.StatusUnauthorized)
	session = call(http.MethodPost, "/api/auth/activate", `{"code":"`+testCode+`","username":"owner","password":"`+testPassword+`"}`, http.StatusOK).Result().Cookies()[0]
	if body := call(http.MethodGet, "/api/console/update", "", http.StatusOK).Body.String(); !strings.Contains(body, `"canCheck":true`) || !strings.Contains(body, `"canInstall":false`) {
		t.Fatal("checking should be available without the host updater")
	}
	call(http.MethodPost, credential, `{"token":"`+token+`"}`, http.StatusOK)
	call(http.MethodPost, credential, `{"token":"github_pat_invalid_test"}`, http.StatusBadGateway)
	if body := call(http.MethodGet, credential, "", http.StatusOK).Body.String(); strings.TrimSpace(body) != `"saved"` {
		t.Fatal("credential status should only report its source")
	}
	if body := call(http.MethodPost, "/api/console/update/check", `{}`, http.StatusOK).Body.String(); !strings.Contains(body, `"phase":"available"`) || !strings.Contains(body, version) {
		t.Fatal("saved credential did not check the signed release")
	}
	call(http.MethodPost, credential+"/clear", `{}`, http.StatusOK)
	call(http.MethodPost, "/api/console/update/check", `{}`, http.StatusBadGateway)
}
