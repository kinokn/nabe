package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/encoder"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Exercise the real planner, tool checks, publisher, settings and scanner.
// The tool substitutes make the progress and cancellation points repeatable.
func reviewBatch(t *testing.T, names ...string) *model {
	t.Helper()
	base := t.TempDir()
	t.Setenv("RUN_DIR", base)
	root := filepath.Join(base, "clips")
	for _, name := range names {
		writeFixture(t, filepath.Join(root, name+".mkv"), "input")
	}
	m := workspaceModel(t, base, "working_dirs=['clips']\n")
	layout := config.Layout(base)
	if err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	m.dependencyManager = &deps.Manager{Base: base, Bin: layout.Tools(), Temp: layout.Temp(), SearchFile: layout.Path("conf/paths.toml")}
	for tool, body := range map[string]string{
		"ffmpeg": `case "$*" in
-version) echo 'ffmpeg version 8.1';;
*-h\ *) echo 'Encoder av1_nvenc ready; Filter color; Muxer mp4';;
*lavfi*) exit "${START_FAILURE:-0}";;
*fail.mkv*) echo 'diagnostic' >&2;exit 1;;
*wait.mkv*) printf 'out_time_us=1000000\nfps=NaN\nspeed=2x\nprogress=continue\n';exec sleep 60;;
*) echo published >&3;;
esac`,
		"ffprobe": `case "$*" in
-version) echo 'ffprobe version 8.1';exit;;
*.partial) codec=av1; duration=2;;
*wait.mkv) codec=h264; duration=N/A;;
*) codec=h264; duration=2;;
esac
echo "$*" >> "$RUN_DIR/probes"
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"'"$codec"'","width":640,"height":360}],"format":{"format_name":"mp4","duration":"'"$duration"'"}}'`,
	} {
		if err := os.WriteFile(filepath.Join(layout.Tools(), tool), []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m.dependencies = deps.Report{deps.FFprobe: {Ready: true, Path: filepath.Join(layout.Tools(), "ffprobe")}}
	m.syncDirectories(nil, nil)
	m.finishScan(t, root)
	m.press("space", "e", "o", "right", "down", "enter", "Archive", "enter", "s", "e")
	if !strings.Contains(m.View(), "F5 Start") {
		t.Fatal(m.View())
	}
	t.Cleanup(func() {
		if p := m.processing; p != nil {
			p.cancel()
			for range p.events {
			}
		}
	})
	return m
}

func (m *model) nextTaskUpdate(t *testing.T) {
	t.Helper()
	select {
	case msg := <-m.processing.events:
		m.Update(msg)
	case <-time.After(5 * time.Second):
		t.Fatal("processing stalled", m.View())
	}
}

func TestReviewStartAndCancellation(t *testing.T) {
	m := reviewBatch(t, "a", "b-fail", "c-wait", "d")
	plan := m.exporting.plan
	m.press("tab", "space")
	m.Update(tea.KeyMsg{Type: tea.KeyF5})
	if m.processing != nil || m.saving {
		t.Fatal("started from the settings page")
	}
	m.press("esc")
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyF5})
	if !m.saving || m.processing != nil {
		t.Fatal(m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyF5})
	m.Update(save())
	p := m.processing
	if p == nil || m.exporting != nil {
		t.Fatal(m.View())
	}
	m.press("end")
	for p.progress.Seconds == 0 && p.end == nil {
		m.nextTaskUpdate(t)
	}
	if p.end != nil || p.lists[waiting].cursor != 1 || p.results[2].Stage != encoder.Encoding {
		t.Fatal(m.View())
	}
	for _, lang := range []string{"en", "zh"} {
		m.setLanguage(lang)
		for _, size := range [][2]int{{100, 28}, {60, 20}, {40, 12}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			view := ansi.Strip(m.View())
			if strings.Count(view, "%") != 1 || strings.Contains(view, "ETA") || strings.Contains(view, "NaN") || !strings.Contains(view, m.text("process.cancel")) || len(strings.Split(view, "\n")) != size[1] {
				t.Fatal(view)
			}
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m.setLanguage("en")
	m.press("2", "enter")
	if view := m.View(); !strings.Contains(view, "H.264 → AV1") || !strings.Contains(view, "5 B → 10 B") {
		t.Fatal(view)
	}
	m.press("esc", "3", "enter")
	if view := m.View(); !strings.Contains(view, "exit status 1") || !strings.Contains(view, "logs/encode-") {
		t.Fatal(view)
	}
	_, log := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m.Update(log())
	if !strings.Contains(m.View(), "diagnostic") {
		t.Fatal(m.View())
	}
	m.press("esc")
	path := p.results[1].Log
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, "unrelated log")
	_, log = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m.Update(log())
	if !strings.Contains(m.View(), "Log error") || strings.Contains(m.View(), "unrelated log") {
		t.Fatal(m.View())
	}
	m.press("esc", "esc", "q", "esc", "ctrl+c", "esc", "e", "s")
	if m.processing != p || p.cancelling || p.confirm || p.tab != failed {
		t.Fatal(m.View())
	}
	m.press("c", "enter", "c", "q", "esc", "ctrl+c")
	if !p.cancelling || !strings.Contains(m.View(), "Cancelling") {
		t.Fatal(m.View())
	}
	for p.end == nil {
		m.nextTaskUpdate(t)
	}
	if p.tab != failed || !errors.Is(p.end.err, context.Canceled) || len(plan.Review().Tasks) != 0 {
		t.Fatal(m.View())
	}
	m.press("1")
	if view := m.View(); !strings.Contains(view, "Ended 3/4") || !strings.Contains(view, "Cancelled 1 · Not started 1") || strings.Contains(view, "c Cancel") {
		t.Fatal(view)
	}
	m.press("e")
	out := filepath.Join(m.config.Base, "Archive")
	m.finishScan(t, out)
	if m.processing != nil || len(m.selected) != 4 || len(m.config.WorkingDirs) != 2 || m.config.Export.Directory != out || m.files[p.results[0].Output].Media == nil {
		t.Fatal(m.View())
	}
	calls, err := os.ReadFile(filepath.Join(m.config.Base, "probes"))
	if err != nil || strings.Count(string(calls), "\n") != 9 {
		t.Fatalf("unexpected probes: %s %v", calls, err)
	}
}

func TestConfigConflictStopsStartAndRegistration(t *testing.T) {
	m := reviewBatch(t, "a")
	d := m.exporting
	m.press("tab", "space", "esc")
	file := filepath.Join(m.config.Base, "nabe.toml")
	writeFixture(t, file, "# external change")
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyF5})
	m.Update(save())
	if m.processing != nil || !strings.Contains(m.View(), "Save failed") || len(d.plan.Review().Tasks) != 1 {
		t.Fatal(m.View())
	}
	m.press("tab", "space", "esc")
	m.Update(tea.KeyMsg{Type: tea.KeyF5})
	p := m.processing
	for p.end == nil {
		m.nextTaskUpdate(t)
	}
	if p.end.registrationErr == nil || p.results[0].Status != encoder.Published || !strings.Contains(m.View(), "Registration failed") {
		t.Fatal(m.View())
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "# external change" || len(m.config.WorkingDirs) != 1 {
		t.Fatal("configuration overwritten", err)
	}
}

