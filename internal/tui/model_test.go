package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/scanner"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBrowseAndSaveWorkingDirectories(t *testing.T) {
	base := t.TempDir()
	first, other := filepath.Join(base, "first"), filepath.Join(base, "other")
	writeFixture(t, filepath.Join(first, "video.mp4"), "media")
	writeFixture(t, filepath.Join(other, "video.mp4"), "other media")
	m := workspaceModel(t, base, "working_dirs = []\n")
	m.Init()
	if m.settings != nil || !strings.Contains(m.View(), "No working directories") {
		t.Fatal("expected the workspace with an empty-state entry")
	}
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyEnter})())
	m.Update(m.browseTo(first)())
	if len(m.settings.draft.WorkingDirs) != 0 {
		t.Fatal("browsing changed the draft")
	}
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	chooseDirectory(m, other)
	if len(m.config.WorkingDirs) != 0 || !slices.Equal(m.settings.draft.WorkingDirs, []string{first, other}) {
		t.Fatal("choosing directories did not preserve the ordered draft")
	}
	m.Update(m.saveSettings()())
	m.finishScan(t, first)
	m.finishScan(t, other)
	assertSavedDirectories(t, m, first, other)

	m.openSettings()
	chooseDirectory(m, first)
	m.Update(m.saveSettings()())
	if m.settings == nil || m.settings.err == nil {
		t.Fatal("duplicate directory was saved")
	}
	assertSavedDirectories(t, m, first, other)
	m.key(tea.KeyMsg{Type: tea.KeyEscape})

	m.openSettings()
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	if len(m.config.WorkingDirs) != 2 {
		t.Fatal("removing entries from the draft changed the live configuration")
	}
	m.Update(m.saveSettings()())
	assertSavedDirectories(t, m)
	if m.settings != nil || len(m.directories) != 0 || !strings.Contains(m.View(), "No working directories") {
		t.Fatal("removing the last root did not return to the empty workspace")
	}
	for _, dir := range []string{first, other} {
		if _, err := os.Stat(filepath.Join(dir, "video.mp4")); err != nil {
			t.Fatalf("unregistering changed a media file: %v", err)
		}
	}
}

func TestFileBrowsingAndDisabledOperations(t *testing.T) {
	root := t.TempDir()
	mp4 := filepath.Join(root, "same.mp4")
	xml := filepath.Join(root, "same.xml")
	if err := os.WriteFile(mp4, []byte("media"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newModel()
	m.config.WorkingDirs = []string{root}
	m.syncDirectories()
	m.directories[root].files["same.mp4"] = fileindex.File{Path: mp4, Directory: root, RelativePath: "same.mp4",
		Kind: fileindex.Video, ProbeStatus: fileindex.Pending, Confirmed: true}
	m.directories[root].files["same.xml"] = fileindex.File{Path: xml, Directory: root, RelativePath: "same.xml",
		Kind: fileindex.XML, Confirmed: true}
	m.rebuildTree()
	if len(m.rows) != 4 || m.rows[2].node.file.Kind != fileindex.Video || m.rows[3].node.file.Kind != fileindex.XML {
		t.Fatalf("same-stem files were not shown independently: %+v", m.rows)
	}
	m.selectPath(mp4)
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.details || !strings.Contains(m.View(), "Pending probe") {
		t.Fatal("file details did not show the pending probe")
	}
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("1")}, {Type: tea.KeyRunes, Runes: []rune("2")},
		{Type: tea.KeyDelete}, {Type: tea.KeySpace}, {Type: tea.KeyRunes, Runes: []rune("e")},
	} {
		if cmd := m.key(key); cmd != nil {
			t.Fatalf("disabled key %s returned an action", key.String())
		}
	}
	if data, err := os.ReadFile(mp4); err != nil || string(data) != "media" {
		t.Fatalf("disabled actions changed media: %q, %v", data, err)
	}
	for _, width := range []int{40, 100} {
		m.width = width
		for _, line := range strings.Split(m.View(), "\n") {
			if ansi.StringWidth(line) > width {
				t.Errorf("view exceeds %d columns: %q", width, line)
			}
		}
	}
}

func TestWorkspaceScansAndKeepsOfflineCache(t *testing.T) {
	base := t.TempDir()
	first, other := filepath.Join(base, "left", "clips"), filepath.Join(base, "right", "clips")
	relative := "Season01/EP01.mkv"
	leftFile, rightFile := filepath.Join(first, relative), filepath.Join(other, relative)
	writeFixture(t, leftFile, "left")
	writeFixture(t, rightFile, "right")
	emptyFolder := filepath.Join(other, "Empty")
	if err := os.Mkdir(emptyFolder, 0700); err != nil {
		t.Fatal(err)
	}
	m := workspaceModel(t, base, "working_dirs = ['right/clips', 'left/clips']\n")
	m.Init()
	m.finishScan(t, first)
	m.finishScan(t, other)
	left, right := m.directories[first].files[relative], m.directories[other].files[relative]
	if !left.Confirmed || !right.Confirmed || left.Path != leftFile || right.Path != rightFile ||
		left.Directory != first || right.Directory != other || left.Stamp.Identity == right.Stamp.Identity {
		t.Fatalf("distinct file records: left=%+v right=%+v", left, right)
	}
	if len(m.tree.children) != 2 || m.tree.children[0].name != other || m.tree.children[1].name != first ||
		m.tree.children[0].children[0].path != emptyFolder {
		t.Fatalf("workspace order, root labels or internal hierarchy changed: %+v", m.tree.children)
	}
	m.setQuery("Season01 EP01")
	if len(m.rows) != 7 {
		t.Fatalf("search did not show both independent subtrees: %+v", m.rows)
	}
	m.selectPath(rightFile)
	m.treeKey("left")
	if m.current().path != filepath.Dir(rightFile) {
		t.Fatal("cursor reached a subdirectory in the wrong working directory")
	}
	m.treeKey("left")
	if m.selectPath(rightFile) || !m.selectPath(leftFile) {
		t.Fatal("collapse affected the wrong search results")
	}

	if err := os.Rename(first, first+"-offline"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(other, "new.xml"), "new")
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	for _, path := range []string{first, other} {
		cached := nextScanMessage(t, m.directories[path].scan)
		if file := cached.snapshot[relative]; file.Confirmed || file.Directory != path {
			t.Fatalf("cache loaded as confirmed or with the wrong owner: %+v", file)
		}
		m.Update(cached)
	}
	m.finishScan(t, other)
	m.finishScan(t, first)
	if m.current().path != leftFile || m.directories[first].files[relative].Confirmed ||
		m.directories[first].err == nil || m.directories[other].err != nil || !m.directories[other].files["new.xml"].Confirmed ||
		!strings.Contains(m.View(), "Scan failed") || !strings.Contains(m.View(), "Unconfirmed") {
		t.Fatalf("offline cache or healthy refresh is missing from the workspace:\n%s", m.View())
	}
	assertSavedDirectories(t, m, other, first)
}

