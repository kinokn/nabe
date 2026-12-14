package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/media"
	"nabe/internal/workspace"
)

func (m *model) press(keys ...string) {
	for _, key := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		if k, ok := map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "space": tea.KeySpace, "left": tea.KeyLeft, "right": tea.KeyRight, "down": tea.KeyDown, "up": tea.KeyUp, "end": tea.KeyEnd, "tab": tea.KeyTab, "del": tea.KeyDelete, "ctrl+r": tea.KeyCtrlR, "ctrl+u": tea.KeyCtrlU}[key]; ok {
			msg = tea.KeyMsg{Type: k}
		}
		_, cmd := m.Update(msg)
		if m.saving || cmd != nil && m.exporting != nil && m.exporting.pending != nil {
			m.Update(cmd())
		}
	}
}

func TestDirectDirectoryManagementAndSelection(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "A"), filepath.Join(base, "B")
	video := filepath.Join(a, "folder/a.mkv")
	xml := filepath.Join(a, "folder/a.xml")
	writeFixture(t, video, "123")
	writeFixture(t, xml, "123")
	writeFixture(t, filepath.Join(b, "other.xml"), "12")
	m := workspaceModel(t, base, "")
	m.Init()
	for _, root := range []string{a, b} {
		m.press("d")
		m.Update(m.browseTo(root)())
		m.press("enter")
		m.finishScan(t, root)
	}
	if len(m.selected) != 0 || !slices.Equal(m.config.WorkingDirs, []string{a, b}) {
		t.Fatal(m.View())
	}
	m.selectPath(a)
	m.press("left", "space")
	if len(m.selected) != 2 || m.tree.checked == m.tree.eligible || !strings.Contains(m.View(), "[-]") {
		t.Fatal(m.View())
	}
	m.press("/", "other", "enter", "esc")
	if len(m.selected) != 2 {
		t.Fatal("search cleared checkboxes")
	}
	m.selectPath("")
	m.press("space")
	if len(m.selected) != 3 {
		t.Fatal("root did not include collapsed directories")
	}
	m.press("space")
	if len(m.selected) != 0 {
		t.Fatal("root failed to clear selection")
	}
	m.press("space")
	writeFixture(t, filepath.Join(b, "new.xml"), "123")
	writeFixture(t, xml, "replacement")
	m.press("r")
	m.finishScan(t, a)
	m.finishScan(t, b)
	if len(m.selected) != 2 || m.selected[video] != m.files[video].Stamp {
		t.Fatalf("refresh transferred or forgot choices: %v", m.selected)
	}
	m.selectPath(a)
	m.press("x")
	if len(m.selected) != 1 || len(m.files) != 2 || m.selectPath(a) {
		t.Fatal(m.View())
	}
	if data, err := os.ReadFile(video); err != nil || string(data) != "123" {
		t.Fatal("unregister modified media")
	}
}

