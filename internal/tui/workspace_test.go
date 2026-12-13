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
		if m.saving {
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
	m.press("space", "f", "space")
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
	if !strings.Contains(m.View(), "invalid glob") {
		t.Fatal(m.View())
	}
	m.press("esc", "down", "space", "down", "enter", "..1", "enter", "down", "enter", "7d", "enter", "down", "enter", "1280..", "enter", "down", "enter", "..1080", "enter", "down", "enter", "..90", "enter", "down", "right", "down", "right", "s")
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
	if len(m.selected) != 5 || !strings.Contains(m.stats(false), "5 selected · 15 B") {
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
	if !strings.Contains(m.View(), "Potential inputs") {
		t.Fatal(m.View())
	}
	m.selectPath(src)
	details := strings.Join(m.detailLines(200), "\n")
	if strings.Count(details, "1920×1080") != 1 || !strings.Contains(details, "HEVC → H264") || !strings.Contains(details, "a.av1 (1).mp4") || !strings.Contains(details, archive) || !strings.Contains(details, "Danmaku Yes") {
		t.Fatal(details)
	}
	for _, lang := range []string{"zh", "en"} {
		m.setLanguage(lang)
		for _, w := range []int{24, 40, 85, 86, 110} {
			m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
			for _, key := range []string{"tab", "tab", "f", "esc", "a", "esc", "?", "esc"} {
				m.press(key)
				lines := strings.Split(m.View(), "\n")
				if len(lines) != 20 {
					t.Fatalf("height %d: %s", len(lines), m.View())
				}
				for _, line := range lines {
					if ansi.StringWidth(line) > w {
						t.Fatalf("width %d: %q", w, line)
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
	m.press("a", "/", "hidden", "enter", "enter")
	saved, err := config.Load(base, filepath.Join(base, "nabe.toml"))
	if err != nil || saved.Links[xml] != remote || saved.Links[out] != b {
		t.Fatalf("%+v %v", saved.Links, err)
	}
	restarted := newModel()
	restarted.config = saved
	restarted.files = m.files
	restarted.syncDirectories()
	if !slices.Equal(restarted.links.XML[remote], []string{xml}) || restarted.selectPath(remote) || len(restarted.selected) != 0 {
		t.Fatal(restarted.View())
	}
	restarted.selectPath(xml)
	restarted.press("a", "u")
	if len(restarted.links.Videos[xml]) != 0 || restarted.config.Links[xml] != "" {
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
}

func TestRejectedFilterSaveKeepsLiveSelection(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "work")
	writeFixture(t, filepath.Join(root, "a.xml"), "x")
	m := workspaceModel(t, base, "working_dirs=['work']")
	m.Init()
	m.finishScan(t, root)
	m.press("space", "f", "space")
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
