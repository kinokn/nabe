package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/deps"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type setupPage int

const (
	setupHome setupPage = iota
	setupPaths
	setupEdit
	setupConfirm
	setupStatus
	setupWork
)

type setupModel struct {
	page     setupPage
	cursor   int
	paths    []string
	assets   []deps.Asset
	input    textinput.Model
	progress deps.Progress
	err      error
	message  string
}

type toolsChecked struct {
	report deps.Report
	err    error
}

func (s *setupModel) goTo(page setupPage) {
	s.page, s.cursor = page, 0
	s.err, s.message = nil, ""
}

// Each operation ends with a local check. A non-nil paths slice replaces
// the search list, including when the last directory was removed.
func (m *model) checkTools(assets []deps.Asset, paths []string) tea.Cmd {
	if m.dependencyManager == nil {
		return nil
	}
	manager := *m.dependencyManager
	if s := m.setup; s != nil {
		s.goTo(setupWork)
		s.assets = assets
		s.progress = deps.Progress{Stage: "scan"}
		if len(assets) > 0 {
			s.progress.Stage = "start"
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan tea.Msg, 12)
	m.cancelDependencies, m.toolEvents = cancel, events
	go func() {
		defer close(events)
		if paths != nil {
			if err := manager.SavePaths(paths); err != nil {
				events <- toolsChecked{err: err}
				return
			}
		}
		publish := func(p deps.Progress) {
			select {
			case events <- p:
			case <-ctx.Done():
			}
		}
		if len(assets) > 0 {
			if err := manager.Install(ctx, assets, publish); err != nil {
				events <- toolsChecked{err: err}
				return
			}
			publish(deps.Progress{Stage: "scan"})
		}
		report, err := manager.Check(ctx)
		events <- toolsChecked{report: report, err: err}
	}()
	return waitTool(events)
}

func waitTool(events <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-events }
}

func (m *model) onToolsChecked(msg toolsChecked) tea.Cmd {
	m.cancelDependencies()
	m.cancelDependencies, m.toolEvents = nil, nil
	if s := m.setup; s != nil {
		if len(s.assets) > 0 && msg.report == nil && !errors.Is(msg.err, context.Canceled) {
			s.goTo(setupConfirm)
		} else {
			s.goTo(setupHome)
			s.assets = nil
		}
		s.err = msg.err
		if msg.err == nil {
			s.message = "setup.checked"
		}
	} else if msg.err != nil {
		m.notify("status.dependencies_check", msg.err)
	}
	if msg.report == nil || errors.Is(msg.err, context.Canceled) {
		return nil
	}
	before, after := m.dependencies[deps.FFprobe], msg.report[deps.FFprobe]
	m.dependencies = msg.report
	if m.scanner == nil || !after.Ready || before.Ready && before.Path == after.Path {
		return nil
	}
	// A busy directory will pick up the new probe when its scan finishes.
	return m.refreshAll()
}

func (m *model) exitSetup() tea.Cmd {
	m.setup = nil
	if m.settings == nil {
		return tea.Quit
	}
	return nil
}

func (m *model) editSetupPath(index int) tea.Cmd {
	s := m.setup
	s.goTo(setupEdit)
	s.cursor = index
	s.input = textinput.New()
	s.input.Prompt = "> "
	s.input.CharLimit = 4096
	s.input.Width = max(1, min(m.width, 112)-12)
	s.input.PromptStyle, s.input.TextStyle = m.skin.Accent, m.skin.Secondary
	if index < len(s.paths) {
		s.input.SetValue(s.paths[index])
		s.input.CursorEnd()
	}
	return s.input.Focus()
}

