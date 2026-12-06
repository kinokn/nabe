package tui

import (
	"strings"
	"testing"

	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/recording"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const fixturePath = "/source/直播間/录制-20260828-あいうえお-🎮.flv"

func testModel() *model {
	m := newModel()
	m.config.Source, m.config.Output = "/source", "/output"
	m.config.Codec, m.config.Quality, m.config.Danmaku = deps.AV1, 28, true
	files := []recording.Recording{
		{Path: fixturePath},
		{Path: "/source/直播間/录制-20260827.flv", Output: recording.Output{Verification: recording.Verified,
			File: recording.File{Path: "/output/直播間/录制-20260827.mp4", Stamp: filesystem.Stamp{Size: 200}}}},
		{Path: "/source/直播間/录制-20260829.flv"},
	}
	m.records = make(map[string]recording.Recording)
	for i, r := range files {
		r.Source = recording.File{Path: r.Path, Stamp: filesystem.Stamp{Size: int64(300 + i*200)}}
		if i == 0 {
			r.Danmaku = recording.Danmaku{State: recording.DanmakuPresent, File: recording.File{
				Path: filesystem.Stem(r.Path) + ".xml", Stamp: filesystem.Stamp{Size: 10}}}
		}
		m.records[r.Path] = r
	}
	m.expanded["dir:/source/直播間"] = true
	m.rebuildTree()
	return m
}

func key(value string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)} }

func TestTreeFilterAndIndependentSelection(t *testing.T) {
	m := testModel()
	n := m.index[fixturePath]
	m.project(n)
	m.handleKey(key(" "))
	mark := m.selectionMarks()[n.parent]
	if mark.selected != 1 || mark.total != 2 {
		t.Fatalf("partial mark: %+v", mark)
	}
	m.handleKey(key("2"))
	m.handleKey(key(" "))
	if !m.selected[fixturePath] || !m.cleanupSelected[fixturePath] || !m.cleanupSelected[n.record.Danmaku.Path] {
		t.Fatal("modes should keep separate selections")
	}
	m.handleKey(key("u"))
	m.handleKey(key("1"))
	m.handleKey(key("/"))
	m.handleKey(key("直播間 2026-08-28 あいう"))
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.rows) != 3 || m.current().path != fixturePath || !m.selected[fixturePath] {
		t.Fatalf("search changed the selected recording: %+v", m.rows)
	}
	m.handleKey(key("f"))
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.selected[fixturePath] || m.confirm != nil || m.status != "status.unchecked_selection" {
		t.Fatal("filtered cached selection should be preserved and ineligible for execution")
	}
}

func TestLayoutBounds(t *testing.T) {
	m := testModel()
	m.project(m.index[fixturePath])
	for _, dims := range [][2]int{{120, 30}, {96, 20}, {63, 20}, {36, 14}, {24, 12}} {
		m.width, m.height = dims[0], dims[1]
		for focus := treePanel; focus <= queuePanel; focus++ {
			for _, language := range []string{"en", "zh"} {
				m.setLanguage(language)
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
}
