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
	return m.applyDependencies(msg.report)
}

func (m *model) applyDependencies(report deps.Report) tea.Cmd {
	before, after := m.dependencies[deps.FFprobe], report[deps.FFprobe]
	m.dependencies = report
	if m.scanner == nil || !after.Ready || before.Ready && before.Path == after.Path {
		return nil
	}
	// A busy directory will pick up the new probe when its scan finishes.
	return m.refreshAll()
}
