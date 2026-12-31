package sharing

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The private object store is outside every Syncthing folder. A write only
// becomes visible when its immutable object has landed AND the catalog commit
// succeeds. Version ids also protect late deletes and same-size overwrites.
func (s *Service) used(space string) (int64, error) {
	var n int64
	if s.db.QueryRow("SELECT COALESCE(SUM(size),0) FROM files WHERE space=? AND deleted=0", space).Scan(&n) != nil {
		return 0, ErrStore
	}
	return n, nil
}
func (s *Service) entries(space string, trash bool) ([]Entry, error) {
	query := "SELECT path,version,size,modified,deleted FROM files WHERE space=? AND deleted=0 ORDER BY path"
	args := []any{space}
	if trash {
		query = "SELECT path,version,size,modified,deleted FROM files WHERE space=? AND deleted>? ORDER BY deleted DESC,version"
		args = append(args, s.now().Add(-retention).UnixMilli())
	}
	rows, e := s.db.Query(query, args...)
	if e != nil {
		return nil, ErrStore
	}
	defer rows.Close()
	result := []Entry{}
	for rows.Next() {
		var v Entry
		if e = rows.Scan(&v.Path, &v.Version, &v.Size, &v.Modified, &v.Deleted); e != nil {
			return nil, ErrStore
		}
		if !isID(v.Version) || !workPath(v.Path) || v.Size < 0 {
			return nil, ErrStore
		}
		result = append(result, v)
	}
	if rows.Err() != nil {
		return nil, ErrStore
	}
	return result, nil
}
func (s *Service) active(space, name string) (Entry, error) {
	var f Entry
	if !ValidPath(name) {
		return f, ErrPath
	}
	e := s.db.QueryRow("SELECT path,version,size,modified FROM files WHERE space=? AND path=? AND deleted=0", space, name).Scan(&f.Path, &f.Version, &f.Size, &f.Modified)
	if errors.Is(e, sql.ErrNoRows) {
		return f, nil
	}
	if e != nil {
		return Entry{}, ErrStore
	}
	if !isID(f.Version) || f.Size < 0 {
		return Entry{}, ErrStore
	}
	return f, nil
}

func (s *Service) object(version string) string { return filepath.Join(s.dir, "objects", version) }
func (s *Service) get(space, name, version string) (*os.File, Entry, error) {
	v, e := s.active(space, name)
	if e != nil || v.Version == "" || version != "" && v.Version != version || !isID(v.Version) {
		return nil, Entry{}, ErrConflict
	}
	objects, e := os.OpenRoot(filepath.Join(s.dir, "objects"))
	if e != nil {
		return nil, Entry{}, ErrStore
	}
	defer objects.Close()
	f, st, e := regular(objects, v.Version)
	if e != nil {
		return nil, Entry{}, ErrStore
	}
	if st.Size() != v.Size {
		f.Close()
		return nil, Entry{}, ErrStore
	}
	return f, v, nil
}

// Reject file/directory collisions and case aliases even on a case-sensitive
// server. The same manifest must be representable in Explorer.
func (s *Service) checkWrite(p policy, name, previous string, size int64) error {
	if !workPath(name) || size < 0 {
		return ErrPath
	}
	used, e := s.used(p.Space)
	if e != nil {
		return e
	}
	old, e := s.active(p.Space, name)
	if e != nil {
		return e
	}
	if old.Version != previous {
		return ErrConflict
	}
	if used > p.Limit || size > p.Limit-used+old.Size {
		return ErrQuota
	}
	if previous != "" {
		return nil
	}
	return s.freePath(p.Space, name, "")
}

func (s *Service) freePath(space, name, except string) error {
	rows, e := s.db.Query("SELECT path FROM files WHERE space=? AND deleted=0 AND path<>?", space, except)
	if e != nil {
		return ErrStore
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if rows.Scan(&other) != nil {
			return ErrStore
		}
		if pathCollision(name, other) {
			return ErrConflict
		}
	}
	if rows.Err() != nil {
		return ErrStore
	}
	return nil
}

// Match every path component, not just entire filenames. e.g. Doc/a
// and doc/b would make two different directory trees on Linux and one on NTFS.
func pathCollision(a, b string) bool {
	for {
		left, ar, moreA := strings.Cut(a, "/")
		right, br, moreB := strings.Cut(b, "/")
		if !strings.EqualFold(left, right) {
			return false
		}
		if left != right || !moreA || !moreB {
			return true
		}
		a, b = ar, br
	}
}

