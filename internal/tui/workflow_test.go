package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/config"
	"nabe/internal/testfixture"

	tea "github.com/charmbracelet/bubbletea"
)

func TestConfigLanguageAndRootChoice(t *testing.T) {
	c := testfixture.Workspace(t)
	conf := filepath.Join(c.Base, "nabe.toml")
	testfixture.File(t, conf, "source_dir = '$base/source'\noutput_dir = 'output'\n", 0)
	got, err := config.Load(c.Base, conf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "en" || got.Source != filepath.Join(c.Base, "$base", "source") {
		t.Fatalf("unexpected defaults or literal path: %+v", got)
	}
	testfixture.File(t, conf, "source_dir = 'source'\noutput_dir = 'output'\nlanguage = 'zh'\n", 0)
	got, err = config.Load(c.Base, conf)
	if err != nil || got.Language != "zh" || got.Source != c.Source {
		t.Fatalf("unexpected config: %+v %v", got, err)
	}
	m := newModel()
	m.config = got
	outside := m.resolveRoot(t.TempDir(), true)().(rootMsg)
	if outside.err == nil {
		t.Fatal("startup scan must stay inside the configured source")
	}
	dir := filepath.Join(c.Source, "日文")
	testfixture.File(t, filepath.Join(dir, "clip.flv"), "test source", 0)
	selected := m.resolveRoot(dir, false)().(rootMsg)
	if selected.err != nil || selected.path != dir {
		t.Fatalf("source subtree selection: %+v", selected)
	}
	if m.language != "en" {
		t.Fatalf("default language = %q", m.language)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	if !strings.Contains(m.View(), "录像目录") {
		t.Fatal("language shortcut did not change the interface")
	}
}

func TestReencodeUpdatesSizeWithoutCountingTwice(t *testing.T) {
	m := testModel()
	path := "/source/直播間/录制-20260827.flv"
	n := m.index[path]
	n.publish("/output/reencoded.mp4", 120)
	if m.tree.stats.done != 1 || m.tree.stats.matchedInput != 500 || m.tree.stats.output != 120 {
		t.Fatalf("unexpected re-encode totals: %+v", m.tree.stats)
	}
}
