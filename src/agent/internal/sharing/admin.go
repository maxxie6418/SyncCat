package sharing

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// Command is used by the authenticated management transports. No public
// route dispatches Command. Revision is an optimistic concurrency check.
type Command struct {
	// Only the trusted Web adapter may restrict new directory grants.
	NoNewGrants bool              `json:"-"`
	Pins        map[string]string `json:"pins,omitempty"`
	Op          string            `json:"op"`
	Space       string            `json:"space"`
	Revision    int64             `json:"revision,omitempty"`
	RequestID   string            `json:"requestId,omitempty"`
	Path        string            `json:"path,omitempty"`
	Password    string            `json:"password,omitempty"`
	Days        int               `json:"days,omitempty"`
	Permanent   bool              `json:"permanent,omitempty"`
	Expected    string            `json:"expected,omitempty"`
	AI          bool              `json:"ai,omitempty"`
	Area        bool              `json:"area,omitempty"`
	Read        []string          `json:"read,omitempty"`
	LimitMB     int64             `json:"limitMB,omitempty"`
	Name        string            `json:"name,omitempty"`
	ID          string            `json:"id,omitempty"`
	Version     string            `json:"version,omitempty"`
}

type Binding struct {
	Name     string `json:"name"`
	ID       string `json:"id"`
	Bound    int64  `json:"bound,omitempty"`
	Deadline int64  `json:"deadline,omitempty"`
}
type View struct {
	Selected     string    `json:"selected,omitempty"`
	Space        string    `json:"space"`
	Revision     int64     `json:"revision"`
	Admin        bool      `json:"admin"`
	Hosted       bool      `json:"hosted"`
	Restored     bool      `json:"restored,omitempty"`
	NeedsReset   bool      `json:"needsReset,omitempty"`
	LinkState    string    `json:"linkState"`
	Directory    string    `json:"directory,omitempty"`
	LinkID       string    `json:"linkId,omitempty"`
	Expires      int64     `json:"expires,omitempty"`
	AI           bool      `json:"ai"`
	Area         bool      `json:"area"`
	Created      bool      `json:"created"`
	Read         []string  `json:"read"`
	Invalid      []string  `json:"invalid,omitempty"`
	Limit        int64     `json:"limit"`
	Used         int64     `json:"used"`
	Clients      []Binding `json:"clients,omitempty"`
	Invitation   string    `json:"invitation,omitempty"`
	Entries      []Entry   `json:"entries,omitempty"`
	TrashVersion string    `json:"trashVersion,omitempty"`
	Trash        []Entry   `json:"trash,omitempty"`
	History      []Event   `json:"history,omitempty"`
}