func (s *Service) put(ctx context.Context, who actor, name, previous string, size int64, body io.Reader, source string) (Entry, error) {
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		return Entry{}, ErrBusy
	}
	var original os.FileInfo
	if source != "" {
		f, ok := body.(*os.File)
		if !ok {
			return Entry{}, ErrInput
		}
		st, e := f.Stat()
		if e != nil || st.Size() != size {
			return Entry{}, ErrChanged
		}
		original = st
	}
	s.mu.Lock()
	p, e := s.actorPolicy(ctx, who, true)
	revision := p.Revision
	if e == nil {
		e = s.checkWrite(p, name, previous, size)
	}
	s.mu.Unlock()
	if e != nil {
		return Entry{}, e
	}
	tmp, e := os.CreateTemp(s.dir, ".upload-*")
	if e != nil {
		return Entry{}, ErrStore
	}
	defer os.Remove(tmp.Name())
	copied, e := io.Copy(tmp, io.LimitReader(body, size+1))
	if e == nil && copied == size {
		e = tmp.Sync()
	}
	closeErr := tmp.Close()
	if e != nil || copied != size || closeErr != nil || ctx.Err() != nil {
		return Entry{}, ErrStore
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Never hold the policy lock while receiving an untrusted request body.
	p, e = s.actorPolicy(ctx, who, true)
	if e != nil {
		return Entry{}, e
	}
	// An AI request may not continue across an authorization change.
	if who.device == nil && p.Revision != revision {
		return Entry{}, ErrChanged
	}
	if source != "" {
		root, rel, e := s.ordinary(ctx, p, source)
		if e != nil {
			return Entry{}, ErrDenied
		}
		current, info, e := regular(root, rel)
		root.Close()
		if e != nil {
			return Entry{}, ErrDenied
		}
		current.Close()
		if !os.SameFile(original, info) || info.Size() != size || !original.ModTime().Equal(info.ModTime()) {
			return Entry{}, ErrChanged
		}
	}
	if e = s.checkWrite(p, name, previous, size); e != nil {
		return Entry{}, e
	}
	v := Entry{Path: name, Version: randomID(), Size: size, Modified: s.now().UnixMilli()}
	if os.Rename(tmp.Name(), s.object(v.Version)) != nil || !syncObjects(s.dir) {
		return Entry{}, ErrStore
	}
	if previous == "" {
		_, e = s.db.Exec("INSERT INTO files(space,path,version,size,modified) VALUES(?,?,?,?,?)", p.Space, name, v.Version, size, v.Modified)
	} else {
		_, e = s.db.Exec("UPDATE files SET version=?,size=?,modified=? WHERE version=? AND space=? AND deleted=0", v.Version, size, v.Modified, previous, p.Space)
	}
	if e != nil {
		// Defer collecting an unreferenced object until commit state is known.
		return Entry{}, ErrStore
	}
	if previous != "" {
		_ = os.Remove(s.object(previous))
	}
	return v, nil
}

