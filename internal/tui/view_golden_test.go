package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestViewGolden(t *testing.T) {
	cases := []struct {
		name              string
		language          string
		width, height     int
		cleanup, scanning bool
	}{
		{"recordings-wide-en", "en", 100, 22, false, false},
		{"recordings-narrow-zh", "zh", 48, 15, true, false},
		{"recordings-scanning-en", "en", 104, 25, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel()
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
			}
			m.project(m.index[fixturePath])
			checkViewGolden(t, tc.name, m.View())
		})
	}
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
