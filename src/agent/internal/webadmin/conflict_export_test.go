package webadmin

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestConflictZIP(t *testing.T) {
	_, root, review := recoveryFixture(t, "main", "conflict")
	second := "sample.sync-conflict-20260101-121212-HIJKLMN.txt"
	writeSample(t, root, second, "conflict")
	other := conflictExportItem{second, review}
	one := conflictExportItem{recoveryCopy, review}
	var output bytes.Buffer
	if err := conflictZIP(t.Context(), root, []conflictExportItem{one, other}, &output, nil); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil || len(archive.File) != 3 {
		t.Fatal("zip names", err)
	}
	expected := map[string]string{recoveryName: "main", recoveryCopy: "conflict", second: "conflict"}
	for _, item := range archive.File {
		f, e := item.Open()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := io.ReadAll(f)
		f.Close()
		if e != nil || string(raw) != expected[item.Name] {
			t.Fatal("zip contents")
		}
		delete(expected, item.Name)
	}
	if len(expected) != 0 {
		t.Fatal("missing entry")
	}
	for _, items := range [][]conflictExportItem{nil, {one, one}, {{"../" + recoveryCopy, review}}, {{recoveryCopy, recoveryReview{}}}, make([]conflictExportItem, 51)} {
		if conflictZIP(t.Context(), root, items, io.Discard, nil) == nil {
			t.Fatal("invalid ZIP")
		}
	}
	calls := 0
	check := func() error {
		calls++
		if calls > 1 {
			return errPath
		}
		return nil
	}
	if !errors.Is(conflictZIP(t.Context(), root, []conflictExportItem{one, other}, io.Discard, check), errPath) {
		t.Fatal("revoked access")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(conflictZIP(ctx, root, []conflictExportItem{one}, io.Discard, nil), context.Canceled) {
		t.Fatal("cancelled request")
	}
	writeSample(t, root, recoveryCopy, "changed")
	if !errors.Is(conflictZIP(t.Context(), root, []conflictExportItem{one}, io.Discard, nil), errChanged) {
		t.Fatal("stale source")
	}
	checkSample(t, root, recoveryName, "main")
	checkSample(t, root, recoveryCopy, "changed")
}

func TestAsyncRecovery(t *testing.T) {
	c, root, _ := recoveryFixture(t, "main", "conflict")
	c.Gate = make(chan struct{}, 1)
	defer c.CloseRecovery()
	pending, err := c.queueRecovery(t.Context(), root, LocalRecoveryRequest{Action: "review", Path: recoveryCopy})
	if err != nil {
		t.Fatal(err)
	}
	key := pending.(map[string]string)["pending"]
	select {
	case <-c.recovery[key].done:
	case <-time.After(3 * time.Second):
		t.Fatal("review blocked")
	}
	result, err := c.LocalRecovery(t.Context(), LocalRecoveryRequest{Action: "poll", Tag: key})
	if err != nil || result == nil || c.Recovering() {
		t.Fatal("poll", err)
	}
	if _, err := c.recoveryPoll(key); err == nil {
		t.Fatal("reused ticket")
	}
}
