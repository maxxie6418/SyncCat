package webadmin

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLoginLockPersistsAndExpires(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	a, err := openAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	fail := func(after time.Duration, want error) time.Time {
		t.Helper()
		now = now.Add(after)
		_, _, until, err := a.login(adminName, "wrong321", true)
		if !errors.Is(err, want) {
			t.Fatalf("login error %v, want %v", err, want)
		}
		return until
	}
	fail(0, errCredentials)
	fail(4*time.Minute, errCredentials)
	fail(time.Minute, errCredentials)
	until := fail(time.Second, errLocked)
	if until != now.Add(10*time.Minute) {
		t.Fatalf("wrong lock expiry: %v", until)
	}
	a, err = openAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	if _, _, restored, err := a.login(adminName, initialPassword, true); err != errLocked || !restored.Equal(until) {
		t.Fatalf("lock did not survive reopening: expiry %v, error %v", restored, err)
	}
	now = until
	if _, firstLogin, _, err := a.login(adminName, initialPassword, true); err != nil || !firstLogin {
		t.Fatalf("login should succeed once the lock expires: %v", err)
	}
}

func TestConcurrentFailuresShareNodeLock(t *testing.T) {
	a, err := openAuth(filepath.Join(t.TempDir(), "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	results := make(chan error, 3)
	for range 3 {
		workers.Go(func() {
			_, _, _, err := a.login(adminName, "wrong321", true)
			results <- err
		})
	}
	workers.Wait()
	close(results)
	var failures, locks int
	for err := range results {
		switch err {
		case errCredentials:
			failures++
		case errLocked:
			locks++
		}
	}
	if failures != 2 || locks != 1 {
		t.Fatalf("expected 2 failures and 1 lock, got %d and %d", failures, locks)
	}
}
