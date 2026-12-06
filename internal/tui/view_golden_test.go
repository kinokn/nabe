package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestViewGolden(t *testing.T) {
	cases := []struct {
		name                        string
		language                    string
		width, height               int
		cleanup, scanning, encoding bool
	}{
		{"recordings-wide-en", "en", 100, 22, false, false, false},
		{"recordings-narrow-zh", "zh", 48, 15, true, false, false},
		{"recordings-scanning-en", "en", 104, 25, false, true, false},
		{"recordings-encoding-en", "en", 104, 30, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel(t)
			m.setLanguage(tc.language)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			if tc.cleanup {
				m.mainKey("2")
				m.expanded[m.index[fixturePath].key] = true
				m.project(m.index[fixturePath])
				m.treeKey(" ")
			}
			if tc.scanning {
				m.scan, m.scanCount = make(chan scanMsg), 2
				r := m.records[fixturePath]
				r.Source.Info, r.Danmaku.Info = nil, nil
				m.records[fixturePath] = r
				m.rebuildTree()
				m.project(m.index[fixturePath])
				m.treeKey(" ")
				m.selectFiltered()
				if m.selected[fixturePath] {
					t.Fatal("loading recording was selected")
				}
				clear(m.selected)
			}
			if tc.encoding {
				path, err := filepath.Rel(m.config.Source, fixturePath)
				if err != nil {
					t.Fatal(err)
				}
				m.restoreJobs([]store.Task{
					{Path: "直播間/录制-20260827.flv", Status: "done"},
					{Path: "直播間/录制-20260829.flv", Status: "queued"},
					{Path: filepath.ToSlash(path), Status: "queued"},
				})
				m.applyTask(taskUpdate{Event: encoder.Event{Kind: encoder.TaskStarted, Path: fixturePath}})
				m.applyTask(taskUpdate{Event: encoder.Event{Kind: encoder.TaskDuration, Path: fixturePath, Duration: 180}})
				m.applyTask(taskUpdate{Event: encoder.Event{Kind: encoder.TaskProgress, Path: fixturePath, FPS: 72.5, Speed: 2.5, Seconds: 90}})
			}
			m.project(m.index[fixturePath])
			checkViewGolden(t, tc.name, m.View())
		})
	}
	t.Run("details-narrow-zh", func(t *testing.T) {
		m := testModel(t)
		m.setLanguage("zh")
		m.Update(tea.WindowSizeMsg{Width: 28, Height: 36})
		r := m.records[fixturePath]
		r.Output = m.records["/source/直播間/录制-20260827.flv"].Output
		r.Output.Path = filepath.Join(filepath.Dir(r.Output.Path), filesystem.Stem(filepath.Base(r.Source.Path))+".mp4")
		m.records[fixturePath] = r
		m.rebuildTree()
		m.mainKey("2")
		record := m.index[fixturePath]
		m.expanded[record.key] = true
		for _, child := range record.children {
			if child.path == record.record.Output.Path {
				m.project(child)
				break
			}
		}
		source, output := &m.details[sourceDetail], &m.details[outputDetail]
		source.file, output.file = r.Source, r.Output.File
		source.info.Streams = []encoder.Stream{{Type: "video", Codec: "hevc", Width: 1920, Height: 1080, FPS: "60/1"}}
		output.info.Streams = []encoder.Stream{{Type: "video", Codec: "av1", Width: 1280, Height: 720, FPS: "30000/1001"}}
		source.info.Format.Duration, source.info.Format.Bitrate = "123", "4500000"
		output.info.Format.Duration, output.info.Format.Bitrate = "124", "980000"
		m.mainKey("tab")
		checkViewGolden(t, "details-narrow-zh", m.View())
	})
}

func checkViewGolden(t *testing.T, name, view string) {
	t.Helper()
	lines := strings.Split(ansi.Strip(view), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	got := strings.Join(lines, "\n") + "\n"
	dir := filepath.Join("testdata", "golden")
	path := filepath.Join(dir, name+".txt")
	if os.Getenv("NABE_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("view differs from %s\nwant:\n%s\ngot:\n%s", path, want, got)
	}
}
