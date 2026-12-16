package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/config"
	"nabe/internal/filesystem"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestCleanupSelectionConfirmationAndRefresh(t *testing.T) {
	base := t.TempDir()
	clips, archive := filepath.Join(base, "clips"), filepath.Join(base, "archive")
	video, xml := filepath.Join(clips, "a.flv"), filepath.Join(clips, "a.xml")
	output := filepath.Join(archive, "a.av1.mp4")
	for _, path := range []string{video, xml, output} {
		writeFixture(t, path, "abc")
	}
	m := workspaceModel(t, base, "working_dirs=['clips','archive']\n[filter]\nexclude=['hidden*']")
	m.Init()
	m.finishScan(t, clips)
	m.finishScan(t, archive)
	m.press("c")
	if m.cleanup != nil || m.status == "" {
		t.Fatal("empty cleanup")
	}
	m.press("space", "v", "/", "a.xml", "enter", "end", "c")
	// Leave room for the full directory names even in a deeply nested checkout.
	m.Update(tea.WindowSizeMsg{Width: max(100, ansi.StringWidth(archive)+10), Height: 24})
	view := ansi.Strip(m.View())
	if strings.Count(view, "a.av1.mp4") != 1 || !strings.Contains(view, archive) ||
		!strings.Contains(view, clips) || !strings.Contains(view, "Videos 2 · XML 1 · 9 B") {
		t.Fatal(view)
	}
	m.press("space", "down", "space", "down", "space", "del")
	if m.cleanup.pending != nil || strings.Contains(m.View(), "Del Review") {
		t.Fatal(m.View())
	}
	m.press("space")
	if !strings.Contains(m.View(), "Videos 0 · XML 1 · 3 B") {
		t.Fatal(m.View())
	}
	m.press("esc")
	if len(m.selected) != 3 || m.current().fileKey != xml {
		t.Fatal("draft changed workspace", m.View())
	}
	m.press("c", "enter", "del", "space", "esc", "del", "DELETE", "esc")
	m.press("space", "end", "space", "del", "enter")
	if m.cleanup.running != nil || !strings.Contains(m.View(), "DELETE") || len(m.cleanup.pending) != 1 {
		t.Fatal(m.View())
	}
	m.press("delete", "enter", "ctrl+u", "DELETE ", "enter", "ctrl+u", "DELETE")
	if m.cleanup.running != nil {
		t.Fatal("accepted invalid confirmation")
	}
	for _, lang := range []string{"zh", "en"} {
		m.setLanguage(lang)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
		view := ansi.Strip(m.View())
		if !strings.Contains(view, "[DELETE_]") || !strings.Contains(view, "Esc") || !strings.Contains(view, m.text("cleanup.warning")) || !strings.Contains(view, "3 B") {
			t.Fatal(view)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 39, Height: 11})
	m.press("enter")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	_, wait := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.press("esc", "ctrl+c", "e", "q", "del", "enter")
	if wait == nil || m.cleanup.running == nil || !strings.Contains(m.View(), "Deleting") {
		t.Fatal(m.View())
	}
	m.Update(wait())
	if !strings.Contains(m.View(), "Deleted 1 · Skipped 0 · Failed 0") {
		t.Fatal(m.View())
	}
	m.press("e")
	if m.scans[clips] == nil || m.scans[archive] != nil {
		t.Fatal("wrong refresh scope")
	}
	m.finishScan(t, clips)
	if _, err := os.Lstat(video); !errors.Is(err, os.ErrNotExist) || len(m.selected) != 2 ||
		m.selected[xml].Identity == "" || m.selected[output].Identity == "" || m.query() != "a.xml" ||
		!m.showAll || m.current().fileKey != xml {
		t.Fatal(err, m.View())
	}
}

