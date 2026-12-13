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

func (m *model) treeHeight() int {
	if m.filter.NeedsMedia() && m.editor == nil && m.linking == nil && !m.help && m.settings == nil && m.picker == nil {
		return max(5, m.height-5)
	}
	return max(5, m.height-4)
}
func (m *model) treePage() int { return m.treeHeight() - 3 }

func windowTop(top, cursor, count int) int {
	return max(0, min(cursor, max(top, cursor-count+1)))
}

func tail(value string, width int) string {
	w := ansi.StringWidth(value)
	if w <= width {
		return value
	}
	n := w - width + 1
	part := ansi.TruncateLeft(value, n, "…")
	// A cut through a wide grapheme keeps that entire character.
	if ansi.StringWidth(part) > width {
		part = ansi.TruncateLeft(value, n+1, "…")
	}
	return part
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
	if link, ok := m.config.Links[n.fileKey]; ok {
		switch {
		case link.Identity != m.files[n.fileKey].Stamp.LinkID(), link.Target != "" && !link.Matches(m.files[link.Target]):
			name = "? " + name
		case link.Target == "":
			name = "× " + name
		default:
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
		prefix := strings.Repeat("  ", min(r.depth, max(0, (width-26)/2))) + box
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
		room := width - 2 - ansi.StringWidth(prefix)
		if room < ansi.StringWidth(label)+14 {
			if n.dir != nil && n.dir.err != nil || n.fileKey != "" && !m.files[n.fileKey].Confirmed {
				name = "! " + name
			}
			label = ""
		}
		if label != "" {
			room -= ansi.StringWidth(label) + 2
		}
		if ansi.StringWidth(name) > room {
			head := ansi.Truncate(name, room/2, "")
			name = head + tail(name, room-ansi.StringWidth(head))
		}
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

func (m *model) probeCounts(waiting, unknown, width int) string {
	s := m.text("status.probes", waiting, unknown)
	if ansi.StringWidth(s) > width {
		s = m.text("status.probes_short", waiting, unknown)
	}
	if ansi.StringWidth(s) > width {
		return m.text("status.probes_tiny", waiting, unknown)
	}
	return s
}

func (m *model) stats(compact bool) (string, string) {
	var matched, selected, waiting, unknown int
	var total, chosen int64
	for path, f := range m.files {
		total += f.Stamp.Size
		switch m.matches[path] {
		case workspace.Matched:
			matched++
		case workspace.Waiting:
			waiting++
		case workspace.Undetermined:
			unknown++
		}
		if _, ok := m.selected[path]; ok && f.Confirmed {
			selected++
			chosen += f.Stamp.Size
		}
	}
	probes := ""
	if m.filter.NeedsMedia() {
		probes = m.probeCounts(waiting, unknown, m.width)
	}
	if compact {
		return m.text("status.short", matched, len(m.files), selected, FormatSize(chosen)), probes
	}
	return m.text("status.stats", len(m.files), FormatSize(total), matched, selected, FormatSize(chosen)), probes
}

func (m *model) hints() (string, string) {
	fitHint := func(full, compact string) string {
		if ansi.StringWidth(full) <= m.width {
			return full
		}
		return compact
	}
	back := m.text("footer.back")
	search := fitHint(m.text("search.keys"), m.text("search.short"))
	keys := fitHint(m.text("footer.keys"), fitHint(m.text("footer.short"), "? d r s e c q"))
	switch {
	case m.saving:
		return m.text("settings.saving"), ""
	case m.editor != nil:
		e := m.editor
		if e.input.Focused() {
			if hint := m.text("filter.typing"); ansi.StringWidth(hint) <= m.width {
				return hint, ""
			}
			return m.text("filter.entry"), "Ctrl+S " + m.text("filter.save")
		}
		hint, short := "filter.range", "Enter · min..max"
		switch e.cursor {
		case modified:
			hint, short = "filter.date", "Enter · YYYY-MM-DD.., 7d"
		case extensions, codec:
			hint, short = "filter.multiple", "←→ · Space · Enter"
		case output, danmaku:
			hint = "filter.presence"
		case include, exclude:
			hint, short = "filter.globs", "Enter · EP*,*.xml"
		}
		actions := fitHint(m.text("filter.short"), "s Esc Del Ctrl+R PgUp/Dn")
		return fitHint(m.text(hint), short), fitHint(m.text("filter.keys"), actions)
	case m.linking != nil:
		if m.linking.search.Focused() {
			return search, ""
		}
		return fitHint(m.text("link.keys"), m.text("link.short")), fitHint(m.text("link.reset"), m.text("link.short_reset"))
	case m.picker != nil:
		if m.picker.input.Focused() {
			return fitHint(m.text("picker.path_hint"), m.text("search.short")), ""
		}
		return fitHint(m.text("picker.hint"), m.text("picker.short")), ""
	case m.settings != nil:
		return fitHint(m.text("settings.directory_keys"), m.text("settings.short")), back
	case m.help:
		return back, ""
	case m.search.Focused():
		return search, ""
	case m.details:
		return fitHint(m.text("footer.detail"), "Tab · ↑↓ · PgUp/PgDn"), keys
	case len(m.config.WorkingDirs) == 0:
		return fitHint(m.text("ui.add_first_directory"), m.text("footer.add")), fitHint(m.text("footer.empty"), "? s q")
	}
	toggle := m.text("filter.showAll")
	if m.showAll {
		toggle = m.text("filter.hide")
	}
	prefix := ""
	if n := m.current(); n != nil {
		if n.fileKey != "" && m.files[n.fileKey].Confirmed {
			prefix = m.text("link.action") + " · "
		} else if n.dir != nil {
			prefix = m.text("footer.remove") + " · "
			if ansi.StringWidth(prefix+"Space f v / Tab") > m.width {
				prefix = "x · "
			}
		}
	}
	short := fitHint(prefix+m.text("footer.tree_short"), prefix+"Space f v / Tab")
	return fitHint(prefix+m.text("footer.tree", toggle), short), keys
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
		available := width
		var warning string
		if m.dependencyManager != nil && m.cancelDependencies == nil && !m.dependencies[deps.FFprobe].Ready {
			warning = m.text("status.probe_unavailable")
			available -= ansi.StringWidth(warning) + 2
		}
		if available < 42 {
			header = ""
		} else {
			header += "  "
		}
		if available >= 20 {
			header += m.text("filter.title") + " · "
		}
		header += m.filterSummary(available - ansi.StringWidth(header))
		header = columns(header, warning, width)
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
		var probes string
		status, probes = m.stats(m.width < 60)
		if probes != "" {
			lines = append(lines, draw(probes))
		}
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
