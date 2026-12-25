package syncthing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	legacyMarker  = ".stfolder"
	spaceMarker   = ".syncCat"
	pendingMarker = ".syncCat.pending" // Syncthing config only, while registration is paused.
	markerIgnore  = "/" + spaceMarker
	markerOwner   = "synccat-owned"
)

var (
	errMarkerConflict = errors.New("根目录已有无法确认归属的 .syncCat，请核对后刷新。")
	errMarkerPending  = errors.New("无法完成 .syncCat 设置，请检查目录权限后刷新。")
)

type markerReview struct {
	issue      string
	retryAfter time.Time
}

func (m *Manager) markerSignature() string {
	return fmt.Sprintf("%x\n", sha256.Sum256([]byte("SyncCat directory marker v1\x00"+m.device)))
}

func (m *Manager) reviewMarkers(ctx context.Context, folders []Space) {
	for i := range folders {
		space := &folders[i]
		if space.Mode == "receiveencrypted" || space.MarkerName != legacyMarker && space.MarkerName != pendingMarker {
			continue
		}
		if previous := m.markerReviews[space.ID]; time.Now().Before(previous.retryAfter) {
			space.Issue = previous.issue
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if err := m.finishMarker(ctx, space); err != nil {
			space.Issue = err.Error()
			m.markerReviews[space.ID] = markerReview{issue: space.Issue, retryAfter: time.Now().Add(15 * time.Second)}
		}
	}
}

func markerRules(lines []string) []string {
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#escape=") {
			continue
		}
		if line == markerIgnore {
			return lines
		}
		return slices.Insert(slices.Clone(lines), i, markerIgnore)
	}
	return append(slices.Clone(lines), markerIgnore)
}

type ignoreRules struct {
	Ignore []string `json:"ignore"`
	Error  string   `json:"error,omitempty"`
}

func (m *Manager) markerIgnores(ctx context.Context, endpoint string) ([]string, error) {
	var rules ignoreRules
	if err := m.rest(ctx, "GET", endpoint, nil, &rules); err != nil || rules.Error != "" {
		return nil, errors.New("无法读取空间忽略规则，请检查 .stignore 后刷新。")
	}
	return rules.Ignore, nil
}

func (m *Manager) spaceIgnores(ctx context.Context, space Space, previous, update []string) ([]string, error) {
	if space.MarkerName == pendingMarker {
		return nil, errMarkerPending
	}
	dir, err := m.allowedDir(space.Path)
	if err != nil || !containsDir(dir, space.Path) || !containsDir(space.Path, dir) {
		return nil, errors.New("空间目录位置已变化或不可访问，请核对后刷新。")
	}
	if f, err := os.Lstat(filepath.Join(dir, ".stignore")); err == nil && !f.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("无法安全访问空间的 .stignore。")
	}
	endpoint := "db/ignores?folder=" + url.QueryEscape(space.ID)
	rules, err := m.markerIgnores(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	rules = append([]string{}, rules...)
	if update == nil {
		return rules, nil
	}
	if previous == nil || !slices.Equal(previous, rules) {
		return nil, errors.New("忽略规则已变化，请重新打开后核对。")
	}
	if len(update) > 4096 || len(strings.Join(update, "\n")) > 64<<10 || slices.ContainsFunc(update, func(line string) bool {
		return strings.ContainsAny(line, "\x00\r\n")
	}) {
		return nil, errors.New("忽略规则过长或包含无效字符。")
	}
	update = slices.Clone(update)
	for i := range update {
		update[i] = strings.TrimSpace(update[i])
	}
	directives := func(lines []string) []string {
		return slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
			return !strings.HasPrefix(line, "#include") && !strings.HasPrefix(line, "#escape=")
		})
	}
	if !slices.Equal(directives(update), directives(rules)) {
		return nil, errors.New("请从本机目录管理 #include 和 #escape 指令。")
	}
	for i, line := range update {
		if strings.HasPrefix(line, "#escape=") {
			update = slices.Insert(slices.Delete(update, i, i+1), 0, line)
			break
		}
	}
	if space.MarkerName == spaceMarker {
		// Syncthing's first matching pattern wins. Keep the marker protected
		// even if the edited rules contain a negation ahead of it.
		protectIcon := m.folderIcon != "" && hasIconRules(rules)
		if protectIcon {
			update = withoutIconRules(update)
		}
		update = slices.DeleteFunc(update, func(line string) bool { return line == markerIgnore })
		update = markerRules(update)
		if protectIcon {
			update = withIconRules(update)
		}
	}
	if slices.Equal(update, rules) {
		return rules, nil
	}
	var result ignoreRules
	if err := m.rest(ctx, "POST", endpoint, ignoreRules{Ignore: update}, &result); err == nil && result.Error == "" && slices.Equal(result.Ignore, update) {
		return append([]string{}, result.Ignore...), nil
	}
	verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	result = ignoreRules{}
	if err := m.rest(verify, "GET", endpoint, nil, &result); err == nil && slices.Equal(result.Ignore, update) {
		if result.Error == "" {
			return append([]string{}, result.Ignore...), nil
		}
		var restored ignoreRules
		if err := m.rest(verify, "POST", endpoint, ignoreRules{Ignore: rules}, &restored); err == nil && restored.Error == "" && slices.Equal(restored.Ignore, rules) {
			return nil, errors.New("忽略规则格式无效，原规则已恢复。")
		}
	}
	return nil, errors.New("无法确认忽略规则是否已保存，请重新读取并检查 .stignore。")
}

