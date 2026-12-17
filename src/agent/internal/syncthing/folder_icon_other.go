//go:build !windows

package syncthing

import "context"

func (m *Manager) EnableFolderIcons()                      {}
func (m *Manager) reviewFolderIcon(context.Context, Space) {}
func (m *Manager) detachFolderIcon(context.Context, Space) {}
func hasIconRules([]string) bool                           { return false }
func withIconRules(lines []string) []string                { return lines }

func withoutIconRules(lines []string) []string { return lines }