func TestFilterEditingAndHiddenFiles(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	xml, video := filepath.Join(root, "a.xml"), filepath.Join(root, "a.flv")
	writeFixture(t, xml, "1")
	writeFixture(t, video, "2")
	m := workspaceModel(t, base, "working_dirs=['clips']")
	m.Init()
	m.finishScan(t, root)
	if !slices.Contains(m.config.Filter.Extensions, ".xml") {
		t.Fatal("XML disabled by default")
	}
	m.press("space", "f", "enter", "space", "enter")
	if !strings.Contains(m.View(), "1/2") || !strings.Contains(m.View(), "a.flv") || len(m.selected) != 2 {
		t.Fatal(m.View())
	}
	m.press("esc", "f", "down", "enter", "*.xml")
	if !strings.Contains(m.View(), "1/2") || !strings.Contains(m.View(), "a.xml") {
		t.Fatal(m.View())
	}
	m.press("enter", "s")
	if m.selectPath(video) || !m.selectPath(xml) || len(m.selected) != 1 || m.selected[xml] != m.files[xml].Stamp {
		t.Fatal(m.View())
	}
	m.press("v")
	if !m.selectPath(video) {
		t.Fatal("show all did not reveal video")
	}
	m.press("space", "/", "flv", "enter")
	if len(m.selected) != 1 || m.selected[xml] != m.files[xml].Stamp || !strings.Contains(m.View(), "Excluded") {
		t.Fatal(m.View())
	}
	m.press("esc", "v", "f", "ctrl+r", "down", "down", "enter", "[")
	if !strings.Contains(m.View(), "Invalid") || !strings.Contains(m.View(), "EP*,*.xml") {
		t.Fatal(m.View())
	}
	m.press("esc", "down", "enter", "space", "enter", "down", "enter", "..1", "enter", "down", "enter", "7d", "enter", "down", "enter", "1280..", "enter", "down", "enter", "..1080", "enter", "down", "enter", "..90", "enter", "down", "right", "down", "right", "s")
	saved, err := config.Load(base, filepath.Join(base, "nabe.toml"))
	if err != nil || saved.Filter.Output != "yes" || saved.Filter.Danmaku != "yes" || saved.Filter.Modified != "7d" || saved.Filter.Size != "..1" || saved.Filter.Height != "..1080" || saved.Filter.Width != "1280.." || saved.Filter.Duration != "..90" || !slices.Equal(saved.Filter.Codec, []string{"h264"}) || len(saved.Filter.Extensions) != 0 {
		t.Fatalf("saved %+v, %v\n%s", saved.Filter, err, m.View())
	}
	m.press("f", "ctrl+r", "s")
	if !m.selectPath(video) || len(m.selected) != 1 {
		t.Fatal("new matches were selected or previous choice lost")
	}
}

func TestGroupsReferencesAndDetails(t *testing.T) {
	base := t.TempDir()
	root, archive := filepath.Join(base, "clips"), filepath.Join(base, "archive")
	src := filepath.Join(root, "a.flv")
	remote := filepath.Join(archive, "a.av1.mp4")
	for _, path := range []string{src, filepath.Join(root, "a.xml"), filepath.Join(root, "a.av1 (1).mp4"), filepath.Join(root, "a.av1 (1).av1.mp4"), remote} {
		writeFixture(t, path, "abc")
	}
	m := workspaceModel(t, base, "working_dirs=['clips','archive']")
	m.Init()
	m.finishScan(t, root)
	m.finishScan(t, archive)
	m.selectPath(src)
	group := m.current().parent
	if !group.group || len(group.children) != 5 || len(m.links.Outputs[src]) != 2 {
		t.Fatal(m.View())
	}
	m.selectPath(group.path)
	m.press("left", "space", "right")
	if stats, _ := m.stats(); len(m.selected) != 5 || !strings.Contains(stats, "5 selected · 15 B") {
		t.Fatal(m.View())
	}
	if !m.selectPath(group.path + "\x00" + remote) {
		t.Fatal(m.View())
	}
	m.press("space")
	if !m.selectPath(remote) || m.current().checked != 0 || len(m.selected) != 4 {
		t.Fatal("reference has separate checkbox")
	}
	for path, codec := range map[string]string{src: "hevc", remote: "h264"} {
		f := m.files[path]
		f.Media = &media.Info{Streams: []media.Stream{{Type: "video", Codec: codec, Width: 1920, Height: 1080, FPS: "60/1"}}}
		m.files[path] = f
	}
	if !strings.Contains(m.View(), "Potential sources") {
		t.Fatal(m.View())
	}
	m.selectPath(src)
	details := strings.Join(m.detailLines(200), "\n")
	if strings.Count(details, "1920×1080") != 1 || !strings.Contains(details, "HEVC → H.264") || !strings.Contains(details, "a.av1 (1).mp4") || !strings.Contains(details, archive) || !strings.Contains(details, "Danmaku: Yes") {
		t.Fatal(details)
	}
	for _, lang := range []string{"zh", "en"} {
		m.setLanguage(lang)
		for _, size := range []tea.WindowSizeMsg{{Width: 40, Height: 12}, {Width: 60, Height: 20}, {Width: 80, Height: 24}, {Width: 95, Height: 20}, {Width: 96, Height: 20}, {Width: 100, Height: 28}, {Width: 120, Height: 35}} {
			m.Update(size)
			if strings.Contains(m.View(), "│") != (size.Width >= 96) {
				t.Fatal(m.View())
			}
			for _, key := range []string{"tab", "tab", "f", "enter", "end", "esc", "tab", "esc", "esc", "a", "tab", "esc", "esc", "?", "esc"} {
				m.press(key)
				lines := strings.Split(m.View(), "\n")
				if len(lines) != size.Height {
					t.Fatalf("height %d: %s", len(lines), m.View())
				}
				for _, line := range lines {
					if ansi.StringWidth(line) != size.Width {
						t.Fatalf("width %d: %q", size.Width, line)
					}
				}
			}
		}
	}
	m.press("f", "down", "enter", "*.flv", "enter", "end", "right", "up", "right", "s")
	if m.selectPath(remote) || !m.selectPath(src) || len(m.selected) != 1 || m.selected[src] != m.files[src].Stamp {
		t.Fatal("hidden XML or output changed associations or remained selected", m.View())
	}

}

