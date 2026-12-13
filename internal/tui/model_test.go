package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/scanner"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBrowseAndSaveWorkingDirectories(t *testing.T) {
	base := t.TempDir()
	first, other := filepath.Join(base, "first"), filepath.Join(base, "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if err := os.MkdirAll(filepath.Join(first, fmt.Sprintf("folder-%02d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(base, "nabe.toml")
	const original = "# retain this comment\nworking_dirs = []\n"
	writeFixture(t, path, original)
	settings, err := config.Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel()
	m.config, m.height = settings, 16
	m.Init()
	if m.settings != nil || !strings.Contains(m.View(), "No working directories") {
		t.Fatal("expected the workspace with an empty-state entry")
	}
	m.openSettings()
	m.key(tea.KeyMsg{Type: tea.KeyEnd})
	if cmd := m.key(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.settings != nil {
		t.Fatal("an unchanged draft should close without writing")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatalf("unchanged settings rewrote the configuration: %q, %v", data, err)
	}
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyEnter})())
	late := m.browseTo(first)()
	m.Update(m.browseTo(other)())
	if err := os.Mkdir(filepath.Join(first, "new-folder"), 0700); err != nil {
		t.Fatal(err)
	}
	m.Update(m.browseTo(first)())
	m.Update(late)
	if !slices.Contains(m.picker.dirs, filepath.Join(first, "new-folder")) {
		t.Fatal("late listing replaced the current folder")
	}
	m.key(tea.KeyMsg{Type: tea.KeyPgDown})
	picker := m.picker
	if picker.cursor < 2 || !strings.Contains(strings.Join(m.pickerLines(80), "\n"), "› "+filepath.Base(picker.dirs[picker.cursor-1])) {
		t.Fatal("page down did not bring the selected folder into view")
	}
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyEnter})())
	if m.picker.path == first || m.picker.cursor != 0 || len(m.settings.dirs) != 0 {
		t.Fatal("browsing should reset the cursor and leave the draft alone")
	}
	m.Update(m.browseTo(first)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})())
	m.Update(m.browseTo(other)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.config.WorkingDirs) != 0 || !slices.Equal(m.settings.dirs, []string{first, other}) {
		t.Fatal("choosing directories did not preserve the ordered draft")
	}
	m.Update(m.saveSettings()())
	saved, err := config.Load(base, path)
	if err != nil || !slices.Equal(saved.WorkingDirs, []string{first, other}) || !slices.Equal(saved.WorkingDirs, m.config.WorkingDirs) {
		t.Fatalf("working directories after save: disk=%v session=%v, %v", saved.WorkingDirs, m.config.WorkingDirs, err)
	}

	m.openSettings()
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	if len(m.config.WorkingDirs) != 2 {
		t.Fatal("removing entries from the draft changed the live configuration")
	}
	m.Update(m.saveSettings()())
	saved, err = config.Load(base, path)
	if err != nil || len(saved.WorkingDirs) != 0 || m.settings != nil || len(m.directories) != 0 ||
		!strings.Contains(m.View(), "No working directories") {
		t.Fatalf("removing the last root did not return to the empty workspace: %v, %v", saved.WorkingDirs, err)
	}
}

