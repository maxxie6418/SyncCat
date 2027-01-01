package webadmin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNodeRoleLifecycle(t *testing.T) {
	t.Setenv("SYNCCAT_SHARING_LAN", "0")
	for _, desktop := range []bool{false, true} {
		c := &Console{State: t.TempDir(), Gate: make(chan struct{}, 1)}
		now := time.Now()
		start := func() *NodeRoles {
			c.InitRoles(t.Context(), "", desktop)
			n := c.Roles
			n.credentials = &auth{}
			n.now = func() time.Time { return now }
			n.Restore()
			return n
		}
		n := start()
		if v, e := n.view(); e != nil || v.Role != "normal" || n.host != nil {
			t.Fatal(v, e)
		}
		for _, target := range []string{"service", "normal", "service"} {
			v, e := n.control("owner", RoleRequest{Op: "preview", Target: target})
			if e != nil || v.Ticket == "" {
				t.Fatal(v, e)
			}
			q := RoleRequest{Op: "commit", Ticket: v.Ticket, Accepted: true, Target: target, Username: "tester", Password: "testRole1234"}
			now = now.Add(2999 * time.Millisecond)
			if _, e = n.control("owner", q); e == nil {
				t.Fatal("early")
			}
			now = now.Add(time.Millisecond)
			if _, e = n.control("other", q); e == nil {
				t.Fatal("other session")
			}
			q.Accepted = false
			if _, e = n.control("owner", q); e == nil {
				t.Fatal("unchecked")
			}
			q.Accepted = true
			v, e = n.control("owner", q)
			if e != nil || v.Role != target {
				t.Fatal(target, v, e)
			}
			if _, e = n.control("owner", q); e == nil {
				t.Fatal("replay")
			}
			n.Close()
			n = start()
			if v, e = n.view(); e != nil || v.Role != target {
				t.Fatal("restore", v, e)
			}
		}
		n.Close()
		if e := os.WriteFile(filepath.Join(c.State, "node-role"), []byte("closing"), 0600); e != nil {
			t.Fatal(e)
		}
		n = start()
		if v, e := n.view(); e != nil || v.Role != "normal" {
			t.Fatal("interrupted", v, e)
		}
		n.Close()
	}
}
func TestNodeRoleCorruptState(t *testing.T) {
	c := &Console{State: t.TempDir()}
	if e := os.WriteFile(filepath.Join(c.State, "node-role"), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	c.InitRoles(t.Context(), "", false)
	c.Roles.Restore()
	if c.Roles.host != nil || c.Roles.problem == "" {
		t.Fatal("must fail closed")
	}
}
