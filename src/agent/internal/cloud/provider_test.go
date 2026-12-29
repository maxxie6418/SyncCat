package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloudToolIntegrity(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "rclone.exe")
	original, digest := rcloneExecutable, ToolSHA256
	defer func() { rcloneExecutable, ToolSHA256 = original, digest }()
	rcloneExecutable = func() (string, error) { return tool, nil }
	if _, err := toolPath(); !errors.Is(err, errCloudTool) {
		t.Fatal("missing tool accepted")
	}
	data := []byte("test image")
	if err := os.WriteFile(tool, data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	ToolSHA256 = hex.EncodeToString(sum[:])
	if _, err := toolPath(); err != nil {
		t.Fatal(err)
	}
	data[0]++
	if err := os.WriteFile(tool, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedCloudTool(); !errors.Is(err, errCloudTool) {
		t.Fatal("changed tool accepted")
	}
}

func TestCloudProgressAndLimits(t *testing.T) {
	var done, size int64
	d := &cloudDiagnostics{progress: func(n, total int64) { done, size = n, total }}
	_, _ = io.WriteString(d, strings.Repeat("ignored", 12000)+"\n"+`{"stats":{"bytes":35,`)
	_, _ = io.WriteString(d, `"totalBytes":42}}`+"\n"+`{"msg":"401 unauthorized PRIVATE-TOKEN"}`+"\n")
	if done != 35 || size != 42 || !errors.Is(d.failure, errCloudAuth) || strings.Contains(d.failure.Error(), "PRIVATE") {
		t.Fatal("bad stats or sensitive error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := &limitedOutput{limit: 2, cancel: cancel}
	if _, err := out.Write([]byte("abc")); !errors.Is(err, errCloudLimit) || ctx.Err() == nil || out.data.Len() != 0 {
		t.Fatal("output limit not enforced")
	}
	t.Setenv("RCLONE_LOG_FILE", "unsafe")
	t.Setenv("RCLONE_CONFIG_CLOUD_TOKEN", "unsafe")
	t.Setenv("RCLONE_NO_CHECK_CERTIFICATE", "true")
	for _, v := range cloudEnvironment() {
		if strings.HasPrefix(strings.ToUpper(v), "RCLONE_") {
			t.Fatal("inherited rclone override")
		}
	}
}

func TestCloudProviderFailures(t *testing.T) {
	// The rclone Drive backend includes the project ID in some messages.
	// Substrings such as 401 must not override a 403 with a known reason.
	const drive = "Failed to create file system for \"cloud:\": couldn't find root directory ID: googleapi: Error 403: project 401404 PRIVATE, "
	for _, test := range []struct {
		message string
		want    error
	}{
		{drive + "accessNotConfigured", errDriveAPI},
		{drive + "SERVICE_DISABLED", errDriveAPI},
		{drive + "insufficientPermissions", errDriveScope},
		{drive + "ACCESS_TOKEN_SCOPE_INSUFFICIENT", errDriveScope},
		{drive + "domainPolicy", errDrivePolicy},
		{drive + "userRateLimitExceeded", errCloudRate},
		{drive + "dailyLimitExceeded", errDriveQuota},
		{drive + "storageQuotaExceeded", errCloudFull},
		{drive + "downloadQuotaExceeded", errDriveDownload},
		{"googleapi: Error 403: PRIVATE, insufficientFilePermissions", errCloudDenied},
		{"googleapi: Error 429: PRIVATE project 401403", errCloudRate},
		{"missing_scope PRIVATE", errDropboxScope},
		{"403 Forbidden PRIVATE", errCloudDenied},
	} {
		d := &cloudDiagnostics{}
		line, err := json.Marshal(map[string]string{"level": "critical", "msg": test.message})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = d.Write(append(line, '\n'))
		if d.failure != test.want || strings.Contains(d.failure.Error(), "PRIVATE") {
			t.Errorf("expected a sanitized %v failure", test.want)
		}
	}
}

func TestCloudWebDAVTransport(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_RCLONE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_RCLONE to a verified rclone binary")
	}
	f, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	oldPath, oldHash, oldEnv := rcloneExecutable, ToolSHA256, cloudEnvironment
	defer func() { rcloneExecutable, ToolSHA256, cloudEnvironment = oldPath, oldHash, oldEnv }()
	ToolSHA256 = hex.EncodeToString(h.Sum(nil))
	rcloneExecutable = func() (string, error) { return binary, nil }
	var leaked, downgraded, verified atomic.Bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	insecure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downgraded.Store(true)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer insecure.Close()
	began := make(chan struct{}, 1)
	svc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		if u == "test" && p == "test-value" {
			verified.Store(true)
		}
		switch strings.Trim(r.URL.Path, "/") {
		case "other":
			http.Redirect(w, r, other.URL+"/", http.StatusFound)
		case "downgrade":
			http.Redirect(w, r, insecure.URL+"/", http.StatusFound)
		case "cancel":
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case began <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer svc.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: svc.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	// Includes five launches and executable checks on cold Windows runners.
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := func(path string) error {
		_, err := run(ctx, Account{Kind: "webdav", URL: svc.URL + path, User: "test", Password: "test-value"}, []string{"lsjson", "cloud:", "--stat"}, 1024, nil)
		return err
	}
	if err := cmd("/"); err == nil || verified.Load() {
		t.Fatal("accepted invalid certificate")
	}
	cloudEnvironment = func() []string { return append(oldEnv(), "RCLONE_CA_CERT="+ca, "NO_PROXY=127.0.0.1") }
	if err := cmd("/"); !errors.Is(err, errCloudAuth) || !verified.Load() {
		t.Fatalf("credential error: %v", err)
	}
	if err := cmd("/other"); err == nil || leaked.Load() {
		t.Fatal("authorization followed cross-origin redirect")
	}
	if err := cmd("/downgrade"); err == nil || downgraded.Load() {
		t.Fatal("accepted cleartext redirect")
	}
	go func() {
		select {
		case <-began:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := cmd("/cancel"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
