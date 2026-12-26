package updatefeed

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func response(code int, body []byte) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}
}

func signedRelease(t *testing.T) (Client, func(string) []byte) {
	t.Helper()
	public, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{Version: "0.8.0", PublicKey: base64.StdEncoding.EncodeToString(public), Cache: new(Cache)}
	return c, func(version string) []byte {
		pkg := func(kind string) Artifact {
			return Artifact{Name: PackageName(version, kind), Size: 4, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("test")))}
		}
		docker := pkg("docker")
		payload, err := json.Marshal(Manifest{Version: version, Packages: map[string]Artifact{"installer": pkg("installer"), "portable": pkg("portable")}, Docker: &docker})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(SignedManifest{Payload: payload, Signature: ed25519.Sign(signer, payload)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
}

func TestPublicStableAndPinnedPackage(t *testing.T) {
	for _, kind := range []string{"installer", "portable", "docker"} {
		t.Run(kind, func(t *testing.T) {
			c, sign := signedRelease(t)
			const version = "v0.8.1"
			raw := sign(version)
			latest := raw
			name := PackageName(version, kind)
			var hits []string
			c.Transport = transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.github.com" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected API access")
					return response(429, nil), nil
				}
				hits = append(hits, r.URL.Path)
				switch r.URL.String() {
				case releaseRoot + "latest/download/" + ManifestName:
					return response(200, latest), nil
				case releaseRoot + "download/" + version + "/" + ManifestName:
					return response(200, raw), nil
				case releaseRoot + "download/" + version + "/" + name:
					return response(200, []byte("test")), nil
				default:
					t.Errorf("unexpected URL: %s", r.URL)
					return response(404, nil), nil
				}
			})
			got, err := c.Latest(t.Context(), kind, "v0.8.0")
			if got != version || err != nil {
				t.Fatalf("check: %q %v", got, err)
			}
			latest = sign("v0.8.2")
			pkg, signed, res, err := c.Package(t.Context(), got, kind)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if pkg.Name != name || !bytes.Equal(raw, signed) || len(hits) != 3 {
				t.Fatalf("version drift: %v %v", pkg, hits)
			}
			raw = latest
			if _, _, _, err := c.Package(t.Context(), got, kind); err == nil || len(hits) != 4 {
				t.Fatal("downloaded after tag/manifest mismatch")
			}
		})
	}
}

func TestInvalidReleasesAndConnectionErrors(t *testing.T) {
	c, sign := signedRelease(t)
	good := sign("v0.8.0")
	wrong, _ := signedRelease(t)
	if _, err := wrong.VerifyLatestManifest(good); err == nil {
		t.Fatal("trusted wrong signer")
	}
	for _, test := range []struct {
		body    []byte
		code    int
		failure error
		want    string
	}{
		{good, 200, nil, ""},
		{sign("v0.7.0"), 200, nil, "早于"},
		{sign("v0.9.0-rc.1"), 200, nil, "正式版本"},
		{[]byte("invalid"), 200, nil, "验签"},
		{bytes.Repeat([]byte(" "), MaxManifest+1), 200, nil, "大小"},
		{nil, 403, nil, "权限"},
		{nil, 401, nil, "凭据"},
		{nil, 0, &tls.CertificateVerificationError{Err: errors.New("private")}, "证书"},
		{nil, 0, errors.New("private"), "网络"},
	} {
		c.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if test.failure != nil {
				return nil, test.failure
			}
			return response(test.code, test.body), nil
		})
		got, err := c.Refresh(t.Context(), "docker", "v0.8.0")
		if got != "" || (test.want == "") != (err == nil) || err != nil && (!strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "private")) {
			t.Errorf("wanted %q, got %q, %v", test.want, got, err)
		}
	}
}