// A private device rename consumes no extra quota. Give the result a
// fresh revision so a delayed delete for the old name cannot match it.
func (s *Service) move(ctx context.Context, who actor, name, to, version string) (Entry, error) {
	if who.device == nil || !workPath(name) || !workPath(to) || !isID(version) || name == to {
		return Entry{}, ErrInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.actorPolicy(ctx, who, true)
	if e != nil {
		return Entry{}, e
	}
	old, e := s.active(p.Space, name)
	if e != nil || old.Version != version {
		return Entry{}, ErrConflict
	}
	used, e := s.used(p.Space)
	if e != nil {
		return Entry{}, e
	}
	if used > p.Limit {
		return Entry{}, ErrQuota
	}
	if e = s.freePath(p.Space, to, name); e != nil {
		return Entry{}, e
	}
	next := Entry{Path: to, Version: randomID(), Size: old.Size, Modified: s.now().UnixMilli()}
	st, e := os.Lstat(s.object(version))
	if e != nil || !st.Mode().IsRegular() || st.Size() != old.Size || os.Link(s.object(version), s.object(next.Version)) != nil || !syncObjects(s.dir) {
		return Entry{}, ErrStore
	}
	result, e := s.db.Exec("UPDATE files SET path=?,version=?,modified=? WHERE space=? AND version=? AND deleted=0", to, next.Version, next.Modified, p.Space, version)
	if e != nil {
		return Entry{}, ErrStore
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return Entry{}, ErrConflict
	}
	_ = os.Remove(s.object(version))
	return next, nil
}

func (s *Service) remove(space, name, version string) error {
	v, e := s.active(space, name)
	if e != nil || version == "" || v.Version != version {
		return ErrConflict
	}
	_, e = s.db.Exec("UPDATE files SET deleted=? WHERE version=? AND space=? AND deleted=0", s.now().UnixMilli(), version, space)
	if e != nil {
		return ErrStore
	}
	return nil
}

// Device and AI deletes do not change the administration revision. A
// clear-all confirmation must cover exactly the visible set, including
// when another client deletes a file while the dialog is open.
func trashReceipt(entries []Entry) string {
	if len(entries) == 0 {
		return ""
	}
	var ids strings.Builder
	for _, v := range entries {
		ids.WriteString(v.Version)
	}
	return digest(ids.String())
}

// Recycle and the control revision are committed together. This preserves
// the original and its trash entry on any failed restore or metadata write.
func (s *Service) recycle(p policy, c Command) error {
	commit := func(query string, args ...any) error {
		tx, e := s.db.Begin()
		if e != nil {
			return ErrStore
		}
		defer tx.Rollback()
		result, e := tx.Exec(query, args...)
		if e != nil {
			return ErrStore
		}
		if n, e := result.RowsAffected(); e != nil || (c.Op != "empty" && n != 1) {
			return ErrChanged
		}
		if saveRule(tx, p) != nil || tx.Commit() != nil {
			return ErrStore
		}
		return nil
	}
	if c.Op == "empty" {
		entries, e := s.entries(p.Space, true)
		if e != nil {
			return e
		}
		if c.Version == "" || c.Version != trashReceipt(entries) {
			return ErrChanged
		}
		if e = commit("DELETE FROM files WHERE space=? AND deleted>0", p.Space); e != nil {
			return ErrStore
		}
		for _, f := range entries {
			_ = os.Remove(s.object(f.Version))
		}
		return nil
	}
	if !isID(c.Version) {
		return ErrPath
	}
	var v Entry
	e := s.db.QueryRow("SELECT path,size,deleted FROM files WHERE space=? AND version=? AND deleted>0", p.Space, c.Version).Scan(&v.Path, &v.Size, &v.Deleted)
	if e != nil || v.Deleted <= s.now().Add(-retention).UnixMilli() {
		return ErrChanged
	}
	if c.Op == "purge" {
		if e = commit("DELETE FROM files WHERE space=? AND version=? AND deleted>0", p.Space, c.Version); e != nil {
			return ErrStore
		}
		_ = os.Remove(s.object(c.Version))
		return nil
	}
	if e = s.checkWrite(p, v.Path, "", v.Size); e != nil {
		return e
	}
	// A restore is a new revision. A stale device delete for the pre-trash
	// revision must not be able to remove this file a second time.
	next := randomID()
	info, e := os.Lstat(s.object(c.Version))
	if e != nil || !info.Mode().IsRegular() || info.Size() != v.Size || os.Link(s.object(c.Version), s.object(next)) != nil || !syncObjects(s.dir) {
		return ErrStore
	}
	e = commit("UPDATE files SET deleted=0,version=?,modified=? WHERE space=? AND version=? AND deleted>0", next, s.now().UnixMilli(), p.Space, c.Version)
	if e != nil {
		return e
	}
	_ = os.Remove(s.object(c.Version))
	return nil
}

// A successful SQLite commit must never point to a blob whose directory
// entry was lost. Linux is the supported server platform.
func syncObjects(dir string) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	d, e := os.Open(filepath.Join(dir, "objects"))
	if e != nil {
		return false
	}
	defer d.Close()
	return d.Sync() == nil
}

func (s *Service) sweepUploads() {
	items, _ := os.ReadDir(s.dir)
	for _, item := range items {
		if strings.HasPrefix(item.Name(), ".upload-") {
			if info, err := item.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(s.dir, item.Name()))
			}
		}
	}
}
