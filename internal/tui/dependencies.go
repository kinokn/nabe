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
	probeChanged := m.updateDependencies(msg.report)
	if !probeChanged {
		return nil
	}
	if m.scan != nil {
		m.rescan = true
		return nil
	}
	return m.startScan()
}

func (m *model) updateDependencies(report deps.Report) bool {
	before, after := m.dependencies[deps.FFprobe], report[deps.FFprobe]
	m.dependencies = report
	return after.Ready && (before.Ready != after.Ready || before.Path != after.Path)
}
