package tui

import (
	"os"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/theme"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type Options struct {
	Settings                         config.Settings
	Index                            *scanner.Index
	Store                            *store.Store
	Manager                          *deps.Manager
	Dependencies                     deps.Report
	Styles                           theme.Styles
	Language, Version, ConfigPath    string
	SetupOnly                        bool
	BackgroundDependencyCheck        bool
	DependencyErr, ThemeErr, FontErr error
}

func Run(options Options) error {
	if os.Getenv("WT_SESSION") != "" && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		lipgloss.SetColorProfile(termenv.TrueColor)
	}
	m := newModel()
	c := options.Settings
	m.config, m.configPath = c, options.ConfigPath
	m.version, m.skin = options.Version, options.Styles
	m.scanner, m.db = options.Index, options.Store
	m.dependencyManager, m.dependencies = options.Manager, options.Dependencies
	m.checkingDependencies = options.BackgroundDependencyCheck
	m.setLanguage(c.Language)
	if options.Language != "" {
		m.setLanguage(options.Language)
	}
	if options.SetupOnly {
		m.setup = m.newSetup(setupStandalone, options.DependencyErr)
	} else {
		if options.ThemeErr != nil {
			m.notify("status.theme_failed", options.ThemeErr)
		}
		if options.FontErr != nil {
			m.notify("status.config_failed", options.FontErr)
		}
		if c.Source == "" && options.Dependencies.Missing() > 0 {
			m.setup = m.newSetup(setupStartup, options.DependencyErr)
		} else if options.DependencyErr != nil {
			m.notify("status.dependencies_check", options.DependencyErr)
		}
	}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if m.setup != nil && m.setup.cancel != nil {
		m.setup.cancel()
		for range m.setup.events {
		}
	}
	m.cancelBackground()
	if m.updates != nil {
		m.cancelBatch()
		for range m.updates {
		}
	}
	return err
}