func TestStartFailureConsumesPlanAfterSaving(t *testing.T) {
	m := reviewBatch(t, "a")
	t.Setenv("START_FAILURE", "1")
	m.press("tab", "space", "down", "space", "esc")
	plan := m.exporting.plan
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyF5})
	m.Update(save())
	p := m.processing
	for p.end == nil {
		m.nextTaskUpdate(t)
	}
	if p.end.err == nil || p.results[0].Status != encoder.Pending || !strings.Contains(m.View(), "av1_nvenc") || len(plan.Review().Tasks) != 0 {
		t.Fatal(m.View())
	}
	saved, err := config.Load(m.config.Base, filepath.Join(m.config.Base, "nabe.toml"))
	if err != nil || saved.Export.Directory == "" || saved.Export.AddToWorkspace || len(saved.WorkingDirs) != 1 {
		t.Fatal(saved, err)
	}
	if _, err := os.Stat(saved.Export.Directory); !os.IsNotExist(err) {
		t.Fatal("created output directory on failed startup")
	}
}

func TestPublishedFilesRecheckedDuringWorkspaceRefresh(t *testing.T) {
	m := reviewBatch(t, "a", "b")
	root := m.config.WorkingDirs[0]
	m.press("esc", "o", "left", "s", "e")
	// A scan that began before publication cannot supply the new listing.
	m.refreshAll()
	m.Update(tea.KeyMsg{Type: tea.KeyF5})
	p := m.processing
	for p.end == nil {
		m.nextTaskUpdate(t)
	}
	a, b := p.results[0], p.results[1]
	if a.Status != encoder.Published || b.Status != encoder.Published {
		t.Fatal(m.View())
	}
	writeFixture(t, b.Output, "replaced after publication")
	m.press("e")
	m.finishScan(t, root)
	if m.files[a.Output].Media != a.OutputMedia || m.files[b.Output].Media == nil || m.files[b.Output].Media.Video().Codec != "h264" || len(m.selected) != 2 {
		t.Fatal(m.View())
	}
}

func TestNoStartForStaleOrEmptyReview(t *testing.T) {
	m := reviewBatch(t, "a")
	m.press("space")
	for _, state := range []string{"changed", "empty"} {
		if state == "empty" {
			m.press("e")
		}
		m.Update(tea.KeyMsg{Type: tea.KeyF5})
		if m.saving || m.processing != nil || strings.Contains(m.View(), "F5") {
			t.Fatal(state, m.View())
		}
	}
}
