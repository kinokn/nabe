package app

import (
	"fmt"
	"io/fs"
	"nabe/internal/config"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	actionMenu = iota
	actionPick
	actionConfirm
)

const (
	deleteSource = iota
	deleteXML
	deleteOutput
)

type deleteTarget struct {
	kind int
	path string
	info fs.FileInfo
}

type fileAction struct {
	file                 recording
	mode, cursor, scroll int
	loading              bool
	targets              []deleteTarget
	picked               map[int]bool
	phrase               textinput.Model
}

type targetsMsg struct {
	path    string
	targets []deleteTarget
	err     error
}

type deletedMsg struct {
	count int
	err   error
}

func (a *fileAction) chosen() []deleteTarget {
	out := make([]deleteTarget, 0, len(a.targets))
	for i, target := range a.targets {
		if a.picked[i] {
			out = append(out, target)
		}
	}
	return out
}

func readDeleteTargets(c config.Settings, r recording) tea.Cmd {
	return func() tea.Msg {
		targets, err := availableTargets(c, r)
		return targetsMsg{path: r.Path, targets: targets, err: err}
	}
}

func availableTargets(c config.Settings, r recording) ([]deleteTarget, error) {
	if !isVideo(r.Path) || !config.Contains(c.Source, r.Path) {
		return nil, fmt.Errorf("invalid recording path: %s", r.Path)
	}
	if err := checkPath(r.Path); err != nil {
		return nil, err
	}
	video, err := regular(r.Path)
	if err != nil {
		return nil, err
	}
	xml := stem(r.Path) + ".xml"
	xmlInfo, xmlErr := optionalFile(xml)
	cutoff := time.Now().Add(-c.MinimumAge)
	var list []deleteTarget
	if !video.ModTime().After(cutoff) && (xmlInfo == nil || !xmlInfo.ModTime().After(cutoff)) {
		list = append(list, deleteTarget{deleteSource, r.Path, video})
		if xmlErr == nil && xmlInfo != nil {
			shared, err := conflictInDirectory(r.Path)
			if err != nil {
				return nil, err
			}
			if !shared {
				list = append(list, deleteTarget{deleteXML, xml, xmlInfo})
			}
		}
	}
	if r.Output != "" {
		expected, err := c.OutputPath(r.Path)
		if err != nil {
			return nil, err
		}
		if r.Output != expected {
			return nil, fmt.Errorf("invalid output path: %s", r.Output)
		}
		if err := unchanged(r.Output, r.outputInfo); err != nil {
			return nil, err
		}
		if r.outputInfo != nil && !os.SameFile(r.outputInfo, video) {
			list = append(list, deleteTarget{deleteOutput, r.Output, r.outputInfo})
		}
	}
	return list, nil
}

func deleteFiles(c config.Settings, r recording, targets []deleteTarget) tea.Cmd {
	return func() tea.Msg {
		count, err := removeFiles(c, r, targets)
		return deletedMsg{count, err}
	}
}

