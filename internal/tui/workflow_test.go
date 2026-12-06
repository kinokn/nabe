package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/testfixture"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestFirstLaunchPersistsDirectoryAndSettings(t *testing.T) {
	fixture := testfixture.Workspace(t)
	path := fixture.Layout().Config()
	if err := config.CreateDefault(path); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(fixture.Base, path)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel()
	m.config, m.configPath = c, path
	m.initMain()
	if m.picker == nil || m.settings == nil {
		t.Fatal("first startup must configure directories")
	}
	m.pickerKey(key("p"))
	m.picker.input.SetValue(fixture.Source)
	msg := m.pickerKey(tea.KeyMsg{Type: tea.KeyEnter})()
	m.Update(msg)
	if m.settings.draft.Source != "" {
		t.Fatal("opening a folder must not select it")
	}
	m.pickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.picker != nil || m.settings.draft.Source != fixture.Source {
		t.Fatal("failed to confirm source")
	}
	m.settings.draft.Danmaku, m.settings.draft.Quality, m.settings.draft.Language = false, 34, "zh"
	save := m.saveSettings()().(settingsSaved)
	m.onSettingsSaved(save)
	got, err := config.Load(fixture.Base, path)
	if err != nil || got.Source != fixture.Source || got.Output != fixture.Source || got.Danmaku || got.Quality != 34 || got.Language != "zh" {
		t.Fatalf("saved configuration: %+v, %v, %v", got, err, save.err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "# Overlay") || !strings.Contains(string(data), `output_dir = ""`) {
		t.Fatalf("save should preserve config comments and in-place setting: %s %v", data, err)
	}
	m.config = got
	m.initMain()
	if m.picker != nil || m.settings != nil {
		t.Fatal("configured startup should open directly")
	}
	m.updates = make(chan taskUpdate)
	m.openSettings()
	m.openPicker(false)
	if m.picker != nil || m.settings.err == nil {
		t.Fatal("busy task allowed directory editing")
	}
}

func TestCleanupReviewsHiddenFilesAndDefaultsToCancel(t *testing.T) {
	c := testfixture.Workspace(t)
	c.Output = c.Source
	path := filepath.Join(c.Source, "clip.flv")
	testfixture.File(t, path, "original", 48*time.Hour)
	db, err := store.Open(context.Background(), c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := newModel()
	m.config, m.scanner, m.db = c, scanner.NewIndex(db), db
	m.startScan(false)
	for m.scan != nil {
		m.onScan(waitScan(m.scan)().(scanMsg))
	}
	m.project(m.index[path])
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.confirm != nil {
		t.Fatal("Enter must not imply selection")
	}
	m.handleKey(key("2"))
	m.handleKey(key(" "))
	m.handleKey(key("/"))
	m.search.SetValue("hidden")
	m.updateQuery()
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	for i := 0; i < 2; i++ {
		review := m.openCleanup()
		msg := review()
		m.Update(msg)
		if m.action.err != nil || !strings.Contains(ansi.Strip(m.View()), "only video copy") {
			t.Fatalf("review missed the hidden file or risk: %v", m.action.err)
		}
		if i == 0 {
			if cmd := m.deleteKey("enter"); cmd != nil {
				t.Fatal("default confirmation deleted a file")
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		m.deleteKey("tab")
		result := m.deleteKey("enter")().(deletedMsg)
		if result.err != nil || len(result.results) != 1 || !result.results[0].Removed {
			t.Fatalf("approved deletion: %+v", result)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file after approved deletion: %v", err)
	}
}