func TestCleanupLockAndFileChanges(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	names := []string{"a.xml", "b.xml", "c.xml", "d.xml", "e.xml", "f.xml", "locked/g.xml", "ok/h.xml"}
	for _, name := range names {
		writeFixture(t, filepath.Join(root, name), "123")
	}
	m := workspaceModel(t, base, "working_dirs=['clips']")
	m.Init()
	m.finishScan(t, root)
	lock, err := filesystem.LockBatch(config.Layout(base).Temp())
	if err != nil {
		t.Fatal(err)
	}
	m.press("space", "c", "del", "DELETE")
	_, wait := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(wait())
	lock.Close()
	if !strings.Contains(m.View(), "Cannot lock") || m.cleanup.pending != nil || m.cleanup.result {
		t.Fatal(m.View())
	}
	m.press("del", "DELETE")
	path := func(name string) string { return filepath.Join(root, name) }
	// Replace with the same size and mtime, edit in place, disappear,
	// become a symlink, become a directory, or become a hard link.
	a := path("a.xml")
	info, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path("new"), "abc")
	if err := os.Chtimes(path("new"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path("new"), a); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path("b.xml"), "changed")
	for _, name := range []string{"c.xml", "d.xml", "e.xml", "f.xml"} {
		if err := os.Remove(path(name)); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(base, "outside.xml")
	writeFixture(t, outside, "123")
	if err := os.Symlink(outside, path("d.xml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path("e.xml"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, path("f.xml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path("locked"), 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path("locked"), 0700)
	if filesystem.DirectoryAccess(path("locked"), false) == nil {
		t.Skip("current user can write to the read-only directory")
	}
	_, wait = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(wait())
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Deleted 1 · Skipped 6 · Failed 1") || !strings.Contains(view, "total 3 B") ||
		!strings.Contains(view, "File changed") || !strings.Contains(view, "Missing") {
		t.Fatal(view)
	}
	for _, name := range []string{"a.xml", "b.xml", "d.xml", "e.xml", "f.xml", "locked/g.xml", "ok", "../outside.xml"} {
		if _, err := os.Lstat(path(name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path("ok/h.xml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	m.press("end", "up", "enter")
	if !strings.Contains(m.View(), "permission denied") {
		t.Fatal(m.View())
	}
}

func TestCleanupDuringScan(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	file := filepath.Join(root, "a.xml")
	other := filepath.Join(base, "other")
	xml := filepath.Join(other, "b.xml")
	writeFixture(t, file, "abc")
	writeFixture(t, xml, "xyz")
	m := workspaceModel(t, base, "working_dirs=['clips','other']")
	m.Init()
	m.finishScan(t, other)
	// Leave the old completion event queued until after deletion.
	for !m.files[file].Confirmed {
		m.Update(nextScanMessage(t, m.scans[root]))
	}
	m.press("space", "c", "del", "DELETE")
	// A new scan withdraws the other file's confirmation during input.
	m.startScan(other)
	_, wait := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(wait())
	if !strings.Contains(m.View(), "Deleted 1 · Skipped 1") {
		t.Fatal(m.View())
	}
	m.press("e")
	m.finishScan(t, root)
	m.finishScan(t, other)
	if len(m.files) != 1 || len(m.selected) != 1 || m.selected[xml].Identity == "" {
		t.Fatal("old listing survived deletion", m.View())
	}
}

func TestCleanupChecksOriginalDirectoryAndMount(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	mount := filepath.Join(base, "other")
	parent := filepath.Join(root, "nested")
	moved := filepath.Join(parent, "album")
	for _, dir := range []string{root, moved, mount} {
		writeFixture(t, filepath.Join(dir, "a.xml"), "abc")
	}
	m := workspaceModel(t, base, "working_dirs=['clips','other']")
	m.Init()
	m.finishScan(t, root)
	m.finishScan(t, mount)
	// Model a remount that preserved the stable volume and file IDs.
	m.directories[mount].Mounts.Session = "previous session"
	m.press("space", "c", "del", "DELETE")
	// Replace an ancestor but leave the immediate parent and file intact.
	if err := os.Rename(parent, parent+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(parent+".old", "album"), moved); err != nil {
		t.Fatal(err)
	}
	_, wait := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(wait())
	view := m.View()
	if !strings.Contains(view, "Folder changed") || !strings.Contains(view, "Mount changed") || !strings.Contains(view, "Deleted 1 · Skipped 2") {
		t.Fatal(view)
	}
	for _, dir := range []string{moved, mount} {
		if _, err := os.Stat(filepath.Join(dir, "a.xml")); err != nil {
			t.Fatal(err)
		}
	}
}
