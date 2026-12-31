package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func (f *fixture) writeAI(a actor, name, text, version string) Entry {
	f.t.Helper()
	out, e := f.service.tool(f.t.Context(), a, "write", Args{Area: "ai", Path: name, Version: version, Text: text})
	must(f.t, e)
	return out.(Entry)
}
func (f *fixture) erase(a actor, v Entry) error {
	_, e := f.service.tool(f.t.Context(), a, "delete", Args{Area: "ai", Path: v.Path, Version: v.Version})
	return e
}
func TestSharingIndependentBindingsAndCommonPolicy(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.enable(100)
	invite := f.do(Command{Op: "invite", Name: "Codex"})
	for range 2 {
		if w := f.request("GET", "/bind?invitation="+url.QueryEscape(invite.Invitation), "", "", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), invite.Invitation) {
			t.Fatal("preview exposed invitation")
		}
	}
	if w := f.request("GET", "/mcp", "", "", invite.Invitation, nil); w.Code != 401 {
		t.Fatal("invitation is not a credential")
	}
	body, _ := json.Marshal(map[string]string{"invitation": invite.Invitation})
	bound := f.request("POST", "/ai/v1/bind", string(body), "application/json", "", nil)
	var token struct{ Token string }
	must(t, json.Unmarshal(bound.Body.Bytes(), &token))
	if bound.Code != 200 || token.Token == "" || token.Token == invite.Invitation {
		t.Fatal("could not bind")
	}
	if again := f.request("POST", "/ai/v1/bind", string(body), "application/json", "", nil); again.Code != 403 {
		t.Fatal("invitation reused")
	}
	codex, e := parseCredential(token.Token)
	must(t, e)
	other, key := f.issue("DSH")
	if other.id == codex.id || key == token.Token {
		t.Fatal("same binding")
	}
	a := f.writeAI(codex, "folder/work.md", "from Codex", "")
	if f.get(other, a.Path) != "from Codex" {
		t.Fatal("client could not resume")
	}
	b := f.writeAI(other, a.Path, "edited in DSH", a.Version)
	if f.get(codex, a.Path) != "edited in DSH" || a.Version == b.Version {
		t.Fatal("new revision not visible")
	}
	if err := f.erase(codex, a); !errors.Is(err, ErrConflict) {
		t.Fatal("stale delete accepted")
	}
	f.do(Command{Op: "unbind", ID: codex.id})
	if w := f.request("GET", "/ai/v1/file?area=ai&path=folder/work.md", "", "", token.Token, nil); w.Code != 401 {
		t.Fatal("revoked credential used")
	}
	if f.get(other, b.Path) != "edited in DSH" {
		t.Fatal("sibling binding revoked")
	}
	f.do(Command{Op: "ai", Area: true, AI: false, Read: []string{"public"}, LimitMB: 100})
	for _, area := range []string{"files", "ai"} {
		if _, e = f.service.tool(ctx, other, "list", Args{Area: area}); !errors.Is(e, ErrDenied) {
			t.Fatal("master switch ineffective")
		}
	}
	f.enable(100)
	if _, e = f.service.tool(ctx, codex, "list", Args{Area: "ai"}); !errors.Is(e, ErrDenied) {
		t.Fatal("revoked key revived")
	}
	if f.get(other, b.Path) != "edited in DSH" {
		t.Fatal("disable lost data")
	}
	expired := f.do(Command{Op: "invite", Name: "expires"})
	f.now = f.now.Add(15 * time.Minute)
	if _, e = f.service.bind(ctx, expired.Invitation); !errors.Is(e, ErrDenied) {
		t.Fatal("expired invitation accepted")
	}
}

