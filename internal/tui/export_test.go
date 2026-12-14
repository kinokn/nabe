package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/media"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestExportReviewAndRebuild(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	video, xml := filepath.Join(root, "a.mkv"), filepath.Join(root, "a.xml")
	for _, p := range []string{video, xml, filepath.Join(root, "bad.mkv"), filepath.Join(root, "闲置.xml")} {
		writeFixture(t, p, "data")
	}
	probe := filepath.Join(base, "ffprobe")
	if err := os.WriteFile(probe, []byte(`#!/bin/sh
case "$*" in *bad.mkv*) exit 1;; esac
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":640,"height":360},{"index":1,"codec_type":"subtitle","codec_name":"ass"}],"format":{"format_name":"matroska"}}'`), 0700); err != nil {
		t.Fatal(err)
	}
	const config = "working_dirs=['clips']\n"
	m := workspaceModel(t, base, config)
	m.dependencies = deps.Report{deps.FFprobe: {Ready: true, Path: probe}}
	m.Init()
	m.finishScan(t, root)
	m.press("space", "e", "g", "down", "right", "s", "o", "right", "down", "enter", "Archive", "enter", "s")
	d := m.exporting
	out := filepath.Join(base, "Archive")
	if d == nil || d.request.Export.Directory != out || d.request.Export.Container != "mkv" || d.entries[video].XML.Path != xml {
		t.Fatal(m.View())
	}
	m.press("enter", "end", "space", "esc", "e")
	if d.plan == nil {
		t.Fatal(m.View())
	}
	review := d.plan.Review()
	if len(review.Tasks) != 1 || len(review.Skipped) != 1 || review.Tasks[0].Streams[1].Action != "omit" || review.Tasks[0].XML.Path != xml || review.Tasks[0].Output.Path != filepath.Join(out, "a.av1.mkv") {
		t.Fatal(m.View())
	}
	plan := d.plan
	m.press("tab", "space", "down", "space")
	if !d.save || d.register || d.plan != plan || !strings.Contains(m.View(), "[ ] Register") {
		t.Fatal("registration changed the reviewed plan or save choice", m.View())
	}
	m.press("esc", "x", "space", "esc")
	if !d.save || d.plan != nil || !strings.Contains(m.View(), "Rebuild") {
		t.Fatal(m.View())
	}
	preview := d.preview
	m.press("tab", "down", "space")
	if d.preview != preview || !d.register || !d.save {
		t.Fatal("registration rechecked media or cleared save choice", m.View())
	}
	m.press("esc", "e")
	if d.plan == nil || d.plan.Review().Tasks[0].XML.Path != "" {
		t.Fatal(m.View())
	}
	for _, lang := range []string{"en", "zh"} {
		m.setLanguage(lang)
		for _, size := range [][2]int{{120, 35}, {100, 28}, {96, 20}, {80, 24}, {60, 20}, {40, 12}} {
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, key := range []string{"", "tab", "end", "esc", "enter", "esc", "x", "esc"} {
				if key != "" {
					m.press(key)
				}
				lines := strings.Split(m.View(), "\n")
				if len(lines) != size[1] || !strings.Contains(m.View(), "Esc") {
					t.Fatal(m.View())
				}
				for _, line := range lines {
					if ansi.StringWidth(line) > size[0] {
						t.Fatal(line)
					}
				}
			}
		}
	}
	m.press("esc", "esc")
	if m.exporting != nil || len(m.selected) != 4 || m.config.Export.Container != "mp4" {
		t.Fatal(m.View())
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("review created a directory", err)
	}
	if data, err := os.ReadFile(filepath.Join(base, "nabe.toml")); err != nil || string(data) != config {
		t.Fatal("review changed config", err)
	}
}

func TestExportConflictsAndCancellation(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "clips"), filepath.Join(base, "out")
	for _, name := range []string{"a.flv", "a.mkv", "a.xml", "b.mkv"} {
		writeFixture(t, filepath.Join(root, name), "video")
	}
	target := filepath.Join(out, "b.av1.mp4")
	writeFixture(t, target, "old")
	m := workspaceModel(t, base, "working_dirs=['clips']\n[export]\ndirectory='out'\n")
	m.Init()
	m.finishScan(t, root)
	m.press("space", "e", "v", "b", "down", "down", "enter")
	d := m.exporting
	a, b := filepath.Join(root, "a.flv"), filepath.Join(root, "b.mkv")
	if d.entries[b].Decision != export.Replace || d.entries[a].Decision != export.Skip {
		t.Fatal(m.View())
	}
	writeFixture(t, target, "changed")
	m.press("g", "down", "down", "right", "s")
	if d.entries[b].Decision != export.Skip || d.entries[b].Problem != export.ErrOverwriteChanged {
		t.Fatal("approval transferred", m.View())
	}
	m.press("r", "b", "down", "enter")
	if d.entries[a].Estimated != filepath.Join(out, "a.av1 (1).mp4") || d.entries[a].XMLProblem != export.ErrAmbiguousXML {
		t.Fatal(m.View())
	}
	m.press("enter", "tab", "space", "esc")
	if d.entries[a].XML.Path != filepath.Join(root, "a.xml") {
		t.Fatal("explicit XML not applied", m.View())
	}
	m.press("x", "space", "esc")
	if d.entries[a].XML.Path != "" || d.entries[a].XMLProblem != nil {
		t.Fatal(m.View())
	}
	m.press("x", "space", "esc")
	if d.entries[a].XML.Path != filepath.Join(root, "a.xml") {
		t.Fatal("restoring XML lost assignment", m.View())
	}
	m.press("v", "space")
	if d.entries[filepath.Join(root, "a.mkv")].Decision != export.Create {
		t.Fatal("exclusion kept output occupied", m.View())
	}
	m.dependencies = deps.Report{deps.FFprobe: {Ready: true, Path: "unused"}}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if cmd == nil || d.pending == nil {
		t.Fatal(m.View())
	}
	m.press("esc", "o", "esc", "space")
	m.Update(cmd())
	if d.plan != nil || d.review || d.pending != nil || d.request.Excluded[a] {
		t.Fatal("late result replaced draft", m.View())
	}
	m.press("g", "down", "down", "enter", "ctrl+u", "60", "enter", "up", "up", "right", "s")
	if d.form == nil || d.form.draft.Encoding.Codec != media.HEVC || d.form.draft.Encoding.CQ != 60 || d.request.Encoding.Codec != media.AV1 {
		t.Fatal("invalid CQ silently changed", m.View())
	}
}

