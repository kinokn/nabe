package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/deps"
	"nabe/internal/filesystem"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type setupMode int

const (
	setupStartup setupMode = iota
	setupSettings
	setupStandalone
)

type setupPage int

const (
	setupHome setupPage = iota
	setupPaths
	setupEdit
	setupManual
	setupChoose
	setupConfirm
	setupStatus
	setupWork
)

type setupModel struct {
	mode                    setupMode
	page                    setupPage
	cursor, scroll, editing int
	paths                   []string
	assets                  []deps.Asset
	input                   textinput.Model
	progress                deps.Progress
	events                  <-chan tea.Msg
	cancel                  context.CancelFunc
	err                     error
	message                 string
}

type setupDone struct {
	report deps.Report
	err    error
}

func (m *model) newSetup(mode setupMode, err error) *setupModel {
	paths, pathErr := m.dependencyManager.SearchPaths()
	if err == nil {
		err = pathErr
	}
	return &setupModel{mode: mode, paths: paths, err: err}
}

func (s *setupModel) goTo(page setupPage) {
	s.page, s.cursor, s.scroll = page, 0, 0
	s.err, s.message = nil, ""
}

func (m *model) setupBusy() bool { return m.updates != nil || m.scan != nil }

func (m *model) setupOperation(assets []deps.Asset, paths []string, save bool) tea.Cmd {
	s := m.setup
	if m.setupBusy() {
		s.message = "setup.active_task"
		return nil
	}
	manager, c := *m.dependencyManager, m.settings
	s.goTo(setupWork)
	s.progress = deps.Progress{Stage: "scan"}
	if len(assets) > 0 {
		s.progress = deps.Progress{Stage: "start"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan tea.Msg, 12)
	s.cancel, s.events = cancel, events
	go func() {
		defer close(events)
		if save {
			lock, err := filesystem.LockBatch(c.Layout().Temp())
			if err == nil {
				err = manager.SavePaths(paths)
				lock.Close()
			}
			if err != nil {
				events <- setupDone{err: err}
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
				events <- setupDone{err: err}
				return
			}
			publish(deps.Progress{Stage: "scan"})
		}
		report, err := manager.Check(ctx)
		events <- setupDone{report: report, err: err}
	}()
	return waitSetup(events)
}

func waitSetup(events <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-events }
}

func (m *model) onSetupDone(msg setupDone) tea.Cmd {
	s := m.setup
	s.cancel()
	s.cancel, s.events = nil, nil
	wasInstall := len(s.assets) > 0
	returnPage := setupHome
	if wasInstall && msg.report == nil && !errors.Is(msg.err, context.Canceled) {
		returnPage = setupConfirm
	}
	s.goTo(returnPage)
	s.err = msg.err
	paths, pathErr := m.dependencyManager.SearchPaths()
	if pathErr == nil {
		s.paths = paths
	}
	if returnPage != setupConfirm {
		s.assets = nil
	}
	if msg.report == nil || errors.Is(msg.err, context.Canceled) {
		return nil
	}
	pathsByTool := msg.report.Paths()
	probeChanged := m.config.Tool(deps.FFprobe) != pathsByTool[deps.FFprobe]
	m.dependencies = msg.report
	m.config.ResolvedTools = pathsByTool
	m.settings.ResolvedTools = m.config.ResolvedTools
	if m.cancelDetail != nil {
		m.cancelDetail()
	}
	m.detailGeneration++
	m.detail = detailMsg{}
	if s.mode == setupStartup && msg.report.Missing() == 0 {
		return m.exitSetup()
	}
	if msg.err == nil {
		s.message = "setup.checked"
	}
	if probeChanged && m.directory != "" {
		// Defer the refresh until setup closes so it cannot block another setup action.
		m.refreshMedia = true
	}
	return nil
}

