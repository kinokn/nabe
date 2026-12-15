package tui

import (
	"os"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/scanner"
	"nabe/internal/theme"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type Options struct {
	ThemeErr          error
	Settings          config.Settings
	Index             *scanner.Index
	Manager           *deps.Manager
	Styles            theme.Styles
	Language, Version string
	SetupOnly         bool
}

func Run(options Options) error {
	if os.Getenv("WT_SESSION") != "" && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		lipgloss.SetColorProfile(termenv.TrueColor)
	}
	m := newModel()
	m.config = options.Settings
	m.version, m.skin = options.Version, options.Styles
	m.scanner = options.Index
	m.dependencyManager = options.Manager
	m.setLanguage(m.config.Language)
	if options.Language != "" {
		m.setLanguage(options.Language)
	}
	if options.SetupOnly {
		m.setup = &setupModel{}
	} else if options.ThemeErr != nil {
		m.notify("status.theme_failed", options.ThemeErr)
	}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if m.cancelDependencies != nil {
		m.cancelDependencies()
		for range m.toolEvents {
		}
	}
	if p := m.processing; p != nil {
		p.cancel()
		for range p.events {
		}
	}
	if d := m.cleanup; d != nil && d.running != nil {
		for range d.running {
		}
	}
	m.stopScans()
	return err
}