func TestSharingReadGrantsAndCopy(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.do(Command{Op: "ai", AI: true, Area: true, LimitMB: 100})
	a, _ := f.issue("Codex")
	list, e := f.service.tool(ctx, a, "list", Args{Area: "files"})
	must(t, e)
	if len(list.([]Entry)) != 0 {
		t.Fatal("ungranted paths visible")
	}
	f.enable(100)
	f.write("A/public/child/new.md", "added after grant")
	target := "public/child/new.md"
	for _, name := range []string{"secret.txt", "public/../../B/secret.txt", "publicity/file", "../B/public/report.txt", ".syncCat/x", "public/../secret.txt"} {
		for _, op := range []string{"read", "list", "copy"} {
			if _, e = f.service.tool(ctx, a, op, Args{Area: "files", Path: name, To: "leak.md"}); e == nil {
				t.Fatalf("%s %s escaped grant", op, name)
			}
		}
	}
	for _, op := range []string{"write", "delete"} {
		if _, e = f.service.tool(ctx, a, op, Args{Area: "files", Path: target, Text: "bad"}); !errors.Is(e, ErrDenied) {
			t.Fatal("ordinary area modified")
		}
	}
	if v := f.do(Command{Op: "status"}); v.Used != 0 {
		t.Fatal("read counted against quota")
	}
	result, e := f.service.tool(ctx, a, "copy", Args{Area: "files", Path: target, To: "notes/source.md"})
	must(t, e)
	dest := result.(Entry)
	if f.get(a, dest.Path) != "added after grant" {
		t.Fatal("wrong copied bytes")
	}
	f.do(Command{Op: "ai", AI: true, Area: false, Read: []string{"public"}, LimitMB: 100})
	if _, e = f.service.tool(ctx, a, "read", Args{Area: "files", Path: target}); e != nil {
		t.Fatal("area switch disabled ordinary read")
	}
	if _, e = f.service.tool(ctx, a, "read", Args{Area: "ai", Path: dest.Path}); !errors.Is(e, ErrDenied) {
		t.Fatal("AI area still readable")
	}
	if _, e = f.service.tool(ctx, a, "copy", Args{Area: "files", Path: target, To: "other.md"}); !errors.Is(e, ErrDenied) {
		t.Fatal("copy after disabling AI work")
	}
	f.do(Command{Op: "ai", AI: true, Area: true, LimitMB: 100})
	for _, op := range []string{"read", "copy"} {
		if _, e = f.service.tool(ctx, a, op, Args{Area: "files", Path: target, To: "other.md"}); !errors.Is(e, ErrDenied) {
			t.Fatal("revoked ordinary grant retained")
		}
	}
	if f.get(a, dest.Path) != "added after grant" {
		t.Fatal("revocation removed prior copy")
	}
	f.enable(100)
	original := filepath.Join(f.root, "A", "public")
	must(t, os.Rename(original, original+"-old"))
	f.write("A/public/child/new.md", "replacement")
	if len(f.enable(90).Invalid) != 1 {
		t.Fatal("quota change renewed a replaced directory")
	}
	if _, e = f.service.tool(ctx, a, "read", Args{Area: "files", Path: target}); e == nil {
		t.Fatal("replaced folder became visible")
	}
}

