package syncthing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var errArchiveRoot = errors.New("版本目录不可用。请选择已挂载、可写且与同步空间和应用数据分离的已有目录。")
var errArchiveConflict = errors.New("目录与现有或历史归档重叠。请选择独立的目录。")

func archiveLeaf(space string) string {
	return fmt.Sprintf(".synccat-history-%x", sha256.Sum256([]byte(space)))
}

// Claims survive policy changes so that moving a sync root cannot accidentally
// publish old versions. No user directory is traversed or automatically moved.
func (m *Manager) checkArchiveOverlap(p string) error {
	if inArchiveDirectory(p) {
		return errArchiveConflict
	}
	if m.root == "" {
		return nil
	}
	claims := filepath.Join(m.root, "archive-locations")
	entries, e := os.ReadDir(claims)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return errArchiveRoot
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".path") {
			continue
		}
		raw, e := os.ReadFile(filepath.Join(claims, entry.Name()))
		if e != nil || !filepath.IsAbs(string(raw)) {
			return errArchiveRoot
		}
		if overlap(string(raw), p) {
			return errArchiveConflict
		}
	}
	return nil
}

func inArchiveDirectory(p string) bool {
	for _, name := range strings.Split(filepath.ToSlash(p), "/") {
		if strings.HasPrefix(strings.ToLower(name), ".synccat-history-") {
			return true
		}
	}
	return false
}

func (m *Manager) archiveBase(value string) (string, error) {
	var dir string
	if m.spaceRoot != "" {
		switch value {
		case "default":
			dir = m.spaceRoot
		case "nas":
			dir = m.nasSpaceRoot
		default:
			return "", errArchiveRoot
		}
	} else {
		if filepath.Dir(value) == value || strings.HasPrefix(value, `\\`) {
			return "", errArchiveRoot
		}
		dir = value
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || overlap(dir, m.root) {
		return "", errArchiveRoot
	}
	for p := dir; filepath.Dir(p) != p; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || isRevertLink(info) {
			return "", errArchiveRoot
		}
	}
	actual, err := filepath.EvalSymlinks(dir)
	// Windows may normalize case in EvalSymlinks. Keep the configured
	// spelling for the policy round trip, but reject a change of location.
	rel, relErr := filepath.Rel(actual, dir)
	if err != nil || relErr != nil || rel != "." || overlap(actual, m.root) {
		return "", errArchiveRoot
	}
	return dir, nil
}

func (m *Manager) archiveChoice(space string, v Versioning) (string, bool) {
	if v.FSPath == "" {
		return "", true
	}
	home := filepath.Dir(v.FSPath)
	base := filepath.Dir(home)
	if filepath.Join(base, archiveLeaf(space), "versions") != v.FSPath {
		return "", false
	}
	if m.spaceRoot != "" {
		switch base {
		case m.spaceRoot:
			return "default", true
		case m.nasSpaceRoot:
			return "nas", true
		default:
			return "", false
		}
	}
	return base, filepath.IsAbs(base)
}

func claimPath(home string) string { return fmt.Sprintf("%x.path", sha256.Sum256([]byte(home))) }

func (m *Manager) archiveLocation(ctx context.Context, space, value string, create bool) (string, error) {
	if value == "" {
		return "", nil
	}
	base, e := m.archiveBase(value)
	if e != nil {
		return "", e
	}
	leaf := archiveLeaf(space)
	home := filepath.Join(base, leaf)
	if inArchiveDirectory(base) {
		return "", errArchiveConflict
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if create {
		all, e := m.spaces(ctx, false)
		if e != nil {
			return "", e
		}
		found := false
		for _, s := range all {
			if s.ID == space {
				found = true
			}
			if overlap(home, spaceDirectory(s)) {
				return "", errArchiveConflict
			}
		}
		if !found {
			return "", errArchiveRoot
		}
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		return "", errArchiveRoot
	}
	defer root.Close()
	history := filepath.Join(m.root, "archive-locations")
	claim := filepath.Join(history, claimPath(home))
	created, committed := false, false
	defer func() {
		if !created || committed {
			return
		}
		// Remove only entries created here. Never recursively touch older versions.
		_ = root.Remove(filepath.Join(leaf, "owner"))
		_ = root.Remove(filepath.Join(leaf, "actions"))
		_ = root.Remove(filepath.Join(leaf, "versions"))
		_ = root.Remove(leaf)
	}()
	if create {
		if e = os.MkdirAll(history, 0700); e != nil {
			return "", errArchiveRoot
		}
		if _, err := os.Stat(claim); errors.Is(err, os.ErrNotExist) {
			if e = root.Mkdir(leaf, 0700); e != nil {
				return "", errArchiveRoot
			}
			created = true
			if e = root.Mkdir(filepath.Join(leaf, "versions"), 0700); e != nil {
				return "", errArchiveRoot
			}
			if e = root.Mkdir(filepath.Join(leaf, "actions"), 0700); e != nil {
				return "", errArchiveRoot
			}
			if e = root.WriteFile(filepath.Join(leaf, "owner"), []byte(leaf), 0600); e != nil {
				return "", errArchiveRoot
			}
		}
	}
	if !created {
		path, e := os.ReadFile(claim)
		if e != nil || string(path) != home {
			return "", errArchiveRoot
		}
	}
	for _, child := range []string{"", "versions", "actions"} {
		info, e := root.Lstat(filepath.Join(leaf, child))
		if e != nil || !info.IsDir() || isRevertLink(info) {
			return "", errArchiveRoot
		}
	}
	owner, e := root.Lstat(filepath.Join(leaf, "owner"))
	if e != nil || !owner.Mode().IsRegular() || isRevertLink(owner) || owner.Size() != int64(len(leaf)) {
		return "", errArchiveRoot
	}
	marker, e := root.ReadFile(filepath.Join(leaf, "owner"))
	if e != nil || string(marker) != leaf {
		return "", errArchiveRoot
	}
	if create {
		for _, child := range []string{"versions", "actions"} {
			dir := filepath.Join(home, child)
			if !hasArchiveCapacity(volumeSpace(dir)) {
				return "", errArchiveRoot
			}
			f, e := os.CreateTemp(dir, ".check-")
			if e != nil {
				return "", errArchiveRoot
			}
			if errors.Join(f.Close(), os.Remove(f.Name())) != nil {
				return "", errArchiveRoot
			}
		}
	}
	if created {
		if err := writeArchiveClaim(claim, home); err != nil {
			return "", errArchiveRoot
		}
		committed = true
	}
	return filepath.Join(home, "versions"), nil
}

func writeArchiveClaim(claim, home string) error {
	tmp, err := os.CreateTemp(filepath.Dir(claim), ".claim-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(home)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), claim)
}

func hasArchiveCapacity(free, _ uint64, ok bool) bool { return ok && free >= 1<<20 }

func (m *Manager) UsesManagedArchive(space string, v Versioning) bool {
	value, ok := m.archiveChoice(space, v)
	return ok && value != ""
}

// OpenArchiveDirectory opens only a previously claimed location. Browsers
// cannot supply arbitrary filesystem paths or read unrecognized configurations.
func (m *Manager) OpenArchiveDirectory(ctx context.Context, space string, v Versioning, actions bool) (*os.Root, error) {
	value, ok := m.archiveChoice(space, v)
	if !ok || value == "" {
		return nil, errArchiveRoot
	}
	dir, e := m.archiveLocation(ctx, space, value, false)
	if e != nil {
		return nil, e
	}
	if actions {
		dir = filepath.Join(filepath.Dir(dir), "actions")
	}
	return os.OpenRoot(dir)
}
