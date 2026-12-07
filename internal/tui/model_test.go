package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/config"
	"nabe/internal/fileindex"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBrowseAndSaveWorkingDirectory(t *testing.T) {
	base := t.TempDir()
	c := config.Settings{Base: base, WorkingDir: base, Language: "en"}
	next := filepath.Join(base, "media")
	if err := os.Mkdir(next, 0700); err != nil {
		t.Fatal(err)
	}
	m := newModel()
	m.config, m.configPath = c, filepath.Join(base, "nabe.toml")
	if err := os.WriteFile(m.configPath, []byte("working_dir = '.'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.openSettings()
	m.Update(m.openPicker()())
	m.Update(m.browseTo(next)())
	if m.config.WorkingDir != base || m.settings.draft.WorkingDir != base {
		t.Fatal("browsing changed the scan root")
	}
	m.pickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.config.WorkingDir != base || m.settings.draft.WorkingDir != next {
		t.Fatal("choosing a directory did not set only the draft")
	}
	m.Update(m.saveSettings()())
	saved, err := config.Load(base, m.configPath)
	if err != nil || m.config.WorkingDir != next || saved.WorkingDir != next {
		t.Fatalf("working directory was not saved: %+v, %v", saved, err)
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
	m.config.WorkingDir = root
	m.expanded[root] = true
	m.files["same.mp4"] = fileindex.File{Path: mp4, RelativePath: "same.mp4", Kind: fileindex.Video, ProbeStatus: fileindex.Pending}
	m.files["same.xml"] = fileindex.File{Path: xml, RelativePath: "same.xml", Kind: fileindex.XML}
	m.rebuildTree()
	if len(m.rows) != 3 || m.rows[1].node.file.Kind != fileindex.Video || m.rows[2].node.file.Kind != fileindex.XML {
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