func TestAddAndRemoveWhileScanning(t *testing.T) {
	base := t.TempDir()
	slow, kept, added := filepath.Join(base, "slow"), filepath.Join(base, "kept"), filepath.Join(base, "added")
	slowFile := filepath.Join(slow, "slow.mp4")
	writeFixture(t, slowFile, "video")
	writeFixture(t, filepath.Join(kept, "kept.xml"), "xml")
	writeFixture(t, filepath.Join(added, "added.xml"), "xml")
	tool, marker := filepath.Join(base, "ffprobe"), filepath.Join(base, "probing")
	writeFixture(t, tool, "#!/bin/sh\nfor arg do path=$arg; done\n: > \"${path%/*}/../probing\"\nexec sleep 30\n")
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	m := workspaceModel(t, base, "working_dirs = ['slow', 'kept']\n")
	m.dependencies = deps.Report{deps.FFprobe: {Ready: true, Path: tool}}
	m.Init()
	previous := m.directories[slow].scan
	previousDone := m.scanTails[slow]
	keptSession := m.directories[kept].scan
	for m.directories[slow].files["slow.mp4"].Path == "" {
		m.Update(nextScanMessage(t, previous))
	}
	deadline := time.After(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the slow probe did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	m.openSettings()
	chooseDirectory(m, added)
	m.Update(m.saveSettings()())
	if m.directories[slow].scan != previous || m.directories[kept].scan != keptSession {
		t.Fatal("adding a directory restarted an existing scan")
	}
	addedSession := m.directories[added].scan
	m.openSettings()
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	m.Update(m.saveSettings()())
	if m.directories[slow] != nil || m.selectPath(slow) {
		t.Fatal("unregistered directory remained visible")
	}
	select {
	case <-previousDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the unregistered directory's probe was not cancelled")
	}
	// Re-add the same path with probing disabled so the next scan can finish.
	m.dependencies = nil
	m.openSettings()
	chooseDirectory(m, slow)
	m.Update(m.saveSettings()())
	m.Update(scanMsg{session: previous, changes: []fileindex.File{{
		Path: filepath.Join(slow, "late.mp4"), Directory: slow, RelativePath: "late.mp4",
	}}, done: true})
	if m.directories[slow].files["late.mp4"].Path != "" || m.directories[slow].scan == nil ||
		m.directories[kept].scan != keptSession || m.directories[added].scan != addedSession {
		t.Fatal("a retired scan affected the current workspace")
	}
	assertSavedDirectories(t, m, kept, added, slow)
	m.finishScan(t, kept)
	m.finishScan(t, added)
	m.finishScan(t, slow)
	if data, err := os.ReadFile(slowFile); err != nil || string(data) != "video" {
		t.Fatalf("unregistering changed media: %q, %v", data, err)
	}
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func workspaceModel(t *testing.T, base, data string) *model {
	t.Helper()
	m := newModel()
	path := filepath.Join(base, "nabe.toml")
	writeFixture(t, path, data)
	c, err := config.Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	m.config = c
	db, err := store.Open(t.Context(), filepath.Join(base, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	m.scanner = scanner.NewIndex(db)
	t.Cleanup(func() {
		m.cancelScans()
		for _, done := range m.scanTails {
			<-done
		}
		db.Close()
	})
	return m
}

func chooseDirectory(m *model, path string) {
	m.Update(m.openPicker()())
	m.Update(m.browseTo(path)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
}

func assertSavedDirectories(t *testing.T, m *model, paths ...string) {
	t.Helper()
	saved, err := config.Load(m.config.Base, filepath.Join(m.config.Base, "nabe.toml"))
	if err != nil || !slices.Equal(saved.WorkingDirs, paths) || !slices.Equal(m.config.WorkingDirs, paths) {
		t.Fatalf("working directories: disk=%v session=%v expected=%v (%v)", saved.WorkingDirs, m.config.WorkingDirs, paths, err)
	}
}

func (m *model) finishScan(t *testing.T, path string) {
	t.Helper()
	for m.directories[path].scan != nil {
		m.Update(nextScanMessage(t, m.directories[path].scan))
	}
}

func nextScanMessage(t *testing.T, session *scanSession) scanMsg {
	t.Helper()
	select {
	case msg, ok := <-session.events:
		if !ok {
			t.Fatal("scan channel closed before completion")
		}
		msg.session = session
		return msg
	case <-time.After(5 * time.Second):
		t.Fatalf("scan stalled: %s", session.directory)
		return scanMsg{}
	}
}