func TestLatestCoalescesAndRefreshes(t *testing.T) {
	c, sign := signedRelease(t)
	raw := sign("v0.8.1")
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	c.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return response(200, raw), nil
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if v, err := c.Latest(t.Context(), "docker", "v0.8.0"); v != "v0.8.1" || err != nil {
				t.Errorf("coalesced query: %q %v", v, err)
			}
		})
	}
	<-started
	// A distinct check must not evict the still-running first request.
	if _, err := c.Latest(t.Context(), "portable", "v0.8.0"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := c.Refresh(ctx, "docker", "v0.8.0"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("cancelled waiter affected an active check")
	}
	close(release)
	wg.Wait()
	raw = sign("v0.8.2")
	if got, _ := c.Latest(t.Context(), "docker", "v0.8.0"); got != "v0.8.1" || calls.Load() != 2 {
		t.Fatal("missed cached check")
	}
	if got, _ := c.Refresh(t.Context(), "docker", "v0.8.0"); got != "v0.8.2" || calls.Load() != 3 {
		t.Fatal("manual refresh did not fetch a new release")
	}
	c.Cache.last.expires = time.Now().Add(-time.Minute)
	if _, err := c.Latest(t.Context(), "docker", "v0.8.0"); err != nil || calls.Load() != 4 {
		t.Fatal("expired result reused")
	}
	c.PublicKey = "unknown"
	if _, err := c.Latest(t.Context(), "docker", "v0.8.0"); err == nil {
		t.Fatal("cache leaked across public keys")
	}
}

func TestRateLimitAndCredentialIsolation(t *testing.T) {
	c, sign := signedRelease(t)
	c.Token = "github_pat_test_only"
	calls := 0
	until := time.Now().Add(5 * time.Minute).Unix()
	c.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+c.Token || r.URL.Host != "api.github.com" {
			t.Error("missing credential")
		}
		res := response(403, nil)
		res.Header.Set("X-RateLimit-Remaining", "0")
		res.Header.Set("X-RateLimit-Reset", fmt.Sprint(until))
		return res, nil
	})
	for range 2 {
		_, err := c.Refresh(t.Context(), "installer", "v0.8.0")
		if RetryAt(err) != until || !strings.Contains(err.Error(), "可重试") {
			t.Fatalf("bad reset %v", err)
		}
	}
	if calls != 1 {
		t.Fatal("ignored rate limit")
	}
	c.Token = ""
	raw := sign("v0.8.2")
	c.Transport = transport(func(*http.Request) (*http.Response, error) { return response(200, raw), nil })
	if got, err := c.Latest(t.Context(), "installer", "v0.8.0"); got != "v0.8.2" || err != nil {
		t.Fatalf("other credential affected: %v", err)
	}
	limit := response(429, nil)
	limit.Header.Set("Retry-After", "42")
	if at := RetryAt(c.limitError(limit)); at < time.Now().Unix()+41 || at > time.Now().Unix()+43 {
		t.Fatal("ignored Retry-After")
	}
}

func TestCredentialAPIAndRedirect(t *testing.T) {
	c, sign := signedRelease(t)
	c.Token = "github_pat_test"
	raw := sign("v0.8.1")
	c.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			if r.Header.Get("Authorization") != "Bearer "+c.Token {
				t.Error("missing token")
			}
			if strings.HasSuffix(r.URL.Path, "/releases") {
				return response(200, []byte(`[{"tag_name":"v0.8.1","assets":[{"id":1,"name":"synccat-update.json"},{"id":2,"name":"SyncCat-v0.8.1-windows-x64-portable.zip"}]}]`)), nil
			}
			res := response(302, nil)
			res.Header.Set("Location", "https://release-assets.githubusercontent.com/signed")
			return res, nil
		}
		if r.URL.Host != "release-assets.githubusercontent.com" || r.Header.Get("Authorization") != "" {
			t.Error("authorization forwarded to download site")
		}
		return response(200, raw), nil
	})
	if v, err := c.Latest(t.Context(), "portable", ""); v != "v0.8.1" || err != nil {
		t.Fatalf("credential check: %q %v", v, err)
	}
}

func TestSecondaryLimitWithoutReset(t *testing.T) {
	c := Client{Cache: new(Cache)}
	c.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(403, []byte(`{"message":"You have exceeded a secondary rate limit. private"}`)), nil
	})
	_, err := c.Latest(t.Context(), "docker", "v0.8.0")
	if RetryAt(err) < time.Now().Unix()+59 || strings.Contains(err.Error(), "private") {
		t.Fatal("secondary limit not recognized or body leaked")
	}
	short := response(429, nil)
	short.Header.Set("Retry-After", "1")
	if RetryAt(c.limitError(short)) < RetryAt(err) {
		t.Fatal("concurrent response shortened an active cooldown")
	}
}
