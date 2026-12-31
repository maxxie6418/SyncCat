package sharing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tailscale.com/atomicfile"
)

// Mirror is the Explorer working tree, NOT a second Syncthing folder.
// The transport is private and authenticated separately from AI access.
const WorkFolder = "AI 区"

type Remote interface {
	Manifest(context.Context) (Manifest, error)
	Fetch(context.Context, Entry) (io.ReadCloser, error)
	Push(context.Context, Entry, io.Reader) (Entry, error)
	Move(context.Context, Entry, string) (Entry, error)
	Delete(context.Context, Entry) error
}

type MirrorStatus struct {
	Root    string `json:"root,omitempty"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Path    string `json:"path,omitempty"`
	At      int64  `json:"at,omitempty"`
	Pending int    `json:"pending,omitempty"`
}
type checkpoint struct {
	Version, Hash  string
	Size, Modified int64
}
type index struct {
	Space, Host, Root, AreaID string
	Files                     map[string]checkpoint
	Replaces                  map[string]bool
	LastFull                  int64
}
type Mirror struct {
	Space, Host, Marker, State string
}

var (
	errDraft       = errors.New("检测到保留的本机改稿，请检查 AI 区内的 SyncCat-保留改稿文件并另存或改名。")
	errUnconfirmed = errors.New("本机改稿尚未送达，请检查连接、权限或容量。")
	errWorkingTree = errors.New("AI 区目录已变更，已暂停回传以保护文件。请恢复原目录。")
)

func (m Mirror) indexPath() string { return filepath.Join(m.State, "mirror-"+digest(m.Space)+".json") }
func (m Mirror) load() (index, error) {
	var db index
	blob, e := os.ReadFile(m.indexPath())
	if errors.Is(e, os.ErrNotExist) {
		return index{Space: m.Space, Host: m.Host, Files: map[string]checkpoint{}}, nil
	}
	if e != nil || json.Unmarshal(blob, &db) != nil || db.Space != m.Space || db.Host != m.Host || db.Root == "" || db.Files == nil {
		return index{}, errWorkingTree
	}
	for name, item := range db.Files {
		if !ValidPath(name) || item.Version == "" || item.Hash == "" {
			return index{}, errWorkingTree
		}
	}
	return db, nil
}
func (m Mirror) save(i index) error {
	blob, e := json.Marshal(i)
	if e != nil || os.MkdirAll(m.State, 0700) != nil || atomicfile.WriteFile(m.indexPath(), blob, 0600) != nil {
		return errWorkingTree
	}
	return nil
}
func emptyWorkDir(dir *os.Root) bool {
	f, e := dir.Open(".")
	if e != nil {
		return false
	}
	defer f.Close()
	rows, e := f.ReadDir(1)
	return len(rows) == 0 && errors.Is(e, io.EOF)
}
func (m Mirror) open(db *index) (*os.Root, error) {
	if m.Space == "" || m.Host == "" || m.Marker == "" || !filepath.IsAbs(m.Marker) {
		return nil, errWorkingTree
	}
	info, e := os.Lstat(m.Marker)
	if e != nil || !info.IsDir() {
		return nil, errWorkingTree
	}
	marker, e := os.OpenRoot(m.Marker)
	if e != nil {
		return nil, errWorkingTree
	}
	defer marker.Close()
	if db.Root == "" {
		if e = marker.Mkdir(WorkFolder, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, errWorkingTree
		}
	}
	dir, e := directory(marker, WorkFolder)
	if e != nil {
		return nil, errWorkingTree
	}
	id, e := identity(dir)
	if e != nil || db.Root != "" && id != db.Root {
		dir.Close()
		return nil, errWorkingTree
	}
	if db.Root == "" {
		// A copied tree or lost index must be reviewed, not imported as a
		// collection of brand new files belonging to a different host.
		if !emptyWorkDir(dir) {
			dir.Close()
			return nil, errWorkingTree
		}
		db.Root = id
		if m.save(*db) != nil {
			dir.Close()
			return nil, errWorkingTree
		}
	}
	return dir, nil
}
func (m Mirror) Location() (string, error) {
	db, e := m.load()
	if e != nil || db.Root == "" {
		return "", errWorkingTree
	}
	dir, e := m.open(&db)
	if e != nil {
		return "", e
	}
	dir.Close()
	return filepath.Join(m.Marker, WorkFolder), nil
}

type localState struct {
	hash           string
	size, modified int64
}

func readLocal(root *os.Root, name string) (localState, error) {
	f, st, e := regular(root, name)
	if e != nil {
		return localState{}, errWorkingTree
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	after, statErr := f.Stat()
	if e != nil || statErr != nil || n != st.Size() || after.Size() != n || !after.ModTime().Equal(st.ModTime()) {
		return localState{}, errUnconfirmed
	}
	return localState{hex.EncodeToString(h.Sum(nil)), n, after.ModTime().UnixNano()}, nil
}

func scanWork(root *os.Root, db index, remote map[string]Entry, full bool) (map[string]localState, error) {
	result := map[string]localState{}
	// Never infer deletions from a partial walk, access error or untrusted
	// symlink. Ignore temporary application lock files, not user documents.
	e := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return errWorkingTree
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(d.Name()), strings.ToLower(keptDraft)) {
			return errDraft
		}
		if !ValidPath(name) {
			if _, known := db.Files[name]; known {
				return errWorkingTree
			}
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errWorkingTree
		}
		if d.IsDir() {
			return nil
		}
		st, e := d.Info()
		if e != nil || !st.Mode().IsRegular() {
			return errWorkingTree
		}
		known, tracked := db.Files[name]
		if !full && tracked && known.Size == st.Size() && known.Modified == st.ModTime().UnixNano() && remote[name].Version == known.Version {
			result[name] = localState{known.Hash, known.Size, known.Modified}
			return nil
		}
		stamp, e := readLocal(root, name)
		if e != nil {
			return e
		}
		result[name] = stamp
		return nil
	})
	return result, e
}

func validateManifest(manifest Manifest) (map[string]Entry, error) {
	if !manifest.Ready || !isID(manifest.AreaID) || manifest.Limit <= 0 || manifest.Entries == nil {
		return nil, ErrDenied
	}
	remote := make(map[string]Entry, len(manifest.Entries))
	type component struct {
		name string
		file bool
	}
	names := map[string]component{}
	versions := map[string]bool{}
	for _, entry := range manifest.Entries {
		if !workPath(entry.Path) || entry.Directory || entry.Deleted != 0 || !isID(entry.Version) || entry.Size < 0 || entry.Size > 1_000_000*MB || versions[entry.Version] {
			return nil, ErrDenied
		}
		versions[entry.Version] = true
		for prefix := entry.Path; prefix != "."; prefix = path.Dir(prefix) {
			key := strings.ToUpper(prefix)
			isFile := prefix == entry.Path
			if existing, ok := names[key]; ok && (existing.name != prefix || existing.file || isFile) {
				return nil, ErrDenied
			}
			names[key] = component{prefix, isFile}
		}
		remote[entry.Path] = entry
	}
	return remote, nil
}

func (m Mirror) Sync(ctx context.Context, remote Remote, manifest Manifest) (result MirrorStatus) {
	result.State = "pending"
	problem := func(name string, err error) {
		result.Pending++
		if result.Pending > 1 {
			return
		}
		result.Path = name
		switch {
		case errors.Is(err, ErrConflict):
			result.State = "conflict"
			result.Message = "本机和飞牛均有修改。请先将本机改稿另存或改名，再刷新取回飞牛版本。"
		case errors.Is(err, ErrQuota):
			result.State = "quota"
			result.Message = ErrQuota.Error()
		case errors.Is(err, errDraft):
			result.State = "blocked"
			result.Message = errDraft.Error()
		case errors.Is(err, errWorkingTree):
			result.State = "blocked"
			result.Message = errWorkingTree.Error()
		case errors.Is(err, ErrDenied):
			result.State = "blocked"
			result.Message = ErrDenied.Error()
		default:
			result.Message = errUnconfirmed.Error()
		}
	}
	files, e := validateManifest(manifest)
	if e != nil {
		problem("", e)
		return
	}
	db, e := m.load()
	if e != nil {
		problem("", e)
		return
	}
	if db.Root == "" {
		db.AreaID = manifest.AreaID
	}
	root, e := m.open(&db)
	if e != nil {
		problem("", e)
		return
	}
	defer root.Close()
	result.Root = filepath.Join(m.Marker, WorkFolder)
	if db.AreaID != manifest.AreaID {
		// A restored catalog can have exactly the same device and space ID
		// but an older file set. Do not interpret that as confirmed deletes,
		// or upload pending drafts into the newly bound area.
		if !emptyWorkDir(root) {
			result.State = "blocked"
			result.Message = "飞牛的 AI 区身份已变化。请先将本机 AI 区内的文件移到安全位置，保留空目录，再点「立即核对」重新接收。"
			return
		}
		db = index{Space: m.Space, Host: m.Host, Root: db.Root, AreaID: manifest.AreaID, Files: map[string]checkpoint{}}
		if e = m.save(db); e != nil {
			problem("", e)
			return
		}
	}
	// Editors and copy tools can preserve size and mtime. Check all
	// hashes periodically, and always before replacing a changed revision.
	now := time.Now()
	full := db.LastFull == 0 || now.Sub(time.UnixMilli(db.LastFull)) >= 10*time.Minute || now.UnixMilli() < db.LastFull
	local, e := scanWork(root, db, files, full)
	if e != nil {
		problem("", e)
		return
	}
	if db.Replaces == nil {
		db.Replaces = map[string]bool{}
	}
	if full {
		db.LastFull = now.UnixMilli()
		if e = m.save(db); e != nil {
			problem("", e)
			return
		}
	}
	var names, deletes []string
	seen := map[string]bool{}
	add := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		old := db.Files[name]
		_, exists := local[name]
		if !exists && !db.Replaces[name] && old.Version != "" && files[name].Version == old.Version {
			deletes = append(deletes, name)
		} else {
			names = append(names, name)
		}
	}
	for name := range local {
		add(name)
	}
	for name := range files {
		add(name)
	}
	for name := range db.Files {
		add(name)
	}
	slices.Sort(names)
	slices.Sort(deletes)
	// Pair a rename only when the old and new bytes unambiguously match.
	// Independent deletions must still free space after a refused upload.
	from := map[string][]string{}
	to := map[string][]string{}
	for _, n := range deletes {
		h := db.Files[n].Hash
		from[h] = append(from[h], n)
	}
	for _, n := range names {
		if file, ok := local[n]; ok && files[n].Version == "" && db.Files[n].Version == "" {
			to[file.hash] = append(to[file.hash], n)
		}
	}
	handled := map[string]bool{}
	blockDeletes := map[string]bool{}
	for _, name := range append(names, deletes...) {
		if handled[name] {
			continue
		}
		if ctx.Err() != nil {
			problem(name, errUnconfirmed)
			break
		}
		old, tracked := db.Files[name]
		v, live := files[name]
		file, exists := local[name]
		var next checkpoint
		var err error
		if !live && !tracked && exists && len(from[file.hash]) == 1 && len(to[file.hash]) == 1 {
			original := from[file.hash][0]
			handled[original] = true
			next, err = moveLocal(ctx, root, remote, files[original], name, file)
			if err != nil {
				problem(name, err)
				continue
			}
			delete(db.Files, original)
			db.Files[name] = next
			if e = m.save(db); e != nil {
				problem(name, e)
				break
			}
			continue
		}
		switch {
		case !live && !exists:
			delete(db.Files, name)
		case !exists && tracked && !db.Replaces[name] && v.Version == old.Version:
			// Upload new names before processing deletions. A failed rename at the
			// limit must preserve the server copy and the local renamed file.
			if blockDeletes[old.Hash] {
				problem(name, errUnconfirmed)
				continue
			}
			if _, e = root.Lstat(filepath.FromSlash(name)); !errors.Is(e, os.ErrNotExist) {
				problem(name, ErrConflict)
				continue
			}
			err = remote.Delete(ctx, v)
			if err == nil {
				delete(db.Files, name)
			}
		case !exists:
			next, err = pull(ctx, root, remote, v, "")
			if err == nil && tracked && result.Pending == 0 && !db.Replaces[name] {
				result.Message = "飞牛已有新版本，已保留并取回，未执行旧删除。"
			}
		case !tracked && !live || tracked && file.hash != old.Hash && live && v.Version == old.Version:
			next, err = push(ctx, root, remote, name, file, old.Version)
		case !tracked || file.hash != old.Hash:
			if !live {
				problem(name, ErrConflict)
				continue
			}
			// A lost response may mean the same bytes already reached the host.
			// Compare before declaring a conflict; never blindly retry an overwrite.
			if file.size != v.Size {
				problem(name, ErrConflict)
				continue
			}
			if !sameBytes(ctx, remote, v, file.hash) {
				problem(name, ErrConflict)
				continue
			}
			next = checkpoint{v.Version, file.hash, file.size, file.modified}
		case !live:
			err = replaceLocal(root, name, "", old.Hash)
			if err == nil {
				delete(db.Files, name)
			}
		case v.Version != old.Version:
			// A power loss between moving the original aside and installing
			// a download must never turn into an outgoing delete.
			db.Replaces[name] = true
			if e = m.save(db); e != nil {
				problem(name, e)
				return
			}
			next, err = pull(ctx, root, remote, v, old.Hash)
		default:
			if file.modified == old.Modified {
				continue
			}
			next = checkpoint{old.Version, file.hash, file.size, file.modified}
		}
		if err != nil {
			if !tracked && exists {
				blockDeletes[file.hash] = true
			}
			problem(name, err)
			continue
		}
		delete(db.Replaces, name)
		if next.Version != "" {
			db.Files[name] = next
		}
		if e = m.save(db); e != nil {
			problem(name, e)
			break
		}
	}
	if result.Pending == 0 {
		result.State = "synced"
		result.At = time.Now().UnixMilli()
	}
	return
}

func moveLocal(ctx context.Context, root *os.Root, r Remote, old Entry, name string, st localState) (checkpoint, error) {
	file, err := readLocal(root, name)
	if err != nil || file != st {
		return checkpoint{}, errUnconfirmed
	}
	// On Windows the old spelling can still find the very same file.
	if before, e := root.Lstat(filepath.FromSlash(old.Path)); !errors.Is(e, os.ErrNotExist) {
		after, err := root.Lstat(filepath.FromSlash(name))
		if e != nil || err != nil || !strings.EqualFold(name, old.Path) || !os.SameFile(before, after) {
			return checkpoint{}, ErrConflict
		}
	}
	v, e := r.Move(ctx, old, name)
	if e != nil {
		return checkpoint{}, e
	}
	if v.Path != name || v.Size != st.size || !isID(v.Version) || v.Version == old.Version {
		return checkpoint{}, errUnconfirmed
	}
	return checkpoint{v.Version, st.hash, st.size, st.modified}, nil
}

func sameBytes(ctx context.Context, r Remote, v Entry, hash string) bool {
	body, e := r.Fetch(ctx, v)
	if e != nil {
		return false
	}
	defer body.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(body, v.Size+1))
	return e == nil && n == v.Size && hex.EncodeToString(h.Sum(nil)) == hash
}
func push(ctx context.Context, root *os.Root, remote Remote, name string, st localState, version string) (checkpoint, error) {
	f, info, e := regular(root, name)
	if e != nil {
		return checkpoint{}, errUnconfirmed
	}
	defer f.Close()
	if info.Size() != st.size || info.ModTime().UnixNano() != st.modified {
		return checkpoint{}, errUnconfirmed
	}
	// Stage an immutable snapshot before sending. Do not upload a mixture of
	// versions when a document is saved again while the network is slow.
	temp, e := os.CreateTemp("", "synccat-ai-*")
	if e != nil {
		return checkpoint{}, errUnconfirmed
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(temp, h), io.LimitReader(f, st.size+1))
	if e != nil || n != st.size || hex.EncodeToString(h.Sum(nil)) != st.hash {
		return checkpoint{}, errUnconfirmed
	}
	if _, e = temp.Seek(0, io.SeekStart); e != nil {
		return checkpoint{}, errUnconfirmed
	}
	entry, e := remote.Push(ctx, Entry{Path: name, Version: version, Size: st.size}, io.LimitReader(temp, n))
	if e != nil {
		return checkpoint{}, e
	}
	if entry.Path != name || entry.Size != n || !isID(entry.Version) {
		return checkpoint{}, errUnconfirmed
	}
	return checkpoint{entry.Version, st.hash, n, st.modified}, nil
}
func pull(ctx context.Context, root *os.Root, r Remote, v Entry, previous string) (checkpoint, error) {
	body, e := r.Fetch(ctx, v)
	if e != nil {
		return checkpoint{}, e
	}
	defer body.Close()
	parent := path.Dir(v.Path)
	if parent != "." {
		for p := range strings.SplitSeq(parent, "/") {
			if !ValidPath(p) {
				return checkpoint{}, errWorkingTree
			}
		}
		if root.MkdirAll(filepath.FromSlash(parent), 0700) != nil {
			return checkpoint{}, errWorkingTree
		}
		check, e := directory(root, parent)
		if e != nil {
			return checkpoint{}, errWorkingTree
		}
		check.Close()
	}
	tmp := ".synccat-in-" + randomID()
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return checkpoint{}, errWorkingTree
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, v.Size+1))
	syncErr := f.Sync()
	if f.Close() != nil || e != nil || syncErr != nil || n != v.Size {
		return checkpoint{}, errUnconfirmed
	}
	if e = replaceLocal(root, v.Path, tmp, previous); e != nil {
		return checkpoint{}, e
	}
	st, e := root.Stat(filepath.FromSlash(v.Path))
	if e != nil {
		return checkpoint{}, errWorkingTree
	}
	return checkpoint{v.Version, hex.EncodeToString(h.Sum(nil)), v.Size, st.ModTime().UnixNano()}, nil
}

const keptDraft = "SyncCat-保留改稿-"

func workPath(name string) bool {
	if !ValidPath(name) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(strings.ToLower(part), strings.ToLower(keptDraft)) {
			return false
		}
	}
	return true
}

// Move the old file aside before installing a replacement without overwrite.
// If an editor raced the move, retain both drafts instead of deleting either.
func replaceLocal(root *os.Root, name, tmp, previous string) error {
	fileName := filepath.FromSlash(name)
	backup := ""
	if previous != "" {
		old, e := readLocal(root, name)
		if e != nil || old.hash != previous {
			return ErrConflict
		}
		backup = fmt.Sprintf("%s%s-%s", keptDraft, randomID()[:12], path.Base(name))
		if len(backup) > 255 {
			backup = keptDraft + randomID()
		}
		if root.Rename(fileName, backup) != nil {
			return errUnconfirmed
		}
		match, e := readLocal(root, backup)
		if e != nil || match.hash != previous {
			if root.Link(backup, fileName) == nil {
				_ = root.Remove(backup)
			}
			return ErrConflict
		}
	}
	if tmp != "" {
		if root.Link(tmp, fileName) != nil {
			if backup != "" && root.Link(backup, fileName) == nil {
				_ = root.Remove(backup)
			}
			return ErrConflict
		}
	}
	if backup != "" {
		_ = root.Remove(backup)
	}
	return nil
}

func (m Mirror) BoundHost() (string, error) {
	blob, e := os.ReadFile(m.indexPath())
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	var db index
	if e != nil || json.Unmarshal(blob, &db) != nil || db.Space != m.Space || db.Host == "" {
		return "", errWorkingTree
	}
	return db.Host, nil
}
