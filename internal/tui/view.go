package tui

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"nabe/internal/deps"
	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func safe(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func clip(value string, width int) string {
	return ansi.Truncate(value, max(0, width), "…")
}

func fit(value string, width int) string {
	value = clip(value, width)
	return value + strings.Repeat(" ", max(0, width-ansi.StringWidth(value)))
}

func columns(left, right string, width int) string {
	if width < 4 {
		return fit(left, width)
	}
	right = clip(right, width-3)
	if right == "" {
		return fit(left, width)
	}
	return fit(left, max(0, width-ansi.StringWidth(right)-2)) + "  " + right
}

func tone(label string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render(label)
}

func (m *model) panel(title, status string, lines []string, width, height int, focused bool) string {
	inner := max(1, width-4)
	border := m.skin.Colors.Border
	if focused {
		border = m.skin.Colors.Focus
		title = "▸ " + title
	}
	text := make([]string, 0, height-2)
	status = clip(status, inner-ansi.StringWidth(title)-2)
	header := columns(m.skin.Secondary.Bold(true).Render(title), status, inner)
	text = append(text, m.skin.Body.Render(" "+header+" "))
	for i := 1; i < height-2; i++ {
		line := ""
		if i-1 < len(lines) {
			line = lines[i-1]
		}
		text = append(text, m.skin.Body.Render(" "+fit(line, inner)+" "))
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		BorderBackground(m.skin.Colors.Background).Render(strings.Join(text, "\n"))
}

func (m *model) bar(fraction float64, width int) string {
	width = max(1, width)
	full := int(math.Round(max(0, min(1, fraction)) * float64(width)))
	return tone(strings.Repeat("━", full), m.skin.Colors.Accent) + tone(strings.Repeat("─", width-full), m.skin.Colors.Border)
}

func FormatSize(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	value := float64(bytes)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

func (m *model) wide() bool { return m.width >= 86 && m.height >= 20 }

func (m *model) detailWidth() int {
	if m.wide() {
		return m.width - m.width*60/100 - 4
	}
	return m.width - 4
}

func (m *model) treeHeight() int { return max(5, m.height-4) }
func (m *model) treePage() int   { return m.treeHeight() - 3 }

func windowTop(top, cursor, count int) int {
	return max(0, min(cursor, max(top, cursor-count+1)))
}

func tail(value string, width int) string {
	if ansi.StringWidth(value) <= width {
		return value
	}
	return ansi.TruncateLeft(value, ansi.StringWidth(value)-width+1, "…")
}

func wrap(value string, width int) []string {
	return strings.Split(ansi.Hardwrap(value, max(1, width), true), "\n")
}

func (m *model) menuLine(selected bool, value string) string {
	if selected {
		return m.skin.Selected.Render("› " + value)
	}
	return "  " + value
}

func (m *model) probeLabel(f media.File) string {
	if media.KindOf(f.Path) == media.XML {
		return "XML"
	}
	if f.Media != nil {
		return m.text("probe.ready")
	}
	if f.ProbeError != "" {
		return m.text("probe.failed")
	}
	return m.text("probe.pending")
}

func (m *model) fileLabel(n *node) string {
	name := safe(n.name)
	if n.path != n.fileKey {
		name = "↗ " + name
	}
	if target, ok := m.config.Links[n.fileKey]; ok {
		if target == "" {
			name = "× " + name
		} else {
			name = "* " + name
		}
	}
	return name
}

func (m *model) treeLines(width int) []string {
	if len(m.config.WorkingDirs) == 0 {
		return wrap(m.text("ui.empty_workspace"), width)
	}
	if len(m.rows) == 0 {
		return []string{m.text("ui.no_files")}
	}
	var lines []string
	for i := m.top; i < min(len(m.rows), m.top+m.treePage()); i++ {
		r := m.rows[i]
		n := r.node
		box := "[ ] "
		switch {
		case n.eligible == 0:
			box = "[·] "
		case n.checked == n.eligible:
			box = "[x] "
		case n.checked > 0:
			box = "[-] "
		}
		prefix := strings.Repeat("  ", min(r.depth, max(0, (width-18)/2))) + box
		name, label := safe(n.name), ""
		if n.fileKey == "" {
			if n.path == "" {
				name = m.text("paths.workspace")
			} else if n.dir != nil && n.dir.err != nil {
				label = m.text("status.directory_scan_failed")
			} else if scan := m.scans[n.path]; scan != nil && scan.ctx.Err() == nil {
				label = m.text("status.directory_scanning")
			}
			marker := "▸ "
			if m.isOpen(n.path) {
				marker = "▾ "
			}
			name = marker + name
			if n.group {
				name += " ◇"
			}
		} else {
			f := m.files[n.fileKey]
			name = m.fileLabel(n)
			label = FormatSize(f.Stamp.Size)
			switch {
			case !n.matched:
				name = "! " + name
				label = m.text("match." + string(m.matches[f.Path]))
			case !f.Confirmed:
				label = m.text("detail.unconfirmed")
			case f.ProbeError != "":
				name = "! " + name
			}
		}
		label = clip(label, max(0, width-ansi.StringWidth(prefix)-9))
		line := columns(prefix+name, m.skin.Muted.Render(label), width-2)
		lines = append(lines, m.menuLine(i == m.cursor, line))
	}
	return lines
}

func (m *model) detailView(width int) string {
	lines := m.detailLines(width - 4)
	top := min(m.detailScroll, max(0, len(lines)-m.treePage()))
	status := ""
	if n := m.current(); n != nil && n.fileKey != "" {
		status = m.probeLabel(m.files[n.fileKey])
	}
	if len(lines) > m.treePage() {
		status += fmt.Sprintf(" %d/%d", top+m.treePage(), len(lines))
	}
	return m.panel(m.text("panel.details"), status, lines[top:], width, m.treeHeight(), m.details)
}

func (m *model) helpLines(width int) []string {
	var lines []string
	for _, key := range []string{"move", "tree", "select", "filter", "link", "search", "scan", "settings", "quit"} {
		lines = append(lines, wrap(m.text("help."+key), width)...)
	}
	return lines
}

func (m *model) modal(width int) (string, []string) {
	switch {
	case m.editor != nil:
		return m.filterLines(width)
	case m.linking != nil:
		return m.linkLines(width)
	case m.picker != nil:
		return m.text("picker.title"), m.pickerLines(width)
	case m.settings != nil:
		return m.text("settings.title"), m.settingsLines(width)
	case m.help:
		lines := m.helpLines(width)
		return m.text("ui.keyboard_shortcuts"), lines[min(m.helpScroll, max(0, len(lines)-m.treePage())):]
	}
	return "", nil
}

func (m *model) stats(compact bool) string {
	var matched, selected int
	var total, chosen int64
	for path, f := range m.files {
		total += f.Stamp.Size
		if m.matches[path] == workspace.Matched {
			matched++
		}
		if _, ok := m.selected[path]; ok && f.Confirmed {
			selected++
			chosen += f.Stamp.Size
		}
	}
	if compact {
		return m.text("status.short", matched, len(m.files), selected, FormatSize(chosen))
	}
	return m.text("status.stats", len(m.files), FormatSize(total), matched, selected, FormatSize(chosen))
}

func (m *model) hints() (string, string) {
	switch {
	case m.saving:
		return m.text("settings.saving"), ""
	case m.editor != nil:
		e := m.editor
		if e.input.Focused() {
			return m.text("filter.typing"), ""
		}
		hint := "filter.range"
		switch e.cursor {
		case modified:
			hint = "filter.date"
		case extensions, codec:
			hint = "filter.multiple"
		case output, danmaku:
			hint = "filter.presence"
		case include, exclude:
			hint = "filter.globs"
		}
		return m.text(hint), m.text("filter.keys")
	case m.linking != nil:
		if m.linking.search.Focused() {
			return m.text("search.keys"), ""
		}
		return m.text("link.keys"), m.text("link.reset")
	case m.picker != nil:
		if m.picker.input.Focused() {
			return m.text("picker.path_hint"), ""
		}
		return m.text("picker.hint"), ""
	case m.settings != nil:
		return m.text("settings.directory_keys"), m.text("footer.back")
	case m.help:
		return m.text("footer.back"), ""
	case m.search.Focused():
		return m.text("search.keys"), ""
	case m.details:
		return m.text("footer.detail"), m.text("footer.keys")
	}
	toggle := m.text("filter.showAll")
	if m.showAll {
		toggle = m.text("filter.hide")
	}
	first := m.text("footer.tree", toggle)
	if n := m.current(); n != nil {
		if n.fileKey != "" && m.files[n.fileKey].Confirmed {
			first = m.text("link.action") + " · " + first
		}
		if n.dir != nil {
			first = m.text("footer.remove") + " · " + first
		}
	}
	if len(m.config.WorkingDirs) == 0 {
		return m.text("ui.add_first_directory"), m.text("footer.empty")
	}
	return first, m.text("footer.keys")
}

func (m *model) View() string {
	if m.setup != nil {
		return m.setupView()
	}
	width := max(1, m.width)
	if width < 24 || m.height < 12 {
		return clip(m.text("ui.nabe_window_too_small"), width)
	}
	draw := func(line string) string { return m.skin.Body.Render(fit(line, width)) }
	title, contents := m.modal(width - 4)
	header := m.skin.Accent.Render("Nabe " + m.version)
	if title == "" {
		header += "  " + m.text("filter.title") + " · " + m.filterSummary()
		if m.dependencyManager != nil && m.cancelDependencies == nil && !m.dependencies[deps.FFprobe].Ready {
			header = columns(header, m.text("status.probe_unavailable"), width)
		}
	}
	lines := []string{draw(header)}
	treeTitle := m.text("panel.files")
	if m.showAll {
		treeTitle += " · " + m.text("filter.showAll")
	}
	if q := m.query(); q != "" {
		treeTitle += " / " + safe(q)
	}
	switch {
	case title != "":
		lines = append(lines, m.panel(title, "", contents, width, m.treeHeight(), true))
	case m.wide():
		left := width * 60 / 100
		tree := m.panel(treeTitle, "", m.treeLines(left-4), left, m.treeHeight(), !m.details)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, tree, m.detailView(width-left)))
	case m.details:
		lines = append(lines, m.detailView(width))
	default:
		lines = append(lines, m.panel(treeTitle, "", m.treeLines(width-4), width, m.treeHeight(), true))
	}
	status := ""
	if title == "" {
		status = m.stats(m.width < 60)
	}
	if m.scanning() {
		if status != "" {
			status += " · "
		}
		status += m.text("status.directory_scanning")
	}
	if m.search.Focused() {
		status = m.search.View()
	} else if m.status != "" {
		status = columns(status, safe(m.status), width)
	}
	first, second := m.hints()
	return strings.Join(append(lines, draw(status), draw(first), draw(second)), "\n")
}
