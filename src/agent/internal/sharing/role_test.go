package sharing

import (
	"context"
	"os"
	"testing"
)

func TestRevokeHost(t *testing.T) {
	s, e := Open(t.TempDir(), Source{Root: func(context.Context, string) (*os.Root, error) { return nil, ErrDenied }})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := policy{Space: "docs", Revision: 4, Limit: DefaultLimit, AI: true, Area: true, Created: true, Link: &link{ID: randomID()}, Clients: []client{{ID: randomID()}}}
	if e = s.save(p); e != nil {
		t.Fatal(e)
	}
	i, e := s.Impact()
	if e != nil || len(i.Spaces) != 1 || i.Links != 1 || i.Clients != 1 {
		t.Fatal(i, e)
	}
	if e = s.RevokeHost(); e != nil {
		t.Fatal(e)
	}
	r, e := s.rule("docs")
	if e != nil || r.Link != nil || len(r.Clients) != 0 || r.AI || r.Area || !r.Created || r.Revision != 5 {
		t.Fatal("grants or data", e)
	}
}
