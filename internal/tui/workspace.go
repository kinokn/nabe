package tui

import (
	"fmt"
	"strings"

	"nabe/internal/deps"
	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/x/ansi"
)

// Use the tree's root labels so same-name working directories keep their full paths.
func (m *model) listPath(path string) string {
	dir := m.files[path].Directory
	for _, root := range m.tree.children {
		if root.path == dir && root.name != dir {
			return safe(root.name + strings.TrimPrefix(path, dir))
		}
	}
	return safe(path)
}

func (m *model) fileLabel(n *node) string {
	name := safe(n.name)
	if n.path != n.fileKey {
		name = "↗ " + name
	}
	if link, ok := m.config.Links[n.fileKey]; ok {
		switch {
		case link.Identity != m.files[n.fileKey].Stamp.LinkID(), link.Target != "" && !link.Matches(m.files[link.Target]):
			return "? " + name
		case link.Target == "":
			return "× " + name
		default:
			return "* " + name
		}
	}
	return name
}

func (m *model) fileStatus(f media.File) string {
	switch {
	case !f.Confirmed || f.Stamp.Identity == "":
		return m.text("detail.unconfirmed")
	case m.matches[f.Path] == workspace.Excluded:
		return m.text("match.excluded")
	case f.ProbeError != "":
		return m.text("probe.failed")
	case m.matches[f.Path] != workspace.Matched:
		return m.text("match." + string(m.matches[f.Path]))
	}
	return ""
}

func (m *model) treeLine(r row, width int, current bool) string {
	n := r.node
	box := "[ ]"
	switch {
	case n.eligible == 0:
		box = "[·]"
	case n.checked == n.eligible:
		box = "[x]"
	case n.checked > 0:
		box = "[-]"
	}
	marker, name, status := "  ", safe(n.name), ""
	if n.fileKey != "" {
		name = m.fileLabel(n)
		status = m.fileStatus(m.files[n.fileKey])
		if m.files[n.fileKey].ProbeError != "" && m.matches[n.fileKey] == workspace.Excluded {
			name = "! " + name
		}
	} else {
		marker = "▸ "
		if m.isOpen(n.path) {
			marker = "▾ "
		}
		switch {
		case n.path == "":
			name = m.text("paths.workspace")
		case n.dir != nil && n.dir.err != nil:
			status = m.text("status.directory_scan_failed")
		case m.scans[n.path] != nil && m.scans[n.path].ctx.Err() == nil:
			status = m.text("status.directory_scanning")
		}
	}
	// Make room for the extension and the reason an item is unavailable
	// before spending cells on indentation or size.
	room := width - 2 - 2 - 4
	if status != "" {
		room -= ansi.StringWidth(status) + 2
	}
	indent := min(2*r.depth, max(0, width-32))
	room -= indent
	if n.fileKey != "" && status == "" {
		size := formatSize(m.files[n.fileKey].Stamp.Size, true)
		if ansi.StringWidth(name)+2+ansi.StringWidth(size) <= room {
			status = size
		}
	}
	name = middle(name, room)
	if !current {
		color := m.skin.Colors.Secondary
		if n.fileKey != "" && !n.matched {
			name = m.skin.Muted.Render(name)
		}
		if n.checked > 0 && n.checked == n.eligible {
			box = tone(box, m.skin.Colors.Success)
		}
		if status != "" && (n.fileKey == "" || m.files[n.fileKey].ProbeError != "" || !m.files[n.fileKey].Confirmed) {
			color = m.skin.Colors.Warning
		}
		if status != "" {
			status = tone(status, color)
		}
	}
	prefix := strings.Repeat(" ", indent) + marker + box + " "
	return m.menuLine(current, columns(prefix+name, status, width-2))
}

func (m *model) treeLines(width, page int) []string {
	title := m.text("panel.files")
	if m.showAll {
		title += " · " + m.text("filter.all_files")
	}
	if query := m.query(); query != "" && !m.search.Focused() {
		title += " / " + safe(query)
	}
	lines := []string{m.heading(title, !m.details)}
	if len(m.rows) == 0 {
		return append(lines, m.text("ui.no_files"))
	}
	if !m.showAll && !m.tree.matched && !m.scanning() {
		lines[0] = columns(lines[0], m.text("ui.no_files"), width)
	}
	top := windowTop(m.top, m.cursor, page)
	for i := top; i < min(len(m.rows), top+page); i++ {
		lines = append(lines, m.treeLine(m.rows[i], width, i == m.cursor))
	}
	return lines
}

