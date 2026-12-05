package webadmin

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const testCode = "083472"
const testPassword = "new!1234"

func activatedAuth(t *testing.T, path string) *auth {
	t.Helper()
	a, err := openAuth(path, testCode)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.activate(testCode, adminName, testPassword); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestLoginLockPersistsAndExpires(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	a := activatedAuth(t, path)
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	fail := func(after time.Duration, want error) time.Time {
		t.Helper()
		now = now.Add(after)
		_, until, err := a.login(adminName, "wrong321")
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
	a, err := openAuth(path, "")
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	if _, restored, err := a.login(adminName, testPassword); err != errLocked || !restored.Equal(until) {
		t.Fatalf("lock did not survive reopening: expiry %v, error %v", restored, err)
	}
	now = until
	if _, _, err := a.login(adminName, testPassword); err != nil {
		t.Fatalf("login should succeed once the lock expires: %v", err)
	}
}

func TestConcurrentFailuresShareNodeLock(t *testing.T) {
	a := activatedAuth(t, filepath.Join(t.TempDir(), "auth.json"))
	var workers sync.WaitGroup
	results := make(chan error, 3)
	for range 3 {
		workers.Go(func() {
			_, _, err := a.login(adminName, "wrong321")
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

func TestActivationLockPersistsAndOnlyOneSetupSucceeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	for _, code := range []string{"", "00000", "1234567", "１２３４５６", "09876x"} {
		if _, err := openAuth(path, code); err != ErrActivationCode {
			t.Fatalf("invalid deployment code gave error %v", err)
		}
	}
	a, err := openAuth(path, testCode)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	for _, want := range []error{errCode, errCode, errLocked} {
		if _, _, err := a.activate("374290", adminName, testPassword); err != want {
			t.Fatalf("activation error %v, want %v", err, want)
		}
	}
	a, err = openAuth(path, testCode)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	if _, until, err := a.activate(testCode, adminName, testPassword); err != errLocked || until != now.Add(loginLock) {
		t.Fatalf("activation lock did not survive reopening: %v, %v", err, until)
	}
	now = now.Add(loginLock)
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		workers.Go(func() {
			_, _, err := a.activate(testCode, adminName, testPassword)
			results <- err
		})
	}
	workers.Wait()
	first, second := <-results, <-results
	if !(first == nil && second == errActivated || second == nil && first == errActivated) {
		t.Fatalf("expected one successful activation and one conflict, got %v and %v", first, second)
	}
}

func TestUpgradeReadsLegacyAccountAndRequiresCodeForPendingInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	a := &auth{file: path}
	legacy := authState{MustChange: true}
	if err := setPassword(&legacy, "admin321"); err != nil {
		t.Fatal(err)
	}
	if err := a.save(legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := openAuth(path, ""); err != ErrActivationCode {
		t.Fatalf("legacy pending install should require a code, got %v", err)
	}
	legacy.MustChange = false
	if err := setPassword(&legacy, testPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.save(legacy); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := openAuth(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := upgraded.login(adminName, testPassword); err != nil {
		t.Fatalf("legacy login should still work: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatal("opening configured legacy state should preserve the on-disk record")
	}
}

func TestVerificationExpiresAndPasswordChangeRotatesSessions(t *testing.T) {
	a := activatedAuth(t, filepath.Join(t.TempDir(), "auth.json"))
	now := time.Now()
	a.now = func() time.Time { return now }
	one, _, err := a.login(adminName, testPassword)
	if err != nil || a.verified(one) {
		t.Fatal("sign-in unexpectedly grants verified writes")
	}
	two, _, err := a.login(adminName, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.verify(one, testPassword); err != errSession || a.session(one).SignedIn || a.verified(two) {
		t.Fatal("a second login must revoke the first session without granting verified writes")
	}
	if _, err := a.verify(two, testPassword); err != nil || !a.verified(two) {
		t.Fatal("verification must apply to the current session")
	}
	now = now.Add(5 * time.Minute)
	if a.verified(two) {
		t.Fatal("verification did not expire")
	}
	if _, err := a.verify(two, testPassword); err != nil {
		t.Fatal(err)
	}
	updated, err := a.changePassword(two, "Updated!1234")
	if err != nil || !a.session(updated).SignedIn || a.session(one).SignedIn || a.session(two).SignedIn || a.verified(updated) {
		t.Fatal("password change must revoke previous sessions and their verification")
	}
}

func TestReadOnlySessionChecksDoNotRenewIdleDeadline(t *testing.T) {
	a := activatedAuth(t, filepath.Join(t.TempDir(), "auth.json"))
	now := time.Now()
	a.now = func() time.Time { return now }
	token, _, err := a.login(adminName, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(9 * time.Minute)
	if view := a.session(token); !view.SignedIn || view.ValidForMillis != time.Minute.Milliseconds() {
		t.Fatalf("unexpected idle state: %+v", view)
	}
	if view := a.sessionView(token, true); view.ValidForMillis != sessionIdle.Milliseconds() {
		t.Fatalf("actual activity must renew the idle deadline: %+v", view)
	}
	now = now.Add(9 * time.Minute)
	if !a.session(token).SignedIn {
		t.Fatal("session should be active after recent user activity")
	}
	now = now.Add(time.Minute)
	if a.session(token).SignedIn || a.sessionView(token, true).SignedIn {
		t.Fatal("an expired session must not be renewed")
	}
}
