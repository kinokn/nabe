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
	Settings                      config.Settings
	Index                         *scanner.Index
	Manager                       *deps.Manager
	Dependencies                  deps.Report
	Styles                        theme.Styles
	Language, Version, ConfigPath string
	SetupOnly                     bool
	BackgroundDependencyCheck     bool
	DependencyErr, ThemeErr       error
}

func Run(options Options) error {
	if os.Getenv("WT_SESSION") != "" && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		lipgloss.SetColorProfile(termenv.TrueColor)
	}
	m := newModel()
	m.config, m.configPath = options.Settings, options.ConfigPath
	m.version, m.skin = options.Version, options.Styles
	m.scanner = options.Index
	m.dependencyManager, m.dependencies = options.Manager, options.Dependencies
	m.checkingDependencies = options.BackgroundDependencyCheck
	m.setLanguage(m.config.Language)
	if options.Language != "" {
		m.setLanguage(options.Language)
	}
	if options.SetupOnly {
		m.setup = m.newSetup(setupStandalone, options.DependencyErr)
	} else if options.ThemeErr != nil {
		m.notify("status.theme_failed", options.ThemeErr)
	}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if m.setup != nil && m.setup.cancel != nil {
		m.setup.cancel()
		for range m.setup.events {
		}
	}
	if m.cancelDependencies != nil {
		m.cancelDependencies()
	}
	m.cancelScans()
	for _, done := range m.scanTails {
		<-done
	}
	return err
}