func (m *model) probeCounts(waiting, unknown, width int) string {
	for _, key := range []string{"status.probes", "status.probes_short", "status.probes_tiny"} {
		if s := m.text(key, waiting, unknown); ansi.StringWidth(s) <= width {
			return s
		}
	}
	return fmt.Sprintf("%d/%d", waiting, unknown)
}

func (m *model) stats() (string, string) {
	var matched, selected, waiting, unknown int
	var chosen int64
	for path, f := range m.files {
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
	status := m.text("status.stats", matched, len(m.files), selected, FormatSize(chosen))
	if ansi.StringWidth(status) > m.width-2 {
		status = m.text("status.short", matched, len(m.files), selected, formatSize(chosen, true))
	}
	available := m.width - 2 - ansi.StringWidth("Nabe / "+m.text("paths.workspace")+"  ")
	var summary string
	if m.filter.NeedsMedia() {
		summary = m.probeCounts(waiting, unknown, available)
	}
	if m.dependencyManager != nil && m.cancelDependencies == nil && !m.dependencies[deps.FFprobe].Ready {
		warning := m.text("status.probe_unavailable")
		if summary == "" {
			summary = warning
		} else if ansi.StringWidth(summary+warning)+3 <= available {
			summary += " · " + warning
		}
	}
	return status, summary
}

func (m *model) workspaceKeys() []string {
	switch {
	case m.search.Focused():
		return m.keys(m.text("search.keys"))
	case len(m.config.WorkingDirs) == 0:
		return m.keys(m.text("footer.empty"))
	case m.details:
		return m.keys(m.text("footer.detail"))
	}
	actions := m.text("footer.tree")
	if m.width < 60 {
		return m.keys(actions, m.text("footer.keys"))
	}
	actions += " · " + m.text("footer.search")
	if n := m.current(); n != nil {
		switch {
		case n.fileKey != "" && linkable(m.files[n.fileKey]):
			actions += " · " + m.text("link.action")
		case n.dir != nil:
			actions += " · " + m.text("footer.remove")
		}
	}
	return m.keys(actions, m.text("footer.keys"))
}

// Two separators, the page and panel headings, one status and two key rows.
func (m *model) treePage() int { return max(1, m.height-7-len(m.filterSummary())) }

func (m *model) workspaceView() string {
	width := m.width - 2
	status, summary := m.stats()
	head := []string{m.title(m.text("paths.workspace"), m.skin.Secondary.Render(summary))}
	head = append(head, m.filterSummary()...)
	keys := m.workspaceKeys()
	switch {
	case m.saving:
		status = m.text("settings.saving")
		keys = nil
	case m.search.Focused():
		status = m.search.View()
	case m.status != "" || m.scanning():
		feedback := m.text("status.directory_scanning")
		if m.status != "" {
			feedback = safe(m.status)
		}
		feedback = tone(middle(feedback, width), m.skin.Colors.Warning)
		if ansi.StringWidth(status+feedback)+2 <= width {
			status = columns(status, feedback, width)
		} else {
			status = feedback
		}
	case len(m.config.WorkingDirs) == 0:
		status = ""
	}
	foot := append([]string{status}, keys...)
	for len(foot) < 3 {
		foot = append(foot, "")
	}
	page := m.height - len(head) - len(foot) - 3
	left, right := m.paneWidths()
	var tree, detail []string
	if len(m.config.WorkingDirs) == 0 {
		return m.frame(head, []string{m.text("ui.empty_workspace"), m.text("ui.add_first_directory")}, foot)
	}
	if m.wide() || !m.details {
		tree = m.treeLines(left, page)
	}
	if m.wide() || m.details {
		lines := m.detailLines(right)
		top := min(m.detailScroll, max(0, len(lines)-page))
		title := m.heading(m.text("panel.details"), m.details)
		if len(lines) > page {
			title = columns(title, fmt.Sprintf("%d/%d", top+page, len(lines)), right)
		}
		detail = append([]string{title}, lines[top:]...)
	}
	return m.frame(head, m.panes(tree, detail, m.details, page+1), foot)
}
