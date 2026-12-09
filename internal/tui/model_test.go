package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/media"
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
	for i := range 20 {
		if err := os.MkdirAll(filepath.Join(first, fmt.Sprintf("folder-%02d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(base, "nabe.toml")
	writeFixture(t, path, "working_dirs = []\n")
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
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyEnter})())
	m.Update(m.browseTo(first)())
	m.key(tea.KeyMsg{Type: tea.KeyPgDown})
	picker := m.picker
	if picker.cursor < 2 || !strings.Contains(strings.Join(m.pickerLines(80), "\n"), "› "+m.pickerEntries()[picker.cursor].label) {
		t.Fatal("page down did not bring the selected folder into view")
	}
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyEnter})())
	if picker.path == first || picker.cursor != 0 || len(m.settings.draft.WorkingDirs) != 0 {
		t.Fatal("browsing should reset the cursor and leave the draft alone")
	}
	m.Update(m.browseTo(first)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})())
	m.Update(m.browseTo(other)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.config.WorkingDirs) != 0 || !slices.Equal(m.settings.draft.WorkingDirs, []string{first, other}) {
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
	dir := m.directories[root]
	dir.files = map[string]fileindex.File{
		"same.mp4": {Path: mp4, Directory: root, RelativePath: "same.mp4", Kind: fileindex.Video, ProbeStatus: fileindex.Pending, Confirmed: true},
		"same.xml": {Path: xml, Directory: root, RelativePath: "same.xml", Kind: fileindex.XML, Confirmed: true},
	}
	m.rebuildTree()
	if len(m.rows) != 4 || m.rows[2].node.path != mp4 || m.rows[3].node.path != xml {
		t.Fatalf("same-stem files were not shown independently: %+v", m.rows)
	}
	m.selectPath(mp4)
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.details || !strings.Contains(m.View(), "Pending probe") {
		t.Fatal("file details did not show the pending probe")
	}
	// While a scan is in progress, a probe update changes the selected file's
	// details without replacing any tree nodes or moving the selection.
	dir.scan = &scanSession{directory: root}
	selected := m.current()
	probed := dir.files["same.mp4"]
	probed.ProbeStatus = fileindex.Ready
	probed.Media = &media.Info{Streams: []media.Stream{{Type: "video", Codec: "av1", Width: 1280, Height: 720}}}
	m.Update(scanMsg{session: dir.scan, probed: probed})
	if m.current() != selected || !strings.Contains(strings.Join(m.detailLines(70), "\n"), "av1 1280×720") {
		t.Fatal("metadata was not updated on the selected node")
	}
	dir.scan = nil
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
}

func TestAddAndRemoveWhileScanning(t *testing.T) {
	base := t.TempDir()
	slow, kept, added := filepath.Join(base, "slow"), filepath.Join(base, "kept"), filepath.Join(base, "added")
	slowFile := filepath.Join(slow, "slow.mp4")
	writeFixture(t, slowFile, "video")
	writeFixture(t, filepath.Join(kept, "kept.xml"), "xml")
	writeFixture(t, filepath.Join(added, "added.xml"), "xml")
	m := workspaceModel(t, base, "working_dirs = ['slow', 'kept']\n")
	index := m.scanner
	m.scanner = nil
	m.Init()
	m.scanner = index
	m.startScan(kept)
	keptSession := m.directories[kept].scan

	// This worker can be cancelled immediately but stays in its shutdown
	// phase until the test releases the tail.
	previousCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	previousDone := make(chan struct{})
	defer func() {
		select {
		case <-previousDone:
		default:
			close(previousDone)
		}
	}()
	previous := &scanSession{directory: slow, cancel: cancel}
	m.directories[slow].scan, m.scanTails[slow] = previous, previousDone

	m.openSettings()
	m.Update(m.openPicker()())
	m.Update(m.browseTo(added)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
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
	if previousCtx.Err() != context.Canceled {
		t.Fatal("removing the directory did not cancel its scan")
	}

	m.openSettings()
	m.Update(m.openPicker()())
	m.Update(m.browseTo(slow)())
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(m.saveSettings()())
	current := m.directories[slow].scan
	m.Update(scanMsg{session: previous, snapshot: map[string]fileindex.File{
		"late.mp4": {Path: filepath.Join(slow, "late.mp4"), Directory: slow, RelativePath: "late.mp4"},
	}, done: true})
	if m.directories[slow].files["late.mp4"].Path != "" || current == nil || current == previous ||
		m.directories[slow].scan != current || m.directories[kept].scan != keptSession || m.directories[added].scan != addedSession {
		t.Fatal("a retired scan affected the current workspace")
	}
	select {
	case msg := <-current.events:
		t.Fatalf("replacement scan started before the previous worker exited: %+v", msg)
	case <-time.After(75 * time.Millisecond):
	}
	close(previousDone)
	m.finishScan(t, kept)
	m.finishScan(t, added)
	m.finishScan(t, slow)
	if data, err := os.ReadFile(slowFile); err != nil || string(data) != "video" {
		t.Fatalf("unregistering changed media: %q, %v", data, err)
	}
}

func TestSetupOffersMissingToolsAndManualInstructions(t *testing.T) {
	m := newModel()
	m.dependencyManager = &deps.Manager{Bin: t.TempDir()}
	m.dependencies = make(deps.Report)
	for _, name := range deps.Names {
		m.dependencies[name] = deps.Status{Ready: true}
	}
	m.setup = m.newSetup(setupStandalone, nil)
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
		return msg
	case <-time.After(5 * time.Second):
		t.Fatalf("scan stalled: %s", session.directory)
		return scanMsg{}
	}
}