// Check the whole selection before unlinking anything. Remove the recording last so
// any companions that fail to delete can still be reached from the file browser.
func removeFiles(c config.Settings, r recording, targets []deleteTarget) (int, error) {
	lock, err := lockBatch(c)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	available, err := availableTargets(c, r)
	if err != nil {
		return 0, err
	}
	byKind := make(map[int]deleteTarget, len(available))
	for _, target := range available {
		byKind[target.kind] = target
	}
	for _, target := range targets {
		if byKind[target.kind].path != target.path {
			return 0, fmt.Errorf("file is no longer eligible for deletion: %s", target.path)
		}
		if err := unchanged(target.path, target.info); err != nil {
			return 0, err
		}
	}
	count := 0
	for _, kind := range []int{deleteOutput, deleteXML, deleteSource} {
		for _, target := range targets {
			if target.kind != kind {
				continue
			}
			if err := unchanged(target.path, target.info); err != nil {
				return count, err
			}
			if err := os.Remove(target.path); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

func (m *model) openActions() {
	if n := m.current(); n != nil && n.file != nil {
		m.action = &fileAction{file: *n.file}
	}
}

func (m *model) actionKey(msg tea.KeyMsg) tea.Cmd {
	a, key := m.action, msg.String()
	switch a.mode {
	case actionMenu:
		switch key {
		case "esc":
			m.action = nil
		case "enter":
			if m.updates != nil || !m.scanReady {
				m.notify("status.wait")
				return nil
			}
			if a.cursor == 1 {
				a.mode, a.cursor, a.loading = actionPick, 0, true
				a.picked = make(map[int]bool)
				return readDeleteTargets(m.config, a.file)
			}
			if a.file.canRedo() {
				if m.confirmEncoding([]encodeRequest{{path: a.file.Path, result: a.file.Output, previous: a.file.outputInfo}}) {
					m.action = nil
				}
			} else {
				m.notify("status.redo_unavailable")
			}
		default:
			a.cursor = moveCursor(key, a.cursor, 2, 2)
		}
	case actionPick:
		switch key {
		case "esc":
			a.mode, a.cursor = actionMenu, 1
		case " ":
			if a.cursor < len(a.targets) {
				a.picked[a.cursor] = !a.picked[a.cursor]
			}
		case "enter":
			if len(a.chosen()) > 0 {
				a.mode, a.scroll = actionConfirm, 0
				a.phrase = textinput.New()
				a.phrase.Prompt = "> "
				a.phrase.CharLimit = 6
				return a.phrase.Focus()
			}
		default:
			a.cursor = moveCursor(key, a.cursor, len(a.targets), 3)
		}
	case actionConfirm:
		switch key {
		case "esc":
			a.mode = actionPick
		case "up", "down", "pgup", "pgdown":
			page := max(1, m.bodyHeight()-5)
			a.scroll = moveCursor(key, a.scroll, max(1, len(m.deletePathLines(m.width))-page+1), page)
		case "enter":
			if a.phrase.Value() == "DELETE" {
				m.action, m.deleting = nil, true
				return deleteFiles(m.config, a.file, a.chosen())
			}
		default:
			var cmd tea.Cmd
			a.phrase, cmd = a.phrase.Update(msg)
			return cmd
		}
	}
	return nil
}

func (m *model) deleteLabel(kind int) string {
	switch kind {
	case deleteSource:
		return m.text("actions.original_video")
	case deleteXML:
		return m.text("actions.original_xml")
	default:
		return m.text("actions.encoded_mp4")
	}
}

func (m *model) actionDialog(width int) (string, []string) {
	a := m.action
	title := m.text("actions.file_actions")
	lines := []string{m.skin.Muted.Render(safe(filepath.Base(a.file.Path)))}
	switch a.mode {
	case actionMenu:
		redo := m.text("actions.re_encode_and_replace_mp4")
		if !a.file.canRedo() {
			redo += m.text("actions.unavailable")
		} else if tool := m.encodeBlocker(&a.file); tool != "" {
			redo += m.text("actions.requires_tool", tool)
		}
		for i, option := range []string{redo, m.text("actions.delete_files")} {
			lines = append(lines, m.menuLine(i == a.cursor, option))
		}
	case actionPick:
		title = m.text("actions.select_files_to_delete")
		switch {
		case a.loading:
			lines = append(lines, m.text("actions.checking_files"))
		case len(a.targets) == 0:
			lines = append(lines, m.text("actions.no_eligible_files"))
		default:
			page := max(1, m.bodyHeight()-4)
			top := windowTop(0, a.cursor, page)
			for i := top; i < min(len(a.targets), top+page); i++ {
				target := a.targets[i]
				mark := "[ ]"
				if a.picked[i] {
					mark = "[x]"
				}
				lines = append(lines, m.menuLine(i == a.cursor, columns(mark+" "+m.deleteLabel(target.kind),
					size(target.info.Size()), max(1, width-6))))
			}
		}
	case actionConfirm:
		title = m.text("actions.confirm_permanent_deletion")
		lines = []string{m.text("actions.type_delete_then_press_enter"), a.phrase.View()}
		page := max(1, m.bodyHeight()-5)
		paths := m.deletePathLines(width)
		top := min(a.scroll, max(0, len(paths)-page))
		lines = append(lines, paths[top:min(top+page, len(paths))]...)
	}
	return title, lines
}

func (m *model) deletePathLines(width int) []string {
	var lines []string
	for _, target := range m.action.chosen() {
		line := m.deleteLabel(target.kind) + "  " + safe(target.path)
		lines = append(lines, strings.Split(ansi.Hardwrap(line, max(1, width-4), true), "\n")...)
	}
	return lines
}

func (m *model) menuLine(focused bool, label string) string {
	if focused {
		return m.skin.Selected.Render("› " + label)
	}
	return "  " + label
}
