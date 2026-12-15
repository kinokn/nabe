package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) typing() bool {
	return m.cleanup != nil && m.cleanup.pending != nil || m.exportTyping() || m.search.Focused() || m.editor != nil && m.editor.input.Focused() ||
		m.linking != nil && m.linking.search.Focused() || m.picker != nil && m.picker.input.Focused() ||
		m.setup != nil && m.setup.page == setupEdit
}

func (m *model) helpLines() []string {
	var lines []string
	add := func(message string) {
		lines = append(lines, strings.Split(ansi.Wrap(message, max(1, m.width-2), ""), "\n")...)
	}
	group := func(title string, keys ...string) {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, m.heading(m.text(title), true))
		for _, key := range keys {
			add(m.text(key))
		}
	}
	group("help.navigation", "help.move")
	switch {
	case m.setup != nil:
		group("help.actions")
		add(m.setupKeys())
	case m.editor != nil:
		switch {
		case m.editor.preview:
			group("filter.preview", "filter.preview_keys")
		case m.editor.choices != nil:
			group("filter.title", "filter.multiple", "filter.any_hint", "filter.last")
		default:
			group("filter.title", "filter.keys", "help.filter_edit")
		}
	case m.linking != nil:
		if m.linking.inspect {
			group("link.title", "footer.back")
		} else {
			group("link.title", "link.keys", "help.assign")
		}
	case m.picker != nil:
		group("picker.title", "picker.hint", "help.parent")
	case m.cleanup != nil:
		group("cleanup.title")
		add(m.cleanupKeys())
	case m.processing != nil:
		group("process.title")
		add(m.processingKeys())
	case m.exporting != nil:
		group("help.actions")
		add(m.exportKeys())
		if m.exporting.detail == "" && m.exporting.form == nil && !m.exporting.xmlList && !m.exporting.batch {
			add(m.text("export.help"))
		}
	case m.settings != nil:
		group("settings.title", "settings.directory_keys", "help.settings_edit")
	default:
		group("panel.files", "help.tree", "help.select", "help.filter", "help.search")
		group("help.actions", "help.link", "help.scan", "help.settings", "help.quit", "help.export")
		group("help.markers", "help.boxes", "help.symbols")
	}
	return lines
}

func (m *model) helpView() string {
	lines := m.helpLines()
	top := min(m.helpScroll, max(0, len(lines)-(m.height-4)))
	return m.frame([]string{m.title(m.text("ui.keyboard_shortcuts"), "")}, lines[top:], m.keys(m.text("footer.back")))
}