func TestCancelPreviewKeepsEditsAndRejectsLateResults(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "clips")
	video := filepath.Join(root, "a.mkv")
	xml := filepath.Join(root, "a.xml")
	writeFixture(t, video, "video")
	writeFixture(t, xml, "xml")
	target := filepath.Join(base, "out", "a.av1.mp4")
	writeFixture(t, target, "old")
	m := workspaceModel(t, base, "working_dirs=['clips']\n[export]\ndirectory='out'\n")
	m.Init()
	m.finishScan(t, root)
	m.press("space", "e", "g", "down", "down", "right", "s", "v", "enter", "left", "esc", "x")
	d := m.exporting
	if d.entries[video].Decision != export.Replace {
		t.Fatal(m.View())
	}
	_, check := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	late := check()
	m.press("esc", "e")
	if m.exporting != d || d.pending != nil || d.preview != nil || d.plan != nil ||
		!strings.Contains(m.View(), "r Refresh") || strings.Contains(m.View(), "Overwrite") {
		t.Fatal("cancel lost the draft or exposed obsolete decisions", m.View())
	}
	writeFixture(t, target, "new occupant")
	_, retry := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m.Update(late)
	if d.pending == nil || d.preview != nil {
		t.Fatal("late result displaced the retry", m.View())
	}
	m.Update(retry())
	if !d.xmlList || !d.request.Excluded[xml] || d.request.Encoding.CQ != 1 ||
		d.entries[video].Problem != export.ErrOverwriteChanged || d.entries[video].XML.Path != "" {
		t.Fatal("retry did not use the edited draft and current target", m.View())
	}
	m.press("esc", "r")
	if !d.conflicts || d.entries[video].Decision != export.Skip || d.entries[video].Problem != nil {
		t.Fatal(m.View())
	}
}

func TestExportBrowsingFollowsInputPaths(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "clips"), filepath.Join(base, "out")
	writeFixture(t, filepath.Join(root, "c.xml"), "xml")
	for _, name := range []string{"a", "b", "c", "d"} {
		writeFixture(t, filepath.Join(root, name+".mkv"), "video")
		if name != "b" {
			writeFixture(t, filepath.Join(out, name+".av1.mp4"), "old")
		}
	}
	m := workspaceModel(t, base, "working_dirs=['clips']\n[export]\ndirectory='out'\n")
	m.Init()
	m.finishScan(t, root)
	m.press("space", "e", "down", "v", "v", "enter")
	d := m.exporting
	if d.detail != filepath.Join(root, "b.mkv") {
		t.Fatal("conflict filter lost a non-conflicting row", m.View())
	}
	m.press("esc", "down", "v")
	writeFixture(t, filepath.Join(out, "b.av1.mp4"), "appeared")
	m.press("r", "enter", "right")
	c := filepath.Join(root, "c.mkv")
	if d.detail != c || d.entries[c].Decision != export.KeepBoth || !strings.Contains(m.View(), "› Action") {
		t.Fatal("refresh or adjustment moved focus", m.View())
	}
	m.press("tab", "tab")
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 14})
	if err := os.Remove(filepath.Join(out, "c.av1.mp4")); err != nil {
		t.Fatal(err)
	}
	m.press("space")
	if d.entries[c].XML.Path != "" || !strings.Contains(m.View(), "› (●) Video only") {
		t.Fatal("lost the XML control as paths wrapped and the conflict disappeared", m.View())
	}
	m.press("esc", "enter")
	if d.detail != filepath.Join(root, "d.mkv") {
		t.Fatal("missing successor", m.View())
	}
	m.press("esc", "v", "g", "down", "right", "s", "v", "v", "enter")
	if d.detail != c {
		t.Fatal("empty conflict list lost the original selection", m.View())
	}
}