func TestSharingStatelessMCPAndREST(t *testing.T) {
	f := newFixture(t)
	f.enable(100)
	_, key := f.issue("Codex")
	call := func(payload string) string {
		t.Helper()
		w := f.request("POST", "/mcp", payload, "application/json", key, nil)
		if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("bad RPC response %d", w.Code)
		}
		return w.Body.String()
	}
	if init := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`); !strings.Contains(init, "2025-06-18") {
		t.Fatal("protocol negotiation")
	}
	if w := f.request("POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, "application/json", key, nil); w.Code != 202 {
		t.Fatal("notification rejected")
	}
	tools := call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	for _, name := range []string{"list", "read", "write", "copy", "delete"} {
		if !strings.Contains(tools, "synccat_"+name) {
			t.Fatal("missing " + name)
		}
	}
	if strings.Contains(tools, "synccat_share") {
		t.Fatal("AI access included admin operation")
	}
	if s := call(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"synccat_write","arguments":{"area":"ai","path":"plan.md","text":"summary"}}}`); !strings.Contains(s, `"isError":false`) {
		t.Fatal("MCP write failed")
	}
	if s := call(`{"jsonrpc":"2.0","id":"read","method":"tools/call","params":{"name":"synccat_read","arguments":{"area":"ai","path":"plan.md"}}}`); !strings.Contains(s, "summary") {
		t.Fatal("MCP read failed")
	}
	if s := call(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"synccat_read","arguments":{"area":"ai","path":"plan.md","space":"B"}}}`); !strings.Contains(s, "-32602") {
		t.Fatal("extra space selector accepted")
	}
	if s := call(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"synccat_write","arguments":{"area":"files","path":"public/report.txt","text":"bad"}}}`); !strings.Contains(s, `"isError":true`) {
		t.Fatal("write escaped AI area")
	}
	for _, secret := range []string{"", key + "x", "bad"} {
		if w := f.request("POST", "/mcp?token="+key, "{}", "application/json", secret, nil); w.Code != 401 {
			t.Fatal("query token accepted")
		}
	}
	if w := f.request("GET", "/ai/v1/file?area=files&path=public/report.txt&space=B", "", "", key, nil); w.Code != 200 || w.Body.String() != "visible-A" {
		t.Fatal("REST changed token scope")
	}
	endpoint := "/ai/v1/file?area=ai&path=raw.bin"
	w := f.request("PUT", endpoint, "\x00\xff", "application/octet-stream", key, nil)
	var entry Entry
	must(t, json.Unmarshal(w.Body.Bytes(), &entry))
	if w.Code != 200 || !isID(entry.Version) || entry.Size != 2 {
		t.Fatal("binary upload")
	}
	if w = f.request("PUT", endpoint, "replacement", "application/octet-stream", key, nil); w.Code != 409 {
		t.Fatal("unconditional overwrite")
	}
	if w = f.request("GET", endpoint, "", "", key, nil); w.Code != 200 || w.Body.String() != "\x00\xff" {
		t.Fatal("binary download")
	}
	if w = f.request("DELETE", endpoint+"&version="+entry.Version, "", "", key, nil); w.Code != 200 {
		t.Fatal("binary delete")
	}
	if w = f.request("GET", endpoint, "", "", key, nil); w.Code == 200 {
		t.Fatal("trash exposed")
	}
}

type zeroes struct{}

func (zeroes) Read(p []byte) (int, error) { clear(p); return len(p), nil }
func (f *fixture) sized(a actor, path string, size int64) (Entry, error) {
	return f.service.put(f.t.Context(), a, path, "", size, io.LimitReader(zeroes{}, size), "")
}

func TestSharingConcurrentQuotaAndLoweredLimit(t *testing.T) {
	f := newFixture(t)
	f.enable(100)
	a, _ := f.issue("Codex")
	big, e := f.sized(a, "main.bin", 95*MB)
	must(t, e)
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, name := range []string{"A.bin", "B.bin"} {
		group.Go(func() { <-start; _, e := f.sized(a, name, 4*MB); results <- e })
	}
	close(start)
	group.Wait()
	close(results)
	accepted, refused := 0, 0
	for e := range results {
		switch {
		case e == nil:
			accepted++
		case errors.Is(e, ErrQuota):
			refused++
		default:
			t.Fatal(e)
		}
	}
	state := f.do(Command{Op: "files"})
	if accepted != 1 || refused != 1 || state.Used != 99*MB || len(state.Entries) != 2 {
		t.Fatal("quota race")
	}
	items, e := os.ReadDir(filepath.Join(f.state, "objects"))
	must(t, e)
	if len(items) != 2 {
		t.Fatal("rejected object published")
	}
	entries, e := os.ReadDir(f.state)
	must(t, e)
	for _, item := range entries {
		if strings.HasPrefix(item.Name(), ".upload-") {
			t.Fatal("uncommitted upload remained")
		}
	}
	victim := f.writeAI(a, "trash.txt", "recycle", "")
	must(t, f.erase(a, victim))
	f.enable(98)
	for _, args := range []Args{{Area: "ai", Path: "new.txt", Text: ""}, {Area: "ai", Path: big.Path, Version: big.Version, Text: "shrink"}} {
		if _, e = f.service.tool(t.Context(), a, "write", args); !errors.Is(e, ErrQuota) {
			t.Fatal("already over quota but write succeeded")
		}
	}
	if _, e = f.service.tool(t.Context(), a, "copy", Args{Area: "files", Path: "public/report.txt", To: "more.txt"}); !errors.Is(e, ErrQuota) {
		t.Fatal("copy over lowered limit")
	}
	if _, e = f.service.Do(t.Context(), Command{Op: "restore", Space: "A", Version: victim.Version, Revision: f.do(Command{Op: "status"}).Revision}, true); !errors.Is(e, ErrQuota) {
		t.Fatal("restore over lowered limit")
	}
	source, _, e := f.service.read(t.Context(), a, Args{Area: "ai", Path: big.Path})
	must(t, e)
	source.Close()
	must(t, f.erase(a, big))
	if v := f.do(Command{Op: "restore", Version: victim.Version}); v.Used != 4*MB+victim.Size || len(v.Trash) != 1 {
		t.Fatal("quota not released on delete")
	}
}

