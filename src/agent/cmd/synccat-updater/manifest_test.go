package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"synccat/agent/internal/updatefeed"
)

func TestSignedUpdateBindsVersionAndPackage(t *testing.T) {
	key, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	previous := publicKey
	t.Cleanup(func() { publicKey = previous })
	publicKey = base64.StdEncoding.EncodeToString(key)
	t.Setenv("SYNCCAT_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(signer.Seed()))
	dir := t.TempDir()
	const version = "v0.5.0-alpha.11"
	const payload = "authenticated update test"
	for _, kind := range []string{"portable", "installer", "docker"} {
		if err := os.WriteFile(filepath.Join(dir, updatefeed.PackageName(version, kind)), []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeManifest(dir, version, filepath.Join(dir, updatefeed.PackageName(version, "docker"))); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		t.Fatal(err)
	}
	data, err := verifyManifest(raw, version)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Packages) != 2 || data.PackageFor("docker").Name != updatefeed.PackageName(version, "docker") {
		t.Fatal("the Docker archive must be signed outside the two legacy desktop packages")
	}
	if _, err := verifyManifest(raw, "v0.5.1"); err == nil {
		t.Fatal("signed manifest accepted for a different version")
	}
	var envelope updatefeed.SignedManifest
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope.Payload[0] ^= 1
	if tampered, _ := json.Marshal(envelope); len(tampered) > 0 {
		if _, err := verifyManifest(tampered, version); err == nil {
			t.Fatal("tampered manifest accepted")
		}
	}
	for _, body := range []string{payload[:len(payload)-1], payload + "extra", "X" + payload[1:]} {
		if err := verifiedCopy(io.Discard, strings.NewReader(body), data.Packages["installer"]); err == nil {
			t.Fatalf("tampered package accepted: %q", body)
		}
	}
	if _, err := verifyPackage(dir, version, "portable"); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPackage(dir, version, "docker"); err != nil {
		t.Fatal(err)
	}
}
