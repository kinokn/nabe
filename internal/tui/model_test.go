package tui

import (
	"strings"
	"testing"

	"nabe/internal/filesystem"
	"nabe/internal/recording"

	"github.com/charmbracelet/x/ansi"
)

func testModel() *model {
	m := newModel()
	m.config.Source, m.directory = "/source", "/source"
	files := []recording.Recording{
		{Path: "/source/直播間/录制-20260828-あいうえお-🎮.flv"},
		{Path: "/source/直播間/录制-20260827.flv", Output: recording.Output{Verification: recording.Verified,
			File: recording.File{Path: "/output/录制-20260827.mp4", Stamp: filesystem.Stamp{Size: 200}}}},
		{Path: "/source/直播間/录制-20260829.flv"},
	}
	for i, size := range []int64{300, 500, 800} {
		files[i].Source = recording.File{Path: files[i].Path, Stamp: filesystem.Stamp{Size: size}}
		files[i].Danmaku.State = recording.DanmakuPresent
	}
	m.tree, m.index = makeTree(m.directory, files)
	m.expanded[m.directory], m.expanded["/source/直播間"] = true, true
	m.project("")
	return m
}

func TestTreeFilterAndSelection(t *testing.T) {
	m := testModel()
	file := "/source/直播間/录制-20260828-あいうえお-🎮.flv"
	m.project(file)
	m.treeKey(" ")
	if m.mark(m.index["/source/直播間"].pending) != "[-]" {
		t.Fatal("folder checkbox should represent partial selection")
	}
	m.query = "直播間 2026-08-28 あいう"
	m.project(file)
	if len(m.rows) != 3 || m.anchor() != file {
		t.Fatal("search should retain the matched file and ancestors")
	}
	if m.tree.stats.done != 1 || m.tree.stats.total != 3 {
		t.Fatal("search changed global totals")
	}
	m.query = ""
	m.filter = 2
	m.project(file)
	if len(m.rows) != 4 || m.anchor() != file || !m.selected[file] {
		t.Fatal("filter lost cursor or selection")
	}
}

func TestLayoutBounds(t *testing.T) {
	m := testModel()
	m.project("/source/直播間/录制-20260828-あいうえお-🎮.flv")
	for _, dims := range [][2]int{{120, 30}, {96, 20}, {63, 20}, {36, 14}, {24, 12}} {
		m.width, m.height = dims[0], dims[1]
		for focus := treePanel; focus <= queuePanel; focus++ {
			m.focus = focus
			lines := strings.Split(m.View(), "\n")
			if len(lines) > m.height {
				t.Fatalf("%v focus %d: got %d lines", dims, focus, len(lines))
			}
			for _, line := range lines {
				if width := ansi.StringWidth(line); width > m.width {
					t.Fatalf("%v: line width %d: %q", dims, width, line)
				}
			}
		}
	}
}

func TestPublishedRecordingUpdatesTotals(t *testing.T) {
	m := testModel()
	path := "/source/直播間/录制-20260828-あいうえお-🎮.flv"
	n := m.index[path]
	n.publish("/output/finished.mp4", 120)
	n.publish("/output/finished.mp4", 120)
	if m.tree.stats.done != 2 || m.tree.stats.matchedInput != 800 || m.tree.stats.output != 320 {
		t.Fatalf("unexpected totals: %+v", m.tree.stats)
	}
	if len(m.tree.pending) != 1 || fileStatus(*n.file) != "done" {
		t.Fatal("a published file should no longer be selectable")
	}
}

func TestHeaderKeepsTotalsLeftAndRootRight(t *testing.T) {
	m := testModel()
	m.directory = "/mnt/z/录制/房间-日文"
	english := m.header(104)
	first, second := ansi.Strip(english[0]), ansi.Strip(english[1])
	if !strings.HasSuffix(first, "Root "+m.directory) || !strings.HasPrefix(second, "3 Total") ||
		!strings.Contains(second, "33.3%") || !strings.HasSuffix(second, " ") {
		t.Fatalf("unexpected header: %q / %q", first, second)
	}
	m.setLanguage("zh")
	narrow := m.header(30)
	first = ansi.Strip(narrow[0])
	if !strings.HasPrefix(first, "Nabe") || !strings.Contains(first, "根目录 …") || !strings.HasSuffix(first, "日文") {
		t.Fatalf("unexpected narrow root: %q", first)
	}
}