func TestManualOverridesPersistAndDoNotGrantSelection(t *testing.T) {
	base := t.TempDir()
	root, archive := filepath.Join(base, "clips"), filepath.Join(base, "archive")
	a, b, xml, out, remote := filepath.Join(root, "a.flv"), filepath.Join(root, "b.flv"), filepath.Join(root, "a.xml"), filepath.Join(root, "a.mp4"), filepath.Join(archive, "hidden.mp4")
	for _, p := range []string{a, b, xml, out, remote} {
		writeFixture(t, p, "a")
	}
	m := workspaceModel(t, base, "working_dirs=['clips','archive']\n[filter]\nexclude=['hidden*']")
	m.Init()
	m.finishScan(t, root)
	m.finishScan(t, archive)
	m.selectPath(out)
	m.press("a", "/", "b.flv", "enter", "enter")
	if !slices.Equal(m.links.Inputs[out], []string{b}) || m.current().parent.name != "b" {
		t.Fatal(m.View())
	}
	m.selectPath(xml)
	if m.current().parent.name != "a" {
		t.Fatal("moving output moved its sibling XML")
	}
	m.press("a", "/", "b.flv", "enter", "enter")
	if !slices.Equal(m.links.Videos[xml], []string{b}) || m.current().parent.name != "b" {
		t.Fatal(m.View())
	}
	m.selectPath(archive)
	m.press("left")
	m.selectPath(xml)
	m.press("a", "/", "hidden", "enter", "enter")
	if n := m.current(); n.fileKey != xml || n.path == xml || !n.parent.group {
		t.Fatal("did not reveal the cross-directory reference", m.View())
	}
	saved, err := config.Load(base, filepath.Join(base, "nabe.toml"))
	if err != nil || saved.Links[xml].Target != remote || saved.Links[out].Target != b {
		t.Fatalf("%+v %v", saved.Links, err)
	}
	restarted := newModel()
	restarted.config = saved
	restarted.files = m.files
	restarted.syncDirectories(nil, nil)
	if !slices.Equal(restarted.links.XML[remote], []string{xml}) || restarted.selectPath(remote) || len(restarted.selected) != 0 {
		t.Fatal(restarted.View())
	}
	restarted.press("f", "ctrl+r", "s")
	restarted.selectPath("")
	restarted.press("space", "e")
	d := restarted.exporting
	if d == nil || len(d.videos.paths) != 4 || len(d.xml.paths) != 1 || d.entries[remote].XML.Path != xml || d.entries[a].XML.Path != "" {
		t.Fatal("manual XML and its reference must export once", restarted.View())
	}
	restarted.press("esc", "space")
	restarted.selectPath(xml)
	restarted.press("a", "u")
	if len(restarted.links.Videos[xml]) != 0 || restarted.config.Links[xml].Target != "" {
		t.Fatal("unlink fell back to automatic XML")
	}
	restarted.press("a", "r")
	if len(restarted.links.Videos[xml]) != 2 || len(restarted.selected) != 0 {
		t.Fatal(restarted.View())
	}
	restarted.selectPath(b)
	restarted.press("a", "/", "a.mp4", "enter", "enter")
	if restarted.current().parent.parent.path != root || len(restarted.links.Inputs[b]) != 1 {
		t.Fatal("circular output did not stay flat")
	}
}