func TestFileBrowsingAndDisabledOperations(t *testing.T) {
	t.Setenv("PATH", "")
	base := t.TempDir()
	root := filepath.Join(base, "work")
	mp4 := filepath.Join(root, "same.mp4")
	xml := filepath.Join(root, "same.xml")
	writeFixture(t, mp4, "media")
	writeFixture(t, xml, "xml")
	m := workspaceModel(t, base, "working_dirs = ['work']\n")
	m.Init()
	m.finishScan(t, root)
	if len(m.rows) != 4 || m.rows[2].node.path != mp4 || m.rows[3].node.path != xml {
		t.Fatalf("same-stem files were not shown independently: %+v", m.rows)
	}
	m.selectPath(mp4)
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.details || !strings.Contains(m.View(), "Pending probe") {
		t.Fatal("file details did not show the pending probe")
	}
	// When the tool becomes available the selected file gains details in place.
	tool := filepath.Join(base, "ffprobe")
	if err := os.WriteFile(tool, []byte(`#!/bin/sh
if [ "$1" = "-version" ]; then echo "ffprobe version 1.0"; exit 0; fi
echo '{"streams":[{"codec_type":"video","codec_name":"av1","width":1280,"height":720}],"format":{"format_name":"mp4"}}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	// The check completes before the in-flight refresh has delivered its
	// last message. It must trigger a second pass with the new tool.
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	m.dependencyManager = &deps.Manager{Bin: base, Temp: base, SearchFile: filepath.Join(base, "paths.toml")}
	m.Update(m.checkTools(nil, nil)())
	m.finishScan(t, root)
	if m.current().path != mp4 || !strings.Contains(m.View(), "av1 1280×720") {
		t.Fatal("metadata was not updated on the selected node")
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
	if left.Directory != first || right.Directory != other || left.Stamp.Identity == right.Stamp.Identity {
		t.Fatalf("same relative path shared a file record: left=%+v right=%+v", left, right)
	}
	if len(m.tree.children) != 2 || m.tree.children[0].name != other || m.tree.children[1].name != first ||
		m.tree.children[0].children[0].path != emptyFolder {
		t.Fatalf("workspace order, root labels or internal hierarchy changed: %+v", m.tree.children)
	}
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Season01 EP01")})
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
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
	m.finishScan(t, other)
	m.finishScan(t, first)
	if m.current().path != leftFile || m.directories[first].files[relative].Confirmed ||
		m.directories[first].err == nil || m.directories[other].err != nil || !m.directories[other].files["new.xml"].Confirmed ||
		!strings.Contains(m.View(), "Scan failed") || !strings.Contains(m.View(), "Unconfirmed") {
		t.Fatalf("offline cache or healthy refresh is missing from the workspace:\n%s", m.View())
	}
}

func TestRemoveAndReaddWhileScanning(t *testing.T) {
	base := t.TempDir()
	root, other := filepath.Join(base, "work"), filepath.Join(base, "other")
	writeFixture(t, filepath.Join(root, "old.xml"), "old")
	writeFixture(t, filepath.Join(other, "other.xml"), "xml")
	m := workspaceModel(t, base, "working_dirs = ['work', 'other']\n")
	m.Init()
	previous := m.scans[root]
	m.Update(nextScanMessage(t, previous)) // cache
	discovered := nextScanMessage(t, previous)

	m.openSettings()
	m.key(tea.KeyMsg{Type: tea.KeyDelete})
	m.Update(m.saveSettings()())
	if m.selectPath(root) {
		t.Fatal("unregistered directory remained visible")
	}
	if err := os.Remove(filepath.Join(root, "old.xml")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "new.xml"), "new")
	m.openSettings()
	m.Update(m.browseTo(root)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(m.saveSettings()())
	m.Update(discovered)
	if m.selectPath(filepath.Join(root, "old.xml")) {
		t.Fatal("an old observation reappeared after re-registration")
	}
	m.finishScan(t, root)
	m.finishScan(t, other)
	if !m.selectPath(filepath.Join(root, "new.xml")) || !m.selectPath(filepath.Join(other, "other.xml")) {
		t.Fatal("the re-added and independent directories did not finish scanning")
	}
}

func TestStandaloneSetupChecksToolsAndCanRemoveLastSearchPath(t *testing.T) {
	t.Setenv("PATH", "")
	root := t.TempDir()
	manager := &deps.Manager{Base: root, Bin: root, Temp: root, SearchFile: filepath.Join(root, "paths.toml")}
	if err := manager.SavePaths([]string{"custom"}); err != nil {
		t.Fatal(err)
	}
	m := newModel()
	m.dependencyManager, m.setup = manager, &setupModel{}
	m.Update(m.Init()())
	if !strings.Contains(m.View(), "Missing") {
		t.Fatalf("initial check failed: %s", m.View())
	}
	m.key(tea.KeyMsg{Type: tea.KeyDown})
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "custom") {
		t.Fatal("saved search path is missing")
	}
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyDelete})())
	if paths, err := manager.SearchPaths(); err != nil || len(paths) != 0 || !strings.Contains(m.View(), "Local check complete") {
		t.Fatalf("remaining paths: %v, %v, %s", paths, err, m.View())
	}
}

func TestSetupOffersMissingToolsAndManualInstructions(t *testing.T) {
	m := newModel()
	m.dependencyManager = &deps.Manager{Bin: t.TempDir()}
	m.dependencies = make(deps.Report)
	for _, name := range deps.Names {
		m.dependencies[name] = deps.Status{Ready: true}
	}
	m.setup = &setupModel{}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if cmd := m.setupKey(enter); cmd != nil || m.setup.page != setupHome || len(m.setup.assets) != 0 {
		t.Fatal("ready tools were offered for installation")
	}

	m.setup.cursor = 2
	m.setupKey(enter)
	if m.setup.page != setupHome || !strings.Contains(m.setupView(), "nabe setup --manual") {
		t.Fatal("manual installation should point to the command-line instructions")
	}
	if len(deps.Assets()) == 0 {
		return
	}

	delete(m.dependencies, deps.FFprobe)
	m.setup.cursor = 0
	m.setupKey(enter)
	if m.setup.page != setupConfirm || len(m.setup.assets) != 1 {
		t.Fatalf("missing FFprobe should be offered as a single locked download: %+v", m.setup.assets)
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
	db, err := scanner.Open(t.Context(), filepath.Join(base, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	m.scanner = db
	t.Cleanup(func() {
		m.stopScans()
		db.Close()
	})
	return m
}

func (m *model) finishScan(t *testing.T, path string) {
	t.Helper()
	for m.scans[path] != nil {
		m.Update(nextScanMessage(t, m.scans[path]))
	}
}

func nextScanMessage(t *testing.T, session *scanSession) scanMsg {
	t.Helper()
	select {
	case msg := <-session.events:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatalf("scan stalled: %s", session.directory)
		return scanMsg{}
	}
}
