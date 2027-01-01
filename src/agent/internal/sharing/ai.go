package sharing

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

func credential(space, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(space)) + "." + id + "." + randomID()
}

type actor struct {
	space, id, hash string
	areaID          string
	// Only the authenticated device transport can supply this callback.
	device func(context.Context) bool
}

func parseCredential(code string) (actor, error) {
	if len(code) > 512 {
		return actor{}, ErrDenied
	}
	fields := strings.Split(code, ".")
	if len(fields) != 3 || len(fields[1]) != 43 || len(fields[2]) != 43 {
		return actor{}, ErrDenied
	}
	b, e := base64.RawURLEncoding.DecodeString(fields[0])
	if e != nil || len(b) == 0 || len(b) > 256 {
		return actor{}, ErrDenied
	}
	return actor{space: string(b), id: fields[1], hash: digest(code)}, nil
}

func (s *Service) bind(ctx context.Context, code string) (key string, err error) {
	a, e := parseCredential(code)
	if e != nil {
		return "", e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.rule(a.space)
	if e != nil || !p.AI || !inScope(ctx, a.space) {
		return "", ErrDenied
	}
	defer func() { s.audit(a.space, "bind", err == nil) }()
	for i, c := range p.Clients {
		if c.ID != a.id || c.Bound > 0 || c.Deadline <= s.now().UnixMilli() || subtle.ConstantTimeCompare([]byte(a.hash), []byte(c.InviteHash)) != 1 {
			continue
		}
		root, identity, e := s.root(ctx, a.space)
		if e != nil {
			return "", ErrDenied
		}
		root.Close()
		if identity != p.Root {
			return "", ErrDenied
		}
		key = credential(a.space, c.ID)
		c.KeyHash = digest(key)
		c.InviteHash = ""
		c.Bound = s.now().UnixMilli()
		c.Deadline = 0
		p.Clients[i] = c
		p.Revision++
		if e = s.save(p); e != nil {
			return "", e
		}
		return key, nil
	}
	return "", ErrDenied
}

func (s *Service) actorPolicy(ctx context.Context, a actor, area bool) (policy, error) {
	p, e := s.rule(a.space)
	if e != nil || p.Root == "" || !inScope(ctx, a.space) {
		return policy{}, ErrDenied
	}
	if a.device != nil {
		if !p.Created || a.areaID != "" && a.areaID != p.AreaID || !a.device(ctx) {
			return policy{}, ErrDenied
		}
	} else if !p.AI || area && !p.Area || !slices.ContainsFunc(p.Clients, func(c client) bool {
		return c.ID == a.id && c.Bound > 0 && subtle.ConstantTimeCompare([]byte(a.hash), []byte(c.KeyHash)) == 1
	}) {
		return policy{}, ErrDenied
	}
	root, id, e := s.root(ctx, p.Space)
	if e != nil {
		return policy{}, ErrDenied
	}
	root.Close()
	if id != p.Root {
		return policy{}, ErrDenied
	}
	return p, nil
}

type Args struct {
	Area    string `json:"area"`
	Path    string `json:"path"`
	To      string `json:"to"`
	Text    string `json:"text"`
	Version string `json:"version"`
}

func (s *Service) ordinary(ctx context.Context, p policy, name string) (*os.Root, string, error) {
	if !ValidPath(name) {
		return nil, "", ErrDenied
	}
	root, id, e := s.root(ctx, p.Space)
	if e != nil {
		return nil, "", ErrDenied
	}
	defer root.Close()
	if id != p.Root {
		return nil, "", ErrDenied
	}
	for _, t := range p.Read {
		if name == t.Path || strings.HasPrefix(name, t.Path+"/") {
			d, e := pinned(root, t)
			if e != nil {
				return nil, "", ErrDenied
			}
			return d, strings.TrimPrefix(strings.TrimPrefix(name, t.Path), "/"), nil
		}
	}
	return nil, "", ErrDenied
}

func (s *Service) listing(ctx context.Context, p policy, args Args) ([]Entry, error) {
	if args.Area == "files" {
		if args.Path == "" {
			result := []Entry{}
			for _, t := range p.Read {
				d, _, e := s.ordinary(ctx, p, t.Path)
				if e == nil {
					d.Close()
					result = append(result, Entry{Path: t.Path, Directory: true})
				}
			}
			return result, nil
		}
		r, rel, e := s.ordinary(ctx, p, args.Path)
		if e != nil {
			return nil, e
		}
		defer r.Close()
		entries, e := list(r, rel, false)
		for i := range entries {
			entries[i].Path = path.Join(args.Path, path.Base(entries[i].Path))
		}
		return entries, e
	}
	if args.Area != "ai" || args.Path != "" && !ValidPath(args.Path) {
		return nil, ErrPath
	}
	entries, e := s.entries(p.Space, false)
	if e != nil {
		return nil, e
	}
	prefix := args.Path
	if prefix != "" {
		prefix += "/"
	}
	seen := map[string]bool{}
	result := []Entry{}
	for _, f := range entries {
		if !strings.HasPrefix(f.Path, prefix) {
			continue
		}
		name, _, folder := strings.Cut(strings.TrimPrefix(f.Path, prefix), "/")
		if folder {
			if seen[name] {
				continue
			}
			seen[name] = true
			f = Entry{Path: prefix + name, Directory: true}
		}
		result = append(result, f)
	}
	return result, nil
}

func (s *Service) read(ctx context.Context, a actor, args Args) (*os.File, Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.actorPolicy(ctx, a, args.Area != "files")
	if e != nil {
		return nil, Entry{}, e
	}
	if args.Area == "ai" {
		return s.get(p.Space, args.Path, args.Version)
	}
	if args.Area != "files" || a.device != nil {
		return nil, Entry{}, ErrDenied
	}
	root, rel, e := s.ordinary(ctx, p, args.Path)
	if e != nil {
		return nil, Entry{}, e
	}
	defer root.Close()
	f, st, e := regular(root, rel)
	if e != nil {
		return nil, Entry{}, ErrPath
	}
	return f, Entry{Path: args.Path, Size: st.Size(), Modified: st.ModTime().UnixMilli()}, nil
}

const textLimit = 1 << 20

func (s *Service) tool(ctx context.Context, a actor, op string, args Args) (value any, err error) {
	switch op {
	case "list":
		s.mu.Lock()
		defer s.mu.Unlock()
		p, e := s.actorPolicy(ctx, a, args.Area != "files")
		if e != nil {
			return nil, e
		}
		return s.listing(ctx, p, args)
	case "read":
		f, v, e := s.read(ctx, a, args)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, textLimit+1))
		if e != nil || len(b) > textLimit || !utf8.Valid(b) {
			return nil, ErrInput
		}
		return map[string]any{"file": v, "text": string(b)}, nil
	case "copy":
		if args.Area != "files" {
			return nil, ErrDenied
		}
		f, v, e := s.read(ctx, a, args)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		// Recheck the source permission after streaming the copy to staging.
		return s.put(ctx, a, args.To, args.Version, v.Size, f, args.Path)
	case "write":
		if args.Area != "ai" || len(args.Text) > textLimit {
			return nil, ErrDenied
		}
		return s.put(ctx, a, args.Path, args.Version, int64(len(args.Text)), strings.NewReader(args.Text), "")
	case "delete":
		if args.Area != "ai" {
			return nil, ErrDenied
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		p, e := s.actorPolicy(ctx, a, true)
		if e != nil {
			return nil, e
		}
		return map[string]bool{"recycled": true}, s.remove(p.Space, args.Path, args.Version)
	}
	return nil, ErrInput
}