func (m *model) setupKey(msg tea.KeyMsg) tea.Cmd {
	s := m.setup
	key := msg.String()
	if s.page == setupWork {
		if key == "esc" || key == "ctrl+c" {
			m.cancelDependencies()
			s.message = "setup.cancel_pending"
		}
		return nil
	}
	if key == "ctrl+c" || (key == "q" && s.page != setupEdit) {
		return m.exitSetup()
	}
	if key == "esc" {
		switch s.page {
		case setupHome:
			return m.exitSetup()
		case setupEdit:
			s.goTo(setupPaths)
		default:
			s.goTo(setupHome)
		}
		return nil
	}
	if key == "r" && s.page != setupEdit {
		return m.checkTools(nil, nil)
	}
	switch s.page {
	case setupHome:
		if key == "v" {
			s.goTo(setupStatus)
		} else if key == "enter" {
			switch s.cursor {
			case 0:
				s.assets = deps.MissingAssets(m.dependencies)
				s.err = nil
				switch {
				case len(s.assets) > 0:
					s.goTo(setupConfirm)
				case m.dependencies.Missing() == 0:
					s.message = "setup.ready"
				default:
					s.message = "setup.no_download"
				}
			case 1:
				paths, err := m.dependencyManager.SearchPaths()
				if err != nil {
					s.err = err
					return nil
				}
				s.goTo(setupPaths)
				s.paths = paths
			case 2:
				s.err, s.message = nil, "setup.manual_hint"
			case 3:
				return m.exitSetup()
			}
		} else {
			s.cursor = moveCursor(key, s.cursor, 4, 4)
		}
	case setupPaths:
		switch key {
		case "a":
			return m.editSetupPath(len(s.paths))
		case "enter":
			return m.editSetupPath(s.cursor)
		case "delete":
			if len(s.paths) > 0 {
				paths := slices.Delete(slices.Clone(s.paths), s.cursor, s.cursor+1)
				return m.checkTools(nil, paths)
			}
		default:
			s.cursor = moveCursor(key, s.cursor, len(s.paths), 4)
		}
	case setupEdit:
		if key == "enter" {
			value := strings.TrimSpace(s.input.Value())
			if value == "" || strings.ContainsAny(value, "\r\n\x00") {
				s.message = "setup.path_required"
				return nil
			}
			value = filepath.Clean(value)
			paths := slices.Clone(s.paths)
			if s.cursor == len(paths) {
				paths = append(paths, value)
			} else {
				paths[s.cursor] = value
			}
			return m.checkTools(nil, paths)
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return cmd
	case setupConfirm:
		if key == "enter" {
			return m.checkTools(s.assets, nil)
		}
		fallthrough
	case setupStatus:
		s.cursor = moveCursor(key, s.cursor, len(m.setupContent(min(m.width, 112)-8)), max(1, m.height-7))
	}
	return nil
}

func (m *model) setupContent(width int) []string {
	s := m.setup
	var lines []string
	addText := func(value string) { lines = append(lines, wrap(value, width)...) }
	item := func(i int, label string) string {
		if i == s.cursor {
			return m.skin.Selected.Render(fit("›  "+label, min(width, max(60, ansi.StringWidth(label)+3))))
		}
		return "   " + label
	}
	switch s.page {
	case setupHome:
		for _, name := range deps.Names {
			status := m.dependencies[name]
			color := m.skin.Colors.Warning
			if status.Ready {
				color = m.skin.Colors.Success
			}
			left := fmt.Sprintf("%-15s %s", name, safe(status.Version))
			lines = append(lines, columns(left, tone(m.text("setup."+status.State()), color), min(width, 65)))
		}
		lines = append(lines, "")
		for i, key := range []string{"setup.auto", "setup.paths", "setup.manual", "setup.back"} {
			lines = append(lines, item(i, m.text(key)))
		}
	case setupPaths:
		addText(m.text("setup.paths_hint"))
		lines = append(lines, "")
		if len(s.paths) == 0 {
			lines = append(lines, m.skin.Muted.Render(m.text("setup.no_paths")))
		}
		for i, path := range s.paths {
			lines = append(lines, item(i, safe(path)))
		}
	case setupEdit:
		addText(m.text("setup.path_hint"))
		lines = append(lines, "", s.input.View())
	case setupConfirm:
		lines = append(lines, m.skin.Secondary.Render(m.text("setup.target")))
		addText(safe(m.dependencyManager.Bin))
		lines = append(lines, "")
		for _, asset := range s.assets {
			lines = append(lines, m.skin.Accent.Render(asset.Name), asset.Version+"  ·  "+FormatSize(asset.Bytes)+"  ·  "+asset.License)
			addText(asset.Source)
			lines = append(lines, "")
		}
	case setupStatus:
		for _, name := range deps.Names {
			status := m.dependencies[name]
			lines = append(lines, m.skin.Accent.Render(name), m.text("setup."+status.State())+"  "+safe(status.Version))
			if status.Path != "" {
				addText(safe(status.Path))
			}
			for _, issue := range status.Issues {
				addText(safe(issue))
			}
			lines = append(lines, "")
		}
	case setupWork:
		p := s.progress
		lines = append(lines, m.skin.Accent.Render(p.Name), m.text("setup.phase_"+p.Stage), "")
		if p.Total > 0 {
			fraction := min(1, float64(p.Done)/float64(p.Total))
			lines = append(lines, m.bar(fraction, min(50, width)),
				m.text("setup.progress", fraction*100))
			if p.Stage != "validate" {
				lines = append(lines, m.skin.Secondary.Render(FormatSize(p.Done)+" / "+FormatSize(p.Total)))
			}
		}
	}
	return lines
}

func (m *model) setupView() string {
	width := min(m.width, 112)
	if width < 24 || m.height < 10 {
		return clip(m.text("ui.nabe_window_too_small"), max(1, width))
	}
	s := m.setup
	pad := min(4, (width-20)/2)
	body := width - 2*pad
	draw := func(line string) string {
		return m.skin.Body.Render(strings.Repeat(" ", pad) + fit(line, body) + strings.Repeat(" ", m.width-width+pad))
	}
	subtitle := [...]string{"setup.overview", "setup.paths_title", "setup.edit_title", "setup.confirm_title", "setup.status_title", "setup.work_title"}[s.page]
	hint := [...]string{"setup.home_keys", "setup.path_keys", "setup.edit_keys", "setup.confirm_keys", "setup.read_keys", "setup.work_keys"}[s.page]
	note := s.message
	if s.err != nil {
		note = "setup.failed"
		if errors.Is(s.err, context.Canceled) {
			note = "setup.cancelled"
		}
	}
	noteLine := m.text(note)
	if note == "setup.failed" {
		noteLine += " " + safe(s.err.Error())
	}
	var notes []string
	if noteLine != "" {
		notes = wrap(noteLine, body)
		notes = notes[:min(len(notes), 3)]
	}
	lines := []string{draw(""), draw(m.skin.Accent.Render(m.text("setup.title"))),
		draw(m.skin.Secondary.Render(m.text(subtitle))), draw("")}
	content := m.setupContent(body)
	visible := max(1, m.height-len(lines)-len(notes)-3)
	start := 0
	if s.page == setupStatus || s.page == setupConfirm {
		start = min(s.cursor, max(0, len(content)-visible))
	}
	if s.page == setupHome && visible < len(content) {
		start = max(0, s.cursor+5-visible)
	}
	if s.page == setupPaths && len(s.paths) > 0 {
		start = max(0, s.cursor+3-visible)
	}
	for i := 0; i < visible; i++ {
		line := ""
		if start+i < len(content) {
			line = content[start+i]
		}
		lines = append(lines, draw(line))
	}
	for _, note := range notes {
		lines = append(lines, draw(tone(note, m.skin.Colors.Warning)))
	}
	lines = append(lines, draw(""), draw(m.skin.Secondary.Render(m.text(hint))))
	return strings.Join(lines, "\n")
}
