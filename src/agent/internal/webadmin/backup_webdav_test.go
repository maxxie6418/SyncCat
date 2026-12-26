//go:build darwin || linux

package webadmin

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"io/fs"
	"maps"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Run with SYNCCAT_TEST_RESTIC and SYNCCAT_TEST_RCLONE pointing to verified
// binaries. Never take a server address or credentials from the environment.
func TestBackupWebDAVRestore(t *testing.T) {
	restic, rclone := os.Getenv("SYNCCAT_TEST_RESTIC"), os.Getenv("SYNCCAT_TEST_RCLONE")
	if restic == "" || rclone == "" {
		t.Skip("requires both Restic and rclone")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(t.TempDir())
	bin, server, ordinary := t.TempDir(), t.TempDir(), t.TempDir()
	must(os.Symlink(restic, filepath.Join(bin, "restic")))
	must(os.Symlink(rclone, filepath.Join(bin, "rclone")))
	must(os.WriteFile(filepath.Join(ordinary, "keep.txt"), []byte("ordinary cloud sample"), 0600))
	secret := backupSecret{Password: rand.Text(), WebDAVUser: "test", WebDAVPassword: rand.Text()}
	endpoint := backupTestWebDAV(t, ctx, bin, server, secret)
	// Restic launches its own rclone. Add only our verified tool and the
	// ephemeral server certificate inside this test child process.
	wrapper := filepath.Join(bin, "run-restic")
	must(os.WriteFile(wrapper, []byte("#!/bin/sh\n"+`dir=$(dirname "$0")
export RCLONE_CA_CERT="$dir/cert.pem" PATH="$dir:$PATH"
exec "$dir/restic" "$@"
`), 0700))
	b := &Backups{restic: wrapper, rclone: rclone, volume: t.TempDir(), file: filepath.Join(t.TempDir(), "plans.json"), secrets: t.TempDir()}
	writeSecret := func() {
		raw, err := json.Marshal(secret)
		must(err)
		must(os.WriteFile(filepath.Join(b.secrets, "test.json"), raw, 0600))
	}
	writeSecret()
	task := backupTask{Name: "WebDAV", Space: "sample", Backend: "webdav", Target: endpoint, Credential: "test", EveryHours: 24, Keep: 2, Enabled: true}
	must(b.validate(task))
	task, err := b.save(task)
	must(err)
	if _, err = b.preflight(ctx, task); err == nil {
		t.Fatal("uninitialized remote reported readable")
	}
	if entries, err := os.ReadDir(server); err != nil || len(entries) != 0 {
		t.Fatal("preflight modified remote")
	}
	repo, env, err := b.repository(ctx, task, true)
	must(err)
	must(os.MkdirAll("source/资料", 0700))
	must(os.WriteFile("source/资料/a.txt", []byte("old"), 0600))
	must(os.WriteFile("source/removed.dat", []byte{0, 1, 2, 3, 4}, 0600))
	root, err := os.OpenRoot("source")
	must(err)
	defer root.Close()
	manifest := func(dir string) map[string][32]byte {
		t.Helper()
		files := map[string][32]byte{}
		must(fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(filepath.Join(dir, p))
			if err == nil {
				files[p] = sha256.Sum256(data)
			}
			return err
		}))
		return files
	}
	original, untouched := manifest("source"), manifest(ordinary)
	must(b.backupRoot(ctx, repo, env, task, root))
	items, err := b.snapshots(ctx, repo, env, task)
	if err != nil || len(items) != 1 {
		t.Fatalf("first snapshot count %d: %v", len(items), err)
	}
	first := items[0].ID
	if status, err := b.preflight(ctx, task); err != nil || status != "readable" {
		t.Fatalf("initialized preflight %q: %v", status, err)
	}
	must(os.WriteFile("source/资料/a.txt", []byte("updated"), 0600))
	must(os.Remove("source/removed.dat"))
	must(os.WriteFile("source/new.txt", []byte("new"), 0600))
	current := manifest("source")
	must(b.backupRoot(ctx, repo, env, task, root))
	items, err = b.snapshots(ctx, repo, env, task)
	if err != nil || len(items) != 2 || items[0].ID == items[1].ID {
		t.Fatalf("incremental snapshot count %d: %v", len(items), err)
	}
	must(b.run(ctx, repo, env, nil, "check"))
	for _, item := range items {
		must(b.verifySnapshot(ctx, repo, env, task, item.ID))
		want := current
		if item.ID == first {
			want = original
		}
		dir, err := b.restore(ctx, repo, env, task, item.ID)
		must(err)
		if !strings.HasPrefix(dir, "restore-") || !maps.Equal(manifest(filepath.Join(b.volume, dir, "source")), want) {
			t.Fatal("isolated restore differs from source manifest")
		}
		t.Logf("snapshot %.8s verified, hashes match for %d restored files", item.ID, len(want))
	}
	secret.WebDAVPassword = rand.Text()
	writeSecret()
	if _, err = b.preflight(ctx, task); err == nil || !strings.Contains(err.Error(), "凭据") {
		t.Fatal("invalid WebDAV credential not reported")
	}
	if !maps.Equal(manifest("source"), current) || !maps.Equal(manifest(ordinary), untouched) {
		t.Fatal("source or ordinary cloud data changed")
	}
	t.Logf("credential rejection and isolation verified, first file SHA256 %x", original["资料/a.txt"])
}

func backupTestWebDAV(t *testing.T, ctx context.Context, bin, root string, secret backupSecret) string {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := x509.Certificate{SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, kind string, data []byte) string {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "rclone"), "serve", "webdav", root, "--config=", "--addr=127.0.0.1:0",
		"--cert", write("cert.pem", "CERTIFICATE", der), "--key", write("key.pem", "PRIVATE KEY", raw))
	cmd.Env = []string{"HOME=" + bin, "RCLONE_USER=" + secret.WebDAVUser, "RCLONE_PASS=" + secret.WebDAVPassword}
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address := regexp.MustCompile(`https://127\.0\.0\.1:[0-9]+/`)
	lines := bufio.NewScanner(pipe)
	for lines.Scan() {
		if url := address.FindString(lines.Text()); url != "" {
			go io.Copy(io.Discard, pipe)
			return url
		}
	}
	t.Fatal("could not start isolated TLS WebDAV server")
	return ""
}