func (m *Manager) finishMarker(ctx context.Context, space *Space) error {
	if space.Mode == "receiveencrypted" {
		return nil
	}
	if space.MarkerName != legacyMarker && space.MarkerName != pendingMarker {
		return nil
	}
	pathCheck, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	issue := checkFolderPath(pathCheck, space.Path)
	expired := pathCheck.Err()
	cancel()
	if issue != "" {
		return errors.New(issue)
	}
	if expired != nil {
		return errMarkerPending
	}
	path, err := m.allowedDir(space.Path)
	if err != nil || !containsDir(path, space.Path) || !containsDir(space.Path, path) {
		return errors.New("空间目录位置已变化或不可访问，请核对后刷新。")
	}
	if space.MarkerName == legacyMarker {
		info, err := os.Lstat(filepath.Join(path, legacyMarker))
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("旧空间标记 .stfolder 缺失或无法访问，请核对后刷新。")
		}
	}
	markerPath := filepath.Join(path, spaceMarker)
	owner := m.markerSignature()
	owned, err := ownedMarker(markerPath, owner)
	if err != nil {
		return err
	}
	if space.MarkerName == pendingMarker && len(space.Members) > 1 {
		if err := checkPendingReceivePath(path); err != nil {
			return err
		}
	}
	if f, err := os.Lstat(filepath.Join(path, ".stignore")); err == nil && !f.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法安全更新空间的 .stignore，请核对后刷新。")
	}
	ignores := "db/ignores?folder=" + url.QueryEscape(space.ID)
	previous, err := m.markerIgnores(ctx, ignores)
	if err != nil {
		return err
	}
	rules := markerRules(previous)
	if !slices.Equal(previous, rules) {
		if err = m.rest(ctx, "POST", ignores, ignoreRules{Ignore: rules}, nil); err != nil {
			return errMarkerPending
		}
		if current, err := m.markerIgnores(ctx, ignores); err != nil || !slices.Equal(current, rules) {
			return errMarkerPending
		}
	}
	if !owned {
		if err = createMarker(markerPath, owner); err != nil {
			m.restoreMarkerIgnores(ctx, ignores, previous, rules)
			return err
		}
	}
	endpoint := "config/folders/" + url.PathEscape(space.ID)
	patch := map[string]any{"markerName": spaceMarker}
	if space.MarkerName == pendingMarker {
		patch["paused"] = false
	}
	writeErr := m.rest(ctx, "PATCH", endpoint, patch, nil)
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var effective Space
	if err := m.rest(verifyCtx, "GET", endpoint, nil, &effective); err != nil {
		return errMarkerPending // Preserve prepared state until the engine confirms the write.
	}
	if effective.MarkerName != spaceMarker || effective.Path != space.Path || effective.Paused != (space.Paused && space.MarkerName != pendingMarker) {
		if writeErr != nil && effective.MarkerName == space.MarkerName && effective.Path == space.Path && !owned && removeOwnEmptyMarker(markerPath, owner) {
			m.restoreMarkerIgnores(verifyCtx, ignores, previous, rules)
		}
		return errMarkerPending
	}
	space.MarkerName, space.Paused = effective.MarkerName, effective.Paused
	delete(m.markerReviews, space.ID)
	return nil
}

func checkPendingReceivePath(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return errMarkerPending
	}
	defer dir.Close()
	names, err := dir.Readdirnames(3)
	if err != nil && !errors.Is(err, io.EOF) {
		return errMarkerPending
	}
	for _, name := range names {
		if name != spaceMarker && name != ".stignore" {
			return errors.New("待接收目录已有本机文件，请移出这些文件后重试。")
		}
	}
	return nil
}

func ownedMarker(path, owner string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errMarkerConflict
	}
	stamp := filepath.Join(path, markerOwner)
	info, err = os.Lstat(stamp)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(owner)) {
		return false, errMarkerConflict
	}
	data, err := os.ReadFile(stamp)
	if err != nil || string(data) != owner {
		return false, errMarkerConflict
	}
	return true, nil
}

func createMarker(path, owner string) error {
	if err := os.Mkdir(path, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errMarkerConflict
		}
		return errMarkerPending
	}
	stamp := filepath.Join(path, markerOwner)
	f, err := os.OpenFile(stamp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = os.Remove(path)
		return errMarkerPending
	}
	_, err = f.WriteString(owner)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(stamp)
		_ = os.Remove(path)
		return errMarkerPending
	}
	return nil
}

func removeOwnEmptyMarker(path, owner string) bool {
	owned, err := ownedMarker(path, owner)
	if err != nil || !owned {
		return false
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 1 || entries[0].Name() != markerOwner {
		return false
	}
	return os.Remove(filepath.Join(path, markerOwner)) == nil && os.Remove(path) == nil
}

func (m *Manager) restoreMarkerIgnores(ctx context.Context, endpoint string, before, applied []string) {
	if slices.Equal(before, applied) {
		return
	}
	readback, err := m.markerIgnores(ctx, endpoint)
	if err == nil && slices.Equal(readback, applied) {
		_ = m.rest(ctx, "POST", endpoint, ignoreRules{Ignore: append([]string{}, before...)}, nil)
	}
}