func TestProbeFilterStatesDuringScan(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "work")
	path := filepath.Join(root, "clip.mkv")
	writeFixture(t, path, "video")
	m := workspaceModel(t, base, "working_dirs=['work']\n[filter]\ncodec=['hevc']")
	m.Init()
	m.finishScan(t, root)
	if !strings.Contains(m.View(), "Waiting for probe 1 · Unknown 0") {
		t.Fatal(m.View())
	}
	m.press("v")
	if !m.selectPath(path) || m.matches[path] != workspace.Waiting {
		t.Fatal(m.View())
	}
	tool := filepath.Join(base, "badprobe")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho broken >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	m.dependencies = deps.Report{deps.FFprobe: {Ready: true, Path: tool}}
	m.press("r", "space")
	m.finishScan(t, root)
	if m.matches[path] != workspace.Undetermined || len(m.selected) != 0 || !strings.Contains(m.View(), "broken") {
		t.Fatal(m.View())
	}
	m.press("v", "f")
	if !strings.Contains(m.View(), "Waiting for probe 0 · Unknown 1") {
		t.Fatal(m.View())
	}
	m.press("ctrl+r")
	if strings.Contains(m.View(), "Unknown") || !strings.Contains(m.View(), "1/1") {
		t.Fatal("preview used saved rules", m.View())
	}
}

func TestRejectedFilterSaveKeepsLiveSelection(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "work")
	writeFixture(t, filepath.Join(root, "a.xml"), "x")
	m := workspaceModel(t, base, "working_dirs=['work']")
	m.Init()
	m.finishScan(t, root)
	m.press("space", "f", "enter", "space", "enter")
	writeFixture(t, filepath.Join(base, "nabe.toml"), "# external edit")
	m.press("s")
	if m.editor == nil || len(m.selected) != 1 || !strings.Contains(m.View(), "reload or restart") {
		t.Fatalf("save error did not preserve draft and selection: %s", m.View())
	}
	m.press("esc")
	if !m.selectPath(filepath.Join(root, "a.xml")) || m.current().checked != 1 {
		t.Fatal(m.View())
	}
}

func TestManualLinkChecksBothFilesAcrossRefresh(t *testing.T) {
	base := t.TempDir()
	root, archive := filepath.Join(base, "clips"), filepath.Join(base, "archive")
	xml, video := filepath.Join(root, "a.xml"), filepath.Join(archive, "b.mp4")
	auto := filepath.Join(root, "a.flv")
	for _, p := range []string{xml, video, auto} {
		writeFixture(t, p, "old")
	}
	m := workspaceModel(t, base, "working_dirs=['clips','archive']")
	m.Init()
	m.finishScan(t, root)
	m.finishScan(t, archive)
	m.selectPath(xml)
	m.press("a", "/", "b.mp4", "enter", "enter")
	refresh := func() {
		m.press("r")
		m.finishScan(t, root)
		m.finishScan(t, archive)
	}
	writeFixture(t, xml, "updated XML")
	writeFixture(t, video, "updated video")
	refresh()
	if !slices.Equal(m.links.Videos[xml], []string{video}) {
		t.Fatal("ordinary writes broke assignment", m.View())
	}
	if err := os.Rename(archive, archive+".offline"); err != nil {
		t.Fatal(err)
	}
	refresh()
	if m.files[video].Confirmed || m.config.Links[xml].Target != video || m.directories[archive].err == nil {
		t.Fatal("offline cache was trusted or assignment lost", m.View())
	}
	if err := os.Rename(archive+".offline", archive); err != nil {
		t.Fatal(err)
	}
	refresh()
	if !m.files[video].Confirmed || !slices.Equal(m.links.Videos[xml], []string{video}) {
		t.Fatal("original did not resume", m.View())
	}
	if err := os.Remove(video); err != nil {
		t.Fatal(err)
	}
	refresh()
	if len(m.links.Videos[xml]) != 0 {
		t.Fatal("missing target fell back to same-name video")
	}
	writeFixture(t, video, "replacement")
	refresh()
	m.selectPath(xml)
	if len(m.links.Videos[xml]) != 0 || len(m.links.XML[video]) != 0 || !strings.Contains(m.View(), "Target missing") {
		t.Fatal("link transferred to a new target", m.View())
	}
	m.press("a", "u")
	if err := os.Rename(xml, xml+".old"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, xml, "replacement")
	refresh()
	if !slices.Equal(m.links.Videos[xml], []string{auto}) || !strings.Contains(m.View(), "File replaced") {
		t.Fatal("replacement inherited the old file's detachment", m.View())
	}
}

