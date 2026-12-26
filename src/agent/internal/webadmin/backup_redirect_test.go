//go:build darwin || linux

package webadmin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Only synthetic passwords and loopback URLs. Exercise the real Restic ->
// rclone child chain instead of testing a separately configured HTTP client.
func TestBackupWebDAVRedirectIsolation(t *testing.T) {
	restic, rclone := os.Getenv("SYNCCAT_TEST_RESTIC"), os.Getenv("SYNCCAT_TEST_RCLONE")
	if restic == "" || rclone == "" {
		t.Skip("requires both Restic and rclone")
	}
	bin := t.TempDir()
	if err := os.Symlink(rclone, filepath.Join(bin, "rclone")); err != nil {
		t.Fatal(err)
	}
	b := Backups{restic: restic, rclone: rclone, file: filepath.Join(t.TempDir(), "plans.json"), secrets: t.TempDir()}
	secret := backupSecret{Password: rand.Text(), WebDAVUser: "temporary", WebDAVPassword: rand.Text()}
	raw, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.secrets, "test.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"https", "http"} {
		t.Run(scheme, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var forwarded, reached, authenticated atomic.Bool
			sink := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Store(true)
				if r.Header.Get("Authorization") != "" {
					forwarded.Store(true)
				}
				w.WriteHeader(http.StatusUnauthorized)
			})
			var destination *httptest.Server
			if scheme == "https" {
				destination = httptest.NewTLSServer(sink)
			} else {
				destination = httptest.NewServer(sink)
			}
			defer destination.Close()
			origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				u, p, ok := r.BasicAuth()
				if !ok || u != secret.WebDAVUser || p != secret.WebDAVPassword {
					w.Header().Set("WWW-Authenticate", "Basic")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				authenticated.Store(true)
				http.Redirect(w, r, destination.URL+"/", http.StatusFound)
			}))
			defer origin.Close()
			cert := filepath.Join(t.TempDir(), "cert.pem")
			if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: origin.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			repo, env, err := b.repository(ctx, backupTask{Backend: "webdav", Credential: "test", Target: origin.URL}, false)
			if err != nil {
				t.Fatal(err)
			}
			env[0] = "PATH=" + bin + ":/usr/bin:/bin"
			env = append(env, "RCLONE_CA_CERT="+cert, "RCLONE_LOW_LEVEL_RETRIES=1", "RCLONE_RETRIES=1")
			if b.run(ctx, repo, env, nil, "cat", "config") == nil || ctx.Err() != nil || !authenticated.Load() {
				t.Fatal("expected authenticated source request and a failed repository read")
			}
			t.Logf("synthetic loopback: destination contacted=%t, authorization forwarded=%t", reached.Load(), forwarded.Load())
			if forwarded.Load() || scheme == "http" && reached.Load() {
				t.Fatal("backup credential or request left its allowed HTTPS origin")
			}
		})
	}
}

func TestBackupWebDAVVersionGuard(t *testing.T) {
	b := Backups{rclone: filepath.Join(t.TempDir(), "rclone"), file: filepath.Join(t.TempDir(), "plans.json"), secrets: t.TempDir()}
	secret := backupSecret{Password: rand.Text(), WebDAVUser: "test", WebDAVPassword: rand.Text()}
	data, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.secrets, "test.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	task := backupTask{Backend: "webdav", Credential: "test", Target: "https://127.0.0.1:1"}
	for _, version := range []string{"rclone v1.60.1", "rclone v1.76.10", "rclone v1.76.1-dev", "rclone v1.76.1"} {
		script := "#!/bin/sh\n" + `test "$#" = 1 && test "$1" = version || exit 1
test -z "$RESTIC_PASSWORD$RCLONE_HEADER$RCLONE_CONFIG_SYNCCAT_USER$RCLONE_CONFIG_SYNCCAT_PASS" || exit 1
` + "echo '" + version + "'\n"
		if err := os.WriteFile(b.rclone, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		repo, env, err := b.repository(t.Context(), task, false)
		if version != "rclone v1.76.1" {
			if err != errWebDAVTool || repo != "" || env != nil {
				t.Fatal("unknown tool permitted")
			}
		} else if err != nil || repo != "rclone:synccat:restic" || len(env) == 0 {
			t.Fatal("tool check received credentials or rejected pinned build")
		}
	}
}
