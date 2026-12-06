package tui

import (
	"context"

	"nabe/internal/deps"

	tea "github.com/charmbracelet/bubbletea"
)

type dependenciesChecked struct {
	report deps.Report
	err    error
}

func (m *model) checkDependencies() tea.Cmd {
	if !m.checkingDependencies {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelDependencies = cancel
	manager := *m.dependencyManager
	return func() tea.Msg {
		report, err := manager.Check(ctx)
		return dependenciesChecked{report: report, err: err}
	}
}

func (m *model) onDependenciesChecked(msg dependenciesChecked) tea.Cmd {
	m.checkingDependencies = false
	m.cancelDependencies()
	m.cancelDependencies = nil
	if msg.err != nil {
		m.notify("status.dependencies_check", msg.err)
	}
	paths := msg.report.Paths()
	probeChanged := m.config.Tool(deps.FFprobe) != paths[deps.FFprobe]
	m.dependencies, m.config.ResolvedTools = msg.report, paths
	if !probeChanged {
		return nil
	}
	if m.scan != nil {
		m.verifyOutputs = true
		return nil
	}
	return m.startScan(false)
}
