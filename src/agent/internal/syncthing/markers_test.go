package syncthing

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMarkerRules(t *testing.T) {
	original := []string{"// custom", `#escape=\`, "", "!/.syncCat", "/local.tmp"}
	want := []string{"// custom", `#escape=\`, "", "/.syncCat", "!/.syncCat", "/local.tmp"}
	merged := markerRules(original)
	if !slices.Equal(merged, want) || !slices.Equal(markerRules(merged), want) || original[3] != "!/.syncCat" {
		t.Fatalf("rules were displaced, duplicated or overwritten: %q", merged)
	}
}

type testRoundTrip func(*http.Request) (*http.Response, error)

func (fn testRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestMarkerMigration(t *testing.T) {
	binary := os.Getenv("SYNCCAT_TEST_ENGINE")
	if binary == "" {
		t.Skip("set SYNCCAT_TEST_ENGINE and SYNCCAT_TEST_ENGINE_VERSION to run the official engine integration")
	}
	ctx := context.Background()
	base := engineTempDir(t)
	m, err := New(binary, filepath.Join(base, "app"), "test", os.Getenv("SYNCCAT_TEST_ENGINE_VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	m.nativeSync = false
	t.Cleanup(m.Close)
	if err = m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	identity := waitReady(t, m).Device
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(path string) {
		t.Helper()
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	legacy := func(id string, paused bool) Space {
		t.Helper()
		path := filepath.Join(base, id)
		mkdir(path)
		mkdir(filepath.Join(path, legacyMarker))
		write(filepath.Join(path, "sample.txt"), "original user file")
		write(filepath.Join(path, ".stignore"), "// custom\n!/nested/.syncCat\n/user-cache.tmp\n")
		body := map[string]any{"id": id, "path": path, "label": id, "type": "sendreceive", "paused": paused, "markerName": legacyMarker, "devices": []folderMember{{DeviceID: identity}}}
		if err := m.rest(ctx, "POST", "config/folders", body, nil); err != nil {
			t.Fatal(err)
		}
		space, err := m.find(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return space
	}
	migrate := legacy("legacy-paused", true)
	missing := legacy("missing-marker", true)
	if err := os.Remove(filepath.Join(missing.Path, legacyMarker)); err != nil {
		t.Fatal(err)
	}
	conflicted := legacy("conflicted", true)
	conflictPath := filepath.Join(conflicted.Path, spaceMarker)
	mkdir(conflictPath)
	write(filepath.Join(conflictPath, "user.txt"), "unrelated existing data")
	removed := legacy("unavailable-path", true)
	if err := os.Rename(removed.Path, removed.Path+"-moved"); err != nil {
		t.Fatal(err)
	}

	// A definite rejection must leave a recoverable old marker and remove the preparation it owned.
	transport := m.client.Transport
	m.client.Transport = testRoundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Method == "PATCH" && strings.HasSuffix(request.URL.Path, "/"+migrate.ID) {
			return nil, errors.New("simulated failed config write")
		}
		return transport.RoundTrip(request)
	})
	if err := m.finishMarker(ctx, &migrate); err == nil {
		t.Fatal("accepted a rejected marker update")
	}
	m.client.Transport = transport
	if _, err := os.Stat(filepath.Join(migrate.Path, spaceMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed migration left a prepared marker: %v", err)
	}
	ignoreEndpoint := "db/ignores?folder=" + url.QueryEscape(migrate.ID)
	if rules, err := m.markerIgnores(ctx, ignoreEndpoint); err != nil || slices.Contains(rules, markerIgnore) {
		t.Fatalf("failed migration did not restore existing rules: %q, %v", rules, err)
	}

	// A lost response after a successful write must be reconciled from the engine configuration.
	m.client.Transport = testRoundTrip(func(request *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(request)
		if err == nil && request.Method == "PATCH" && strings.HasSuffix(request.URL.Path, "/"+migrate.ID) {
			_ = response.Body.Close()
			return nil, errors.New("simulated lost response after commit")
		}
		return response, err
	})
	if err := m.finishMarker(ctx, &migrate); err != nil || migrate.MarkerName != spaceMarker {
		t.Fatalf("committed change was not read back: %v", err)
	}
	m.client.Transport = transport
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot := waitReady(t, m)
	if snapshot.Device != identity || len(snapshot.Spaces) != 4 {
		t.Fatalf("unexpected state after restart: %s, %d spaces", snapshot.State, len(snapshot.Spaces))
	}
	for _, space := range snapshot.Spaces {
		if space.ID == migrate.ID {
			if space.MarkerName != spaceMarker || space.Path != migrate.Path || !space.Paused || !slices.Equal(space.Members, migrate.Members) || space.Issue != "" {
				t.Fatalf("migration altered existing configuration: %+v", space)
			}
			continue
		}
		if space.MarkerName != legacyMarker || space.Issue == "" {
			t.Fatalf("unsafe space was changed or lacked a diagnostic: %+v", space)
		}
	}
	rules, err := m.markerIgnores(ctx, ignoreEndpoint)
	if err != nil || !slices.Equal(rules, []string{"// custom", "/.syncCat", "!/nested/.syncCat", "/user-cache.tmp"}) {
		t.Fatalf("existing ignore rules changed: %q, %v", rules, err)
	}
	for path, expected := range map[string]string{
		filepath.Join(migrate.Path, "sample.txt"): "original user file",
		filepath.Join(conflictPath, "user.txt"):   "unrelated existing data",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != expected {
			t.Fatalf("original sample content changed at %s: %v", path, err)
		}
	}
	if info, err := os.Stat(filepath.Join(migrate.Path, legacyMarker)); err != nil || !info.IsDir() {
		t.Fatalf("legacy marker was removed: %v", err)
	}
	if _, err := m.Action(ctx, Request{Action: "remove_space", ID: migrate.ID}); err != nil {
		t.Fatal(err)
	}
	result, err := m.Action(ctx, Request{Action: "add_space", Path: migrate.Path})
	if err != nil || !result.(AddSpaceResult).Created {
		t.Fatalf("re-selecting a detached local directory no longer works: %v", err)
	}
}