func (c Command) Inspect() bool { return c.Op == "status" || c.Op == "directories" || c.Op == "files" }
func (s *Service) Do(ctx context.Context, c Command, admin bool) (out View, err error) {
	if c.Op != "status" && !admin {
		return out, ErrVerify
	}
	r, rootID, e := s.root(ctx, c.Space)
	if e != nil {
		return out, e
	}
	defer r.Close()
	var hash []byte
	if c.Op == "share" {
		if len(c.Password) > 72 || strings.TrimSpace(c.Password) == "" || !utf8.ValidString(c.Password) {
			return out, ErrInput
		}
		hash, e = bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
		if e != nil {
			return out, ErrInput
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.rule(c.Space)
	if e != nil {
		return out, e
	}
	mismatch := p.Root != "" && p.Root != rootID
	if mismatch {
		if c.Op == "status" {
			return View{Space: p.Space, Revision: p.Revision, Admin: admin, Read: []string{}, LinkState: "off", Limit: p.Limit, NeedsReset: true, Restored: p.Root == "quarantined"}, nil
		}
		if c.Op != "reset" {
			return out, ErrChanged
		}
	} else if c.Op == "reset" {
		return out, ErrInput
	}
	var invitation string
	duplicate := (c.Op == "share" || c.Op == "revoke") && p.LastRequest != "" && p.LastRequest == c.RequestID && p.LastOp == c.Op && c.Revision == p.Revision-1
	if !c.Inspect() && !duplicate {
		if c.Revision != p.Revision {
			return out, ErrChanged
		}
		if c.RequestID != "" && !isID(c.RequestID) {
			return out, ErrInput
		}
		switch c.Op {
		case "reset":
			p = policy{Space: c.Space, Limit: p.Limit, Revision: p.Revision}
		case "share":
			if c.Days < 0 || c.Days > 36500 || !ValidPath(c.Path) {
				return out, ErrInput
			}
			target, pinErr := pin(r, c.Path)
			if c.Expected != "" {
				if len(c.Expected) > 128 || s.src.DirectoryVersion == nil {
					return out, ErrInput
				}
				switch {
				case errors.Is(pinErr, ErrWaiting):
					target = Target{Path: c.Path, Expected: c.Expected}
				case pinErr != nil:
					return out, pinErr
				default:
					// Syncthing may create the folder before updating its local
					// index. Remember its identity while waiting for that update.
					switch s.src.DirectoryVersion(ctx, c.Space, c.Path) {
					case "":
						target.Expected = c.Expected
					case c.Expected:
					default:
						return out, ErrChanged
					}
				}
			} else if pinErr != nil {
				return out, pinErr
			}
			if wanted := c.Pins[c.Path]; wanted != "" && (target.Identity == "" || wanted != target.proof(c.Space)) {
				return out, ErrChanged
			}
			id := randomID()
			// A paired desktop can prepare the URL while its verified session
			// waits for delivery. Never reuse a revoked or replaced link ID.
			if c.ID != "" {
				if !isID(c.ID) || !isID(c.RequestID) || c.ID != PendingLink(c.RequestID, c.Space, c.Revision) {
					return out, ErrInput
				}
				id = c.ID
			}
			l := &link{ID: id, Target: target, Password: hash}
			if !c.Permanent {
				if c.Days == 0 {
					c.Days = 7
				}
				l.Expires = s.now().Add(time.Duration(c.Days) * 24 * time.Hour).UnixMilli()
			}
			p.Link = l
		case "revoke":
			p.Link = nil
		case "ai":
			if c.LimitMB < 1 || c.LimitMB > 1_000_000 || len(c.Read) > 128 {
				return out, ErrInput
			}
			targets := []Target{}
			for _, name := range c.Read {
				if slices.ContainsFunc(targets, func(t Target) bool { return strings.EqualFold(t.Path, name) }) {
					return out, ErrInput
				}
				old := slices.IndexFunc(p.Read, func(t Target) bool { return t.Path == name })
				// Saving an unrelated setting cannot renew a replaced directory.
				if old >= 0 && c.Pins[name] == "" {
					targets = append(targets, p.Read[old])
					continue
				}
				if c.NoNewGrants {
					return out, ErrDenied
				}
				t, e := pin(r, name)
				if e != nil {
					return out, e
				}
				if wanted := c.Pins[name]; wanted != "" && wanted != t.proof(c.Space) {
					return out, ErrChanged
				}
				targets = append(targets, t)
			}
			p.AI, p.Area, p.Read, p.Limit = c.AI, c.Area, targets, c.LimitMB*MB
			if c.Area && !p.Created {
				p.AreaID = randomID()
				p.Created = true
			}
		case "invite":
			name := strings.TrimSpace(c.Name)
			if !p.AI || name == "" || len(name) > 96 || strings.ContainsFunc(name, unicode.IsControl) {
				return out, ErrInput
			}
			p.Clients = slices.DeleteFunc(p.Clients, func(a client) bool { return a.Bound == 0 && a.Deadline <= s.now().UnixMilli() })
			if len(p.Clients) >= 64 {
				return out, ErrInput
			}
			id := randomID()
			invitation = credential(c.Space, id)
			p.Clients = append(p.Clients, client{ID: id, Name: name, InviteHash: digest(invitation), Deadline: s.now().Add(15 * time.Minute).UnixMilli()})
		case "unbind":
			before := len(p.Clients)
			p.Clients = slices.DeleteFunc(p.Clients, func(a client) bool { return a.ID == c.ID })
			if len(p.Clients) == before {
				return out, ErrChanged
			}
		case "restore", "purge", "empty":
			if !p.Created {
				return out, ErrDenied
			}

		default:
			return out, ErrInput
		}
		p.Root = rootID
		p.Revision++
		p.LastRequest, p.LastOp = c.RequestID, c.Op
		switch c.Op {
		case "restore", "purge", "empty":
			e = s.recycle(p, c)
		default:
			e = s.save(p)
		}
		if e != nil {
			return out, e
		}
		s.audit(c.Space, c.Op, true)
	}
	out, e = s.view(ctx, r, p, admin)
	if e != nil {
		return View{}, e
	}
	out.Invitation = invitation
	switch c.Op {
	case "directories":
		selection, err := DirectoryView(r, c.Space, c.Path)
		if err != nil {
			return View{}, err
		}
		out.Entries, out.Selected = selection.Entries, selection.Selected
	case "files":
		if p.Created {
			out.Entries, e = s.entries(c.Space, false)
		}
	}
	return out, e
}

func (s *Service) checkLink(ctx context.Context, root *os.Root, p *policy) (string, *os.Root) {
	l := p.Link
	if l == nil {
		return "off", nil
	}
	if l.Invalid {
		return "changed", nil
	}
	if l.Expires > 0 && l.Expires <= s.now().UnixMilli() {
		return "expired", nil
	}
	if l.Target.Expected != "" {
		if s.src.DirectoryVersion == nil {
			return "changed", nil
		}
		t, e := pin(root, l.Target.Path)
		if errors.Is(e, ErrWaiting) && l.Target.Identity == "" {
			return "waiting", nil
		}
		if e != nil || l.Target.Identity != "" && t.Identity != l.Target.Identity {
			l.Invalid = true
		} else {
			switch s.src.DirectoryVersion(ctx, p.Space, l.Target.Path) {
			case "":
				if l.Target.Identity == "" {
					l.Target.Identity = t.Identity
					if s.save(*p) != nil {
						return "changed", nil
					}
				}
				return "waiting", nil
			case l.Target.Expected:
				l.Target = t
			default:
				l.Invalid = true
			}
		}
		if s.save(*p) != nil || l.Invalid {
			return "changed", nil
		}
	}
	grant, err := pinned(root, l.Target)
	if err != nil {
		l.Invalid = true
		_ = s.save(*p)
		return "changed", nil
	}
	return "active", grant
}

func (s *Service) view(ctx context.Context, r *os.Root, p policy, admin bool) (View, error) {
	state, dir := s.checkLink(ctx, r, &p)
	if dir != nil {
		dir.Close()
	}
	v := View{Space: p.Space, Hosted: p.Root != "", Revision: p.Revision, Admin: admin, AI: p.AI, Area: p.Area, Created: p.Created, Limit: p.Limit, LinkState: state, Read: []string{}}
	if admin && p.Link != nil {
		v.Directory = p.Link.Target.Path
		v.Expires = p.Link.Expires
		if state == "waiting" || state == "active" {
			v.LinkID = p.Link.ID
		}
	}
	for _, target := range p.Read {
		if !admin {
			break
		}
		v.Read = append(v.Read, target.Path)
		if d, e := pinned(r, target); e != nil {
			v.Invalid = append(v.Invalid, target.Path)
		} else {
			d.Close()
		}
	}
	var e error
	v.Used, e = s.used(p.Space)
	if e != nil {
		return View{}, e
	}
	if admin {
		for _, a := range p.Clients {
			if a.Bound > 0 || a.Deadline > s.now().UnixMilli() {
				v.Clients = append(v.Clients, Binding{a.Name, a.ID, a.Bound, a.Deadline})
			}
		}
		v.Trash, e = s.entries(p.Space, true)
		v.TrashVersion = trashReceipt(v.Trash)
		v.History = s.history(p.Space)
	}
	return v, e
}