func TestSharingRecycleAndRevisionProtection(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	a, _ := f.issue("DSH")
	v := f.writeAI(a, "Notes/draft.md", "draft", "")
	for _, name := range []string{"notes/new.md", "Notes", "Notes/DRAFT.md", "Notes/draft.md/sub"} {
		if _, e := f.sized(a, name, 1); !errors.Is(e, ErrConflict) {
			t.Errorf("conflicting path accepted %s", name)
		}
	}
	must(t, f.erase(a, v))
	state := f.do(Command{Op: "status"})
	if state.Used != 0 || len(state.Trash) != 1 {
		t.Fatal("bad recycling")
	}
	replacement := f.writeAI(a, v.Path, "replacement", "")
	if _, e := f.service.Do(t.Context(), Command{Space: "A", Revision: state.Revision, Op: "restore", Version: v.Version}, true); !errors.Is(e, ErrConflict) {
		t.Fatal("restore clobbered replacement")
	}
	if f.get(a, v.Path) != "replacement" || len(f.do(Command{Op: "status"}).Trash) != 1 {
		t.Fatal("failed restore lost content")
	}
	must(t, f.erase(a, replacement))
	f.do(Command{Op: "restore", Version: v.Version})
	if e := f.erase(a, v); !errors.Is(e, ErrConflict) {
		t.Fatal("pre-restore version deleted restored file")
	}
	if f.get(a, v.Path) != "draft" {
		t.Fatal("restore bytes")
	}
	f.now = f.now.Add(retention - time.Millisecond)
	f.service.Clean()
	if len(f.do(Command{Op: "status"}).Trash) != 1 {
		t.Fatal("premature cleanup")
	}
	f.now = f.now.Add(time.Millisecond)
	f.service.Clean()
	if len(f.do(Command{Op: "status"}).Trash) != 0 {
		t.Fatal("expired trash visible")
	}
	if _, e := os.Stat(f.service.object(replacement.Version)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("expired bytes retained")
	}
}

type interruptingReader struct {
	run func()
}

func (r interruptingReader) Read(p []byte) (int, error) { r.run(); p[0] = 1; return 1, io.EOF }
func TestSharingRejectsChangedPolicyDuringUpload(t *testing.T) {
	f := newFixture(t)
	f.enable(1)
	a, _ := f.issue("Codex")
	body := interruptingReader{run: func() { f.do(Command{Op: "unbind", ID: a.id}) }}
	if _, e := f.service.put(context.Background(), a, "revoke.bin", "", 1, body, ""); !errors.Is(e, ErrDenied) {
		t.Fatal("revoked upload committed")
	}
	if v := f.do(Command{Op: "files"}); v.Used != 0 || len(v.Entries) > 0 {
		t.Fatal("partial data became visible")
	}
}

func TestSharingEmptyRequiresCurrentTrash(t *testing.T) {
	f := newFixture(t)
	f.enable(100)
	a, _ := f.issue("Codex")
	must(t, f.erase(a, f.writeAI(a, "one.md", "first", "")))
	v := f.do(Command{Op: "status"})
	if len(v.Trash) != 1 || v.TrashVersion == "" {
		t.Fatal("missing confirmation receipt")
	}
	must(t, f.erase(a, f.writeAI(a, "two.md", "later", "")))
	_, e := f.service.Do(t.Context(), Command{Space: "A", Op: "empty", Revision: v.Revision, Version: v.TrashVersion}, true)
	if !errors.Is(e, ErrChanged) {
		t.Fatal("clear-all accepted a stale confirmation")
	}
	v = f.do(Command{Op: "status"})
	if len(v.Trash) != 2 {
		t.Fatal("stale confirmation lost files")
	}
	v = f.do(Command{Op: "empty", Version: v.TrashVersion})
	if len(v.Trash) != 0 || v.TrashVersion != "" {
		t.Fatal("recycle bin not cleared")
	}
}