func TestMovingAnIntermediateEncodeLeavesAutomaticGroupIntact(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "clips")
	for _, name := range []string{"a.flv", "a.mkv", "a.av1.mp4", "a.av1.xml", "a.av1.av1.mp4", "b.flv", "archive/b.flv", "archive/a.av1.av1.mp4"} {
		writeFixture(t, filepath.Join(dir, name), name)
	}
	m := workspaceModel(t, base, "working_dirs=['clips']")
	m.Init()
	m.finishScan(t, dir)
	mid := filepath.Join(dir, "a.av1.mp4")
	last := filepath.Join(dir, "a.av1.av1.mp4")
	xml := filepath.Join(dir, "a.av1.xml")
	m.selectPath(mid)
	if len(m.links.Inputs[mid]) != 2 || m.current().parent.name != "a" {
		t.Fatal(m.View())
	}
	ref := m.current().parent.path + "\x00" + filepath.Join(dir, "archive/a.av1.av1.mp4")
	m.press("a", "/", "clips/b.flv", "enter", "enter")
	if m.current().parent.name != "b" || !slices.Equal(m.links.Inputs[mid], []string{filepath.Join(dir, "b.flv")}) {
		t.Fatal(m.View())
	}
	for _, keys := range [][]string{nil, {"a", "u"}, {"a", "/", "archive/b.flv", "enter", "enter"}, {"a", "r"}} {
		m.selectPath(mid)
		m.press(keys...)
		for _, path := range []string{xml, last, ref} {
			if !m.selectPath(path) || m.current().parent.name != "a" {
				t.Fatal("unrelated row moved", m.View())
			}
		}
		if !slices.Equal(m.links.Inputs[last], []string{mid}) || !slices.Equal(m.links.Videos[xml], []string{mid}) {
			t.Fatal("downstream links changed")
		}
	}
	if len(m.links.Inputs[mid]) != 2 {
		t.Fatal("automatic candidates not restored")
	}
}

func TestMultiSelectRequiresExplicitAny(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "clips")
	writeFixture(t, filepath.Join(dir, "a.xml"), "x")
	writeFixture(t, filepath.Join(dir, "a.mp4"), "v")
	m := workspaceModel(t, base, "working_dirs=['clips']")
	m.Init()
	m.finishScan(t, dir)
	m.press("f", "ctrl+r")
	for _, item := range []string{".xml", "H.264"} {
		m.press("enter")
		if view := m.View(); !strings.Contains(view, "Any (all)") || !strings.Contains(view, item) || !strings.Contains(view, "2/2") {
			t.Fatal(view)
		}
		m.press("space", "space")
		if view := m.View(); !strings.Contains(view, "[x] "+item) || !strings.Contains(view, "1/2") || !strings.Contains(view, "Del for Any") {
			t.Fatal(view)
		}
		m.press("del")
		if !strings.Contains(m.View(), "2/2") {
			t.Fatal(m.View())
		}
		m.press("enter", "down", "down", "down")
	}
}

func TestNarrowWorkspaceKeepsFilenameAndActions(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	path := filepath.Join(root, "很长的节目名字第一季特别篇第07集.mkv")
	writeFixture(t, path, "v")
	m := workspaceModel(t, base, "working_dirs=['clips']\n[filter]\ninclude=['很长的节目名字第一季特别篇*']\ncodec=['hevc']\nheight='720..'")
	m.Init()
	m.finishScan(t, root)
	m.press("v", "end")
	for _, lang := range []string{"zh", "en"} {
		m.setLanguage(lang)
		for _, w := range []int{40, 60, 80, 96} {
			m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
			view := m.View()
			if !strings.Contains(view, "7集.mkv") || !strings.Contains(view, "Tab") || !strings.Contains(view, "?") {
				t.Fatal(view)
			}
			m.press("f")
			for _, key := range []string{"enter", "esc", "esc", "a", "esc"} {
				lines := strings.Split(m.View(), "\n")
				hints := strings.Join(lines[len(lines)-2:], " ")
				if len(lines) != 20 || strings.Contains(hints, "…") || m.editor != nil && !strings.Contains(hints, "Esc") {
					t.Fatal(m.View())
				}
				m.press(key)
			}
		}
	}
}

