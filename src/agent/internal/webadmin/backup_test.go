package webadmin

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupPreflightRequest(t *testing.T) {
	b := &Backups{volume: t.TempDir(), secrets: t.TempDir(), restic: "unused"}
	if err := os.WriteFile(filepath.Join(b.secrets, "main.json"), []byte(`{"password":"`+randomName()+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Console{Backups: b}
	for body, code := range map[string]int{
		`{"backend":"local","target":"shared","credential":"main"}`:                                200,
		`{"backend":"local","target":"../outside","credential":"main","id":"old","enabled":false}`: 400,
		`{"backend":"local","target":"shared","credential":"missing"}`:                             400,
	} {
		r := httptest.NewRequest("POST", "/api/console/backups/preflight", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.backupsPreflight(w, r)
		if w.Code != code || code == 200 && !strings.Contains(w.Body.String(), `"status":"new"`) {
			t.Fatalf("preflight %d %s", w.Code, w.Body.String())
		}
	}
	if entries, err := os.ReadDir(b.volume); err != nil || len(entries) != 0 || len(b.tasks) != 0 {
		t.Fatal("preflight wrote to backup volume or plans")
	}
}

func TestBackupLegacyConfig(t *testing.T) {
	c := &Console{State: t.TempDir()}
	config := filepath.Join(c.State, "web-backups.json")
	for _, data := range []string{"null", "[]", `[{"id":"a"},{"id":"a"}]`, `[{"id":""}]`, `[{"id":"a,b"}]`} {
		if err := os.WriteFile(config, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		b, err := NewBackups(t.Context(), c, t.TempDir(), t.TempDir())
		if data == "null" || data == "[]" {
			if err != nil || b.tasks == nil || len(b.tasks) != 0 {
				t.Fatal("empty legacy plan list did not load as an array")
			}
		} else if !errors.Is(err, errBackup) {
			t.Fatal("ambiguous backup tag accepted")
		}
		if got, err := os.ReadFile(config); err != nil || string(got) != data {
			t.Fatal("loading changed the stored configuration")
		}
	}
}

func TestBackupPauseWithoutSource(t *testing.T) {
	task := backupTask{ID: "existing", Name: "daily", Space: "removed", Backend: "local", Target: "repo", Credential: "main",
		Enabled: true, EveryHours: 24, Keep: 5, LastRun: 123, LastStatus: "failed"}
	c := &Console{Backups: &Backups{file: filepath.Join(t.TempDir(), "plans.json"), tasks: []backupTask{task}}}
	save := func(task backupTask) int {
		t.Helper()
		body, err := json.Marshal(task)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/console/backups", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.backupsSave(w, r)
		return w.Code
	}
	task.Enabled = false
	if save(task) != 200 || c.Backups.tasks[0] != task {
		t.Fatal("missing source prevented pausing the plan")
	}
	changed := task
	changed.Space = "other"
	if save(changed) != 409 || c.Backups.tasks[0] != task {
		t.Fatal("disabling bypassed the identity check")
	}
	changed = task
	changed.Enabled = true
	if save(changed) != 400 || c.Backups.tasks[0] != task {
		t.Fatal("re-enabling bypassed availability checks")
	}
}

func TestBackupCheckKeepsRunStatus(t *testing.T) {
	b := &Backups{ctx: t.Context(), secrets: t.TempDir(), file: filepath.Join(t.TempDir(), "plans.json")}
	original := backupTask{ID: "old", Credential: "missing", LastRun: 123, LastStatus: "success"}
	b.tasks = []backupTask{original}
	if err := b.start(original.ID, "check", ""); err != nil {
		t.Fatal(err)
	}
	b.wg.Wait()
	if got := b.tasks[0]; got.LastRun != original.LastRun || got.LastStatus != original.LastStatus {
		t.Fatal("repository check replaced backup result")
	}
}

func TestBackupHistorySeparatesCheckRestoreAndFailures(t *testing.T) {
	c := &Console{State: t.TempDir()}
	b, err := NewBackups(t.Context(), c, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, err := b.save(backupTask{Name: "test", Space: "s", LastStatus: "success", LastAttempt: 1, LastSuccess: 2,
		LastCheck: &backupResult{At: 10}, LastRestore: &backupResult{At: 20}, LastRestored: "forged"})
	if err != nil || task.LastRun == 0 || task.LastAttempt != 0 || task.LastSuccess != 0 || task.LastStatus != "" || task.LastRestored != "" || task.LastCheck != nil || task.LastRestore != nil {
		t.Fatal("creation populated fictitious backup results", err)
	}
	task.record("run", time.UnixMilli(100), time.UnixMilli(110), "", nil)
	task.record("run", time.UnixMilli(200), time.UnixMilli(220), "", errBackup)
	task.record("check", time.UnixMilli(300), time.UnixMilli(330), "", nil)
	task.record("restore", time.UnixMilli(400), time.UnixMilli(440), "restore-ok", nil)
	task.record("restore", time.UnixMilli(500), time.UnixMilli(550), "", errBackup)
	if err := b.persist([]backupTask{task}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewBackups(t.Context(), c, b.volume, b.secrets)
	if err != nil || len(reloaded.tasks) != 1 {
		t.Fatal("cannot reload results", err)
	}
	got := reloaded.tasks[0]
	if got.LastAttempt != 200 || got.LastRun != 220 || got.LastSuccess != 110 || got.LastStatus != "failed" {
		t.Fatal("successful check or restore masked a failed backup")
	}
	if got.LastCheck == nil || *got.LastCheck != (backupResult{330, "success"}) || got.LastRestore == nil || *got.LastRestore != (backupResult{550, "failed"}) || got.LastRestored != "restore-ok" {
		t.Fatal("lost last check, restore result, or last good restore location")
	}
}

func TestBackupPersistenceFailureExposed(t *testing.T) {
	b := &Backups{ctx: t.Context(), secrets: t.TempDir(), file: filepath.Join(t.TempDir(), "absent", "plans.json")}
	b.tasks = []backupTask{{ID: "plan", Credential: "missing", LastRun: 1}}
	if err := b.start("plan", "run", ""); err != nil {
		t.Fatal(err)
	}
	b.wg.Wait()
	if !b.Health().SaveFailed || b.tasks[0].LastRun == 1 || b.tasks[0].LastStatus != "failed" || b.tasks[0].LastSuccess != 0 {
		t.Fatal("save failure lost the schedule anchor or went unreported")
	}
	if err := os.Mkdir(filepath.Dir(b.file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.persist(b.tasks); err != nil || b.Health().SaveFailed {
		t.Fatal("failure status did not clear after successful persistence")
	}
}

func TestBackupPlanIdentity(t *testing.T) {
	original := backupTask{ID: "existing", Name: "daily", Space: "A", Backend: "local", Target: "repo", Credential: "main",
		Enabled: true, EveryHours: 24, Keep: 5, LastRun: 123, LastStatus: "success", LastRestored: "restore-existing"}
	c := &Console{State: t.TempDir()}
	b, err := NewBackups(t.Context(), c, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.persist([]backupTask{original}); err != nil {
		t.Fatal(err)
	}
	for field, change := range map[string]func(*backupTask){
		"space":      func(task *backupTask) { task.Space = "B" },
		"backend":    func(task *backupTask) { task.Backend = "webdav" },
		"target":     func(task *backupTask) { task.Target = "another" },
		"credential": func(task *backupTask) { task.Credential = "other" },
	} {
		t.Run(field, func(t *testing.T) {
			task := original
			change(&task)
			if _, err := b.save(task); err == nil || !strings.Contains(err.Error(), "新建") {
				t.Errorf("expected a request to create a new plan, got %v", err)
			}
			reloaded, err := NewBackups(t.Context(), c, b.volume, b.secrets)
			if err != nil || len(b.tasks) != 1 || b.tasks[0] != original || len(reloaded.tasks) != 1 || reloaded.tasks[0] != original {
				t.Fatalf("refused change modified the saved plan: %v", err)
			}
		})
	}
	want := original
	want.Name, want.Keep, want.EveryHours, want.Enabled = "weekly", 1, 168, false
	edit := want
	edit.LastRun, edit.LastStatus, edit.LastRestored = 0, "", ""
	if got, err := b.save(edit); err != nil || got != want || b.tasks[0] != want {
		t.Fatalf("updating the schedule should preserve history: %v", err)
	}
}

func TestBackupLocalRetentionAndRestore(t *testing.T) {
	restic := os.Getenv("SYNCCAT_TEST_RESTIC")
	if restic == "" {
		var err error
		if restic, err = exec.LookPath("restic"); err != nil {
			t.Skip("set SYNCCAT_TEST_RESTIC to run the local repository test")
		}
	}
	b := &Backups{restic: restic, volume: t.TempDir(), file: filepath.Join(t.TempDir(), "plans.json"), secrets: t.TempDir()}
	if err := os.WriteFile(filepath.Join(b.secrets, "main.json"), []byte(`{"password":"`+randomName()+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	a, err := b.save(backupTask{Name: "first", Space: "A", Backend: "local", Target: "shared", Credential: "main", EveryHours: 24, Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := b.preflight(ctx, a); err != nil || result != "new" {
		t.Fatalf("new preflight %q: %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(b.volume, a.Target)); !os.IsNotExist(err) {
		t.Fatal("probe created repository")
	}
	repo, env, err := b.repository(ctx, a, true)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	env = append(env, "TEMP="+tmp, "TMP="+tmp, "TMPDIR="+tmp)
	backup := func(task backupTask, source, contents string) {
		t.Helper()
		root, err := os.OpenRoot(source)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := root.WriteFile("sample.txt", []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := b.backupRoot(ctx, repo, env, task, root); err != nil {
			t.Fatal(err)
		}
	}
	snapshots := func(task backupTask, count int) []backupSnapshot {
		t.Helper()
		items, err := b.snapshots(ctx, repo, env, task)
		if err != nil || len(items) != count {
			t.Fatalf("plan %s: expected %d snapshots, got %d (%v)", task.Name, count, len(items), err)
		}
		return items
	}
	restore := func(task backupTask, id, want string) {
		t.Helper()
		dir, err := b.restore(ctx, repo, env, task, id)
		if err != nil {
			t.Fatal(err)
		}
		root := os.DirFS(filepath.Join(b.volume, dir))
		var file string
		err = fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Name() == "sample.txt" {
				file = path
			}
			return err
		})
		if err != nil || file == "" {
			t.Fatalf("expected restored sample: %v", err)
		}
		raw, err := fs.ReadFile(root, file)
		if err != nil || sha256.Sum256(raw) != sha256.Sum256([]byte(want)) {
			t.Fatalf("restored wrong contents for %s: %v", task.Name, err)
		}
		t.Logf("restored %s SHA256 %x", task.Name, sha256.Sum256(raw))
	}
	// Keep parent directories and their platform ACLs out of the test snapshots.
	// Restic runs with a minimal environment and gets its working directory
	// from the OS. Make Go's PWD match it on systems where /var is a symlink.
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	first, second := "first", "second"
	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	backup(a, first, "source A")
	idA := snapshots(a, 1)[0].ID
	if ok, e := b.snapshotHasFile(ctx, repo, env, a, idA, first, "sample.txt"); e != nil || !ok {
		t.Fatal("file missing", e)
	}
	if ok, e := b.snapshotHasFile(ctx, repo, env, a, idA, first, "absent.txt"); e != nil || ok {
		t.Fatal("unexpected file", e)
	}
	next := a
	next.Space, next.Name = "B", "second"
	if _, err := b.save(next); !errors.Is(err, errBackupIdentity) {
		t.Fatalf("a plan was allowed to change source: %v", err)
	}
	next.ID = ""
	bPlan, err := b.save(next)
	if err != nil {
		t.Fatal(err)
	}
	backup(bPlan, second, "source B")
	backup(bPlan, second, "source B updated")
	if snapshots(a, 1)[0].ID != idA {
		t.Fatal("B replaced A's last snapshot")
	}
	itemB := snapshots(bPlan, 1)[0]
	idB := itemB.ID
	if itemB.Summary == nil || itemB.Summary.Bytes == nil || *itemB.Summary.Bytes != uint64(len("source B updated")) {
		t.Fatal("missing snapshot size")
	}
	if result, err := b.preflight(ctx, a); err != nil || result != "readable" {
		t.Fatalf("existing preflight %q: %v", result, err)
	}
	if err := b.verifySnapshot(ctx, repo, env, bPlan, idA); err == nil {
		t.Fatal("verified another plan")
	}
	b.ctx = ctx
	if err := b.start(bPlan.ID, "verify-snapshot", idB); err != nil {
		t.Fatal(err)
	}
	b.wg.Wait()
	if got := b.verified[bPlan.ID]; got.ID != idB || got.Status != "success" || b.tasks[b.index(bPlan.ID)].LastSuccess != 0 {
		t.Fatalf("unexpected verification %+v", got)
	}
	if entries, err := os.ReadDir(b.volume); err != nil || len(entries) != 1 {
		t.Fatal("snapshot check left files")
	}
	if _, err := b.restore(ctx, repo, env, bPlan, idA); !errors.Is(err, errBackup) {
		t.Fatal("restored a snapshot from another plan")
	}
	restore(a, idA, "source A")
	restore(bPlan, idB, "source B updated")
	// A legacy plan may already have backed up more than one path under one tag.
	backup(a, second, "legacy B")
	snapshots(a, 2)
	restore(a, idA, "source A")
}
