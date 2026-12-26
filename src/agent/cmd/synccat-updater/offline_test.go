package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"synccat/agent/internal/updatefeed"
)

func TestOfflineDesktopRechecksOriginalPair(t *testing.T) {
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	previous := publicKey
	t.Cleanup(func() { publicKey = previous })
	publicKey = base64.StdEncoding.EncodeToString(public)
	t.Setenv("SYNCCAT_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(key.Seed()))
	const version = "v0.8.1"
	dir := t.TempDir()
	manifest := filepath.Join(dir, manifestName)
	file := func(kind string) string { return filepath.Join(dir, updatefeed.PackageName(version, kind)) }
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(file("installer"), "installer")
	write(file("portable"), "portable")
	if err := writeManifest(dir, version, ""); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"installer", "portable"} {
		stage := t.TempDir()
		got, err := importDesktop(stage, kind, "v0.8.0", manifest, file(kind))
		if got != version || err != nil {
			t.Fatalf("import %s: %q %v", kind, got, err)
		}
		if _, err := verifyPackage(stage, got, kind); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(stage, filepath.Base(file(kind))), "tampered")
		if _, err := verifyPackage(stage, got, kind); err == nil {
			t.Fatal("trusted modified stage")
		}
	}
	stage := t.TempDir()
	if _, err := importDesktop(stage, "installer", "v0.8.0", manifest, file("portable")); err == nil {
		t.Fatal("wrong package accepted")
	}
	if _, err := importDesktop(stage, "portable", version, manifest, file("portable")); err == nil {
		t.Fatal("replayed release accepted")
	}
	write(file("portable"), "tampered")
	if _, err := importDesktop(stage, "portable", "v0.8.0", manifest, file("portable")); err == nil {
		t.Fatal("substitution accepted")
	}
	write(manifest, string(bytes.Repeat([]byte("x"), updatefeed.MaxManifest+1)))
	if _, err := importDesktop(stage, "portable", "v0.8.0", manifest, file("portable")); err == nil {
		t.Fatal("oversized manifest accepted")
	}
	if entries, err := os.ReadDir(stage); err != nil || len(entries) != 0 {
		t.Fatalf("failed import left staging files: %v", entries)
	}
}