func TestFocusAndDraftAcrossResize(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	video := filepath.Join(root, "节目👩‍💻é.flv")
	writeFixture(t, video, "video")
	writeFixture(t, filepath.Join(root, "节目👩‍💻é.xml"), "xml")
	m := workspaceModel(t, base, "working_dirs=['clips']")
	m.Init()
	m.finishScan(t, root)
	m.selectPath(video)
	m.press("space", "enter", "space", "a", "x")
	if !m.details || len(m.selected) != 1 || m.linking != nil {
		t.Fatal(m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.press("end", "esc")
	if m.current().fileKey != video || m.details || !strings.Contains(m.View(), "节目👩‍💻é.flv") {
		t.Fatal(m.View())
	}

	m.press("f", "enter", "space", "esc", "down", "enter", "s", "q", "?", "v")
	if m.help || m.editor.input.Value() != "sq?v" || !slices.Contains(m.editor.draft.Extensions, ".xml") {
		t.Fatal(m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 39, Height: 11})
	m.press("enter", "space")
	if !m.editor.input.Focused() || m.editor.input.Value() != "sq?v" || !strings.Contains(m.View(), "40×12") {
		t.Fatal(m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	if !strings.Contains(m.View(), "sq?v") || !strings.Contains(m.View(), "0/2") {
		t.Fatal(m.View())
	}
	m.press("esc", "down", "down", "t", "prores", "enter", "tab", "space", "enter")
	if !m.editor.preview || !strings.Contains(m.View(), "1/2") || !strings.Contains(m.View(), "PRORES") {
		t.Fatal(m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if strings.Contains(m.View(), "Extension") || !strings.Contains(m.View(), "clips/节目👩‍💻é.xml") {
		t.Fatal(m.View())
	}
	m.press("esc", "s")
	if !slices.Equal(m.config.Filter.Codec, []string{"prores"}) || len(m.selected) != 0 {
		t.Fatal(m.View())
	}
}

func TestSmallFilterSummaryAndPreviewScroll(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	for _, letter := range "abcdefghijklmnop" {
		writeFixture(t, filepath.Join(root, string(letter)+".xml"), "file")
	}
	m := workspaceModel(t, base, "working_dirs=['clips']\n[filter]\ninclude=['*.xml']\nexclude=['unused*']\ncodec=['hevc']\nsize='0..100'\nwidth='800..'\nheight='400..'\nduration='..3600'\noutput='yes'\ndanmaku='no'")
	m.Init()
	m.finishScan(t, root)
	for _, lang := range []string{"en", "zh"} {
		m.setLanguage(lang)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
		if !strings.Contains(m.View(), "+") || !strings.Contains(m.View(), "16/16") {
			t.Fatal(m.View())
		}
		m.press("f", "tab", "end")
		if !strings.Contains(m.View(), "p.xml") || !strings.Contains(m.View(), "Esc") {
			t.Fatal(m.View())
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
		if !strings.Contains(m.View(), "a.xml") || !strings.Contains(m.View(), "p.xml") {
			t.Fatal(m.View())
		}
		m.press("esc", "esc")
	}
}

func TestPickerStaysOpenAfterFailedSave(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	writeFixture(t, filepath.Join(root, "a.xml"), "x")
	m := workspaceModel(t, base, "")
	m.Update(m.browseTo(root)())
	writeFixture(t, filepath.Join(base, "nabe.toml"), "# external edit")
	m.press("enter")
	if m.picker == nil || m.picker.path != root || !strings.Contains(m.View(), "Save failed") || len(m.config.WorkingDirs) != 0 {
		t.Fatal(m.View())
	}
}