func (m *model) exitSetup() tea.Cmd {
	mode := m.setup.mode
	m.setup = nil
	if mode == setupStandalone {
		return tea.Quit
	}
	if mode == setupStartup {
		return m.initMain()
	}
	if m.refreshMedia {
		m.refreshMedia = false
		return m.startScan(m.directory)
	}
	return m.syncDetail()
}

func (m *model) editSetupPath(index int) tea.Cmd {
	s := m.setup
	s.goTo(setupEdit)
	s.editing = index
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
			s.cancel()
			s.message = "setup.cancel_pending"
		}
		return nil
	}
	if key == "L" && s.page != setupEdit {
		if m.language == "en" {
			m.setLanguage("zh")
		} else {
			m.setLanguage("en")
		}
		s.scroll = 0
		return nil
	}
	if key == "ctrl+c" || (key == "q" && s.page != setupEdit) {
		if s.mode == setupStartup {
			return tea.Quit
		}
		return m.exitSetup()
	}
	if key == "esc" {
		switch s.page {
		case setupHome:
			if s.mode != setupStartup {
				return m.exitSetup()
			}
		case setupEdit:
			s.goTo(setupPaths)
		default:
			s.goTo(setupHome)
		}
		return nil
	}
	if key == "r" && s.page != setupEdit {
		s.assets = nil
		return m.setupOperation(nil, nil, false)
	}
	switch s.page {
	case setupHome:
		if key == "v" {
			s.goTo(setupStatus)
		} else if key == "enter" {
			switch s.cursor {
			case 0:
				if m.setupBusy() {
					s.message = "setup.active_task"
					return nil
				}
				s.assets = deps.MissingAssets(m.dependencies)
				if m.dependencies.Missing() == 0 && len(deps.Assets()) > 0 {
					s.goTo(setupChoose)
				} else if len(s.assets) > 0 {
					s.goTo(setupConfirm)
				} else {
					s.message = "setup.no_download"
				}
			case 1:
				s.goTo(setupPaths)
			case 2:
				s.goTo(setupManual)
			case 3:
				return m.exitSetup()
			}
		} else {
			s.cursor = moveCursor(key, s.cursor, 4, 4)
		}
	case setupChoose:
		assets := deps.Assets()
		if key == "enter" {
			s.assets = []deps.Asset{assets[s.cursor]}
			s.goTo(setupConfirm)
		} else {
			s.cursor = moveCursor(key, s.cursor, len(assets), 4)
		}
	case setupPaths:
		switch key {
		case "enter", "a", "delete":
			if m.setupBusy() {
				s.message = "setup.active_task"
				return nil
			}
			switch key {
			case "a":
				return m.editSetupPath(len(s.paths))
			case "enter":
				return m.editSetupPath(s.cursor)
			case "delete":
				if len(s.paths) > 0 {
					s.assets = nil
					paths := slices.Delete(slices.Clone(s.paths), s.cursor, s.cursor+1)
					return m.setupOperation(nil, paths, true)
				}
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
			if s.editing == len(paths) {
				paths = append(paths, value)
			} else {
				paths[s.editing] = value
			}
			s.assets = nil
			return m.setupOperation(nil, paths, true)
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return cmd
	case setupConfirm:
		if key == "enter" {
			return m.setupOperation(s.assets, nil, false)
		}
		fallthrough
	case setupManual, setupStatus:
		s.scroll = moveCursor(key, s.scroll, len(m.setupContent(min(m.width, 112)-8)), max(1, m.height-7))
	}
	return nil
}

func (m *model) dependencyWarning() string {
	if m.dependencyManager == nil || m.dependencies.Missing() == 0 {
		return ""
	}
	return tone(m.text("setup.warning", m.dependencies.Missing()), m.skin.Colors.Warning)
}

func (m *model) setupContent(width int) []string {
	s := m.setup
	var lines []string
	wrap := func(value string) {
		lines = append(lines, strings.Split(ansi.Hardwrap(value, max(1, width), true), "\n")...)
	}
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
			label, color := "setup.missing", m.skin.Colors.Warning
			if status.Ready {
				label, color = "setup.compatible", m.skin.Colors.Success
			} else if status.Path != "" {
				label, color = "setup.incompatible", m.skin.Colors.Warning
			}
			left := fmt.Sprintf("%-15s %s", name, safe(status.Version))
			lines = append(lines, columns(left, tone(m.text(label), color), min(width, 65)))
		}
		lines = append(lines, "")
		last := "setup.back"
		if s.mode == setupStartup {
			last = "setup.skip"
		}
		for i, key := range []string{"setup.auto", "setup.paths", "setup.manual", last} {
			lines = append(lines, item(i, m.text(key)))
		}
	case setupPaths:
		wrap(m.text("setup.paths_hint"))
		lines = append(lines, "")
		if len(s.paths) == 0 {
			lines = append(lines, m.skin.Muted.Render(m.text("setup.no_paths")))
		}
		for i, path := range s.paths {
			lines = append(lines, item(i, safe(path)))
		}
	case setupEdit:
		wrap(m.text("setup.path_hint"))
		lines = append(lines, "", s.input.View())
	case setupChoose:
		lines = append(lines, m.text("setup.choose_hint"), "")
		for i, asset := range deps.Assets() {
			lines = append(lines, item(i, asset.Name+"  "+asset.Version))
		}
	case setupConfirm, setupManual:
		lines = append(lines, m.skin.Secondary.Render(m.text("setup.target")))
		wrap(safe(m.dependencyManager.Bin))
		lines = append(lines, "")
		assets := s.assets
		if s.page == setupManual {
			lines = append(lines, strings.Split(ansi.Wrap(m.text("setup.manual_hint"), max(1, width), ""), "\n")...)
			lines = append(lines, "")
			assets = deps.Assets()
		}
		if len(assets) == 0 {
			lines = append(lines, m.text("setup.no_download"))
		}
		for _, asset := range assets {
			lines = append(lines, m.skin.Accent.Render(asset.Name), asset.Version+"  ·  "+FormatSize(asset.Bytes)+"  ·  "+asset.License)
			wrap(asset.Source)
			if s.page == setupManual {
				lines = append(lines, "")
				wrap(m.text("setup.sha", asset.SHA256))
				for _, command := range asset.ManualCommands(m.dependencyManager.Bin) {
					wrap(safe(command))
				}
			}
			lines = append(lines, "")
		}
	case setupStatus:
		for _, name := range deps.Names {
			status := m.dependencies[name]
			state := "setup.missing"
			if status.Ready {
				state = "setup.compatible"
			} else if status.Path != "" {
				state = "setup.incompatible"
			}
			lines = append(lines, m.skin.Accent.Render(name), m.text(state)+"  "+safe(status.Version))
			if status.Path != "" {
				wrap(safe(status.Path))
			}
			for _, issue := range status.Issues {
				wrap(safe(issue))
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
	subtitle := [...]string{"setup.overview", "setup.paths_title", "setup.edit_title", "setup.manual", "setup.choose_title",
		"setup.confirm_title", "setup.status_title", "setup.work_title"}[s.page]
	hint := [...]string{"setup.home_keys", "setup.path_keys", "setup.edit_keys", "setup.read_keys", "setup.choose_keys",
		"setup.confirm_keys", "setup.read_keys", "setup.work_keys"}[s.page]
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
	if s.message == "" && s.err == nil && m.setupBusy() {
		noteLine = m.text("setup.active_task")
	}
	var notes []string
	if noteLine != "" {
		notes = strings.Split(ansi.Hardwrap(noteLine, body, true), "\n")
		notes = notes[:min(len(notes), 3)]
	}
	lines := []string{draw(""), draw(m.skin.Accent.Render(m.text("setup.title"))),
		draw(m.skin.Secondary.Render(m.text(subtitle))), draw("")}
	content := m.setupContent(body)
	visible := max(1, m.height-len(lines)-len(notes)-3)
	start := min(s.scroll, max(0, len(content)-visible))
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
