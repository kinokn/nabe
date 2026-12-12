package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"nabe/internal/deps"
	"nabe/internal/media"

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

func (m *model) panel(title string, lines []string, width, height int, focused bool) string {
	return m.panelWithStatus(title, "", lines, width, height, focused)
}

func (m *model) panelWithStatus(title, status string, lines []string, width, height int, focused bool) string {
	inner := max(1, width-4)
	border := m.skin.Colors.Border
	if focused {
		border = m.skin.Colors.Focus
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

func clock(seconds float64) string {
	if seconds <= 0 || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return "—"
	}
	return (time.Duration(seconds * float64(time.Second)).Round(time.Second)).String()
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

func (m *model) treeLines(width int) []string {
	if len(m.config.WorkingDirs) == 0 {
		return append([]string{m.text("ui.empty_workspace")}, wrap(m.text("ui.add_first_directory"), width)...)
	}
	if len(m.rows) == 0 {
		return []string{m.text("ui.no_files")}
	}
	var lines []string
	for i := m.top; i < min(len(m.rows), m.top+m.treePage()); i++ {
		r := m.rows[i]
		prefix := strings.Repeat("  ", min(r.depth, width/4))
		name := safe(r.node.name)
		label := ""
		f := media.File{}
		if r.node.fileKey != "" {
			f = r.node.dir.files[r.node.fileKey]
		}
		switch {
		case r.node.fileKey == "":
			if r.node.path == "" {
				name = m.text("paths.workspace")
			} else if r.node.dir != nil && r.node.dir.err != nil {
				label = m.text("status.directory_scan_failed")
			} else if scan := m.scans[r.node.path]; scan != nil && !scan.canceled {
				label = m.text("status.directory_scanning")
			}
			marker := "▸ "
			if m.isOpen(r.node.path) {
				marker = "▾ "
			}
			name = marker + name
		case !f.Confirmed:
			label = m.text("detail.unconfirmed")
		default:
			label = m.probeLabel(f)
		}
		line := columns(prefix+name, m.skin.Muted.Render(label), width-2)
		lines = append(lines, m.menuLine(i == m.cursor, line))
	}
	return lines
}

func (m *model) detailLines(width int) []string {
	n := m.current()
	if n == nil {
		return nil
	}
	if n.path == "" {
		return []string{m.text("paths.workspace")}
	}
	lines := wrap(safe(n.path), width)
	if n.fileKey == "" {
		if n.dir != nil && n.dir.err != nil {
			lines = append(lines, "", m.text("status.directory_scan_failed"))
			lines = append(lines, wrap(safe(n.dir.err.Error()), width)...)
		}
		return lines
	}
	f := n.dir.files[n.fileKey]
	if !f.Confirmed {
		lines = append(lines, m.text("detail.unconfirmed_hint"))
	}
	lines = append(lines, "", columns(m.text("detail.size"), FormatSize(f.Stamp.Size), width),
		columns(m.text("detail.modified"), time.Unix(0, f.Stamp.MTime).Local().Format("2006-01-02 15:04:05"), width))
	if f.ProbeError != "" {
		return append(lines, wrap(safe(f.ProbeError), width)...)
	}
	if f.Media == nil {
		return lines
	}
	info, video := f.Media, f.Media.Video()
	rate := video.FPS
	if numerator, denominator, ok := strings.Cut(rate, "/"); ok {
		n, nErr := strconv.ParseFloat(numerator, 64)
		d, dErr := strconv.ParseFloat(denominator, 64)
		if nErr == nil && dErr == nil && n > 0 && d > 0 {
			rate = fmt.Sprintf("%.3g fps", n/d)
		}
	}
	lines = append(lines, "", columns(m.text("detail.container"), safe(info.Format.Name), width),
		columns(m.text("detail.video"), fmt.Sprintf("%s %d×%d", safe(video.Codec), video.Width, video.Height), width),
		columns(m.text("detail.fps"), safe(rate), width),
		columns(m.text("detail.duration"), clock(info.Duration()), width))
	if bps, err := strconv.ParseFloat(info.Format.Bitrate, 64); err == nil {
		lines = append(lines, columns(m.text("detail.bitrate"), fmt.Sprintf("%.0f kb/s", bps/1000), width))
	}
	for _, stream := range info.Streams {
		if stream.Type == "audio" {
			description := stream.Codec
			if stream.Channels > 0 {
				description += fmt.Sprintf(" · %d ch", stream.Channels)
			}
			if stream.SampleRate != "" {
				description += " · " + stream.SampleRate + " Hz"
			}
			lines = append(lines, columns(m.text("detail.audio"), safe(description), width))
		}
	}
	return lines
}

func (m *model) detailView(width int) string {
	lines := m.detailLines(width - 4)
	top := min(m.detailScroll, max(0, len(lines)-m.treePage()))
	status := ""
	if n := m.current(); n != nil && n.fileKey != "" {
		status = m.probeLabel(n.dir.files[n.fileKey])
	}
	return m.panelWithStatus(m.text("panel.details"), status, lines[top:], width, m.treeHeight(), m.details)
}

func (m *model) modal(width int) (string, []string) {
	switch {
	case m.picker != nil:
		return m.text("picker.title"), m.pickerLines(width)
	case m.settings != nil:
		return m.text("settings.title"), m.settingsLines(width)
	case m.help:
		var lines []string
		for _, key := range []string{"move", "tree", "search", "scan", "settings", "quit"} {
			lines = append(lines, wrap(m.text("help."+key), width)...)
		}
		return m.text("ui.keyboard_shortcuts"), lines
	}
	return "", nil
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
	totalFiles := 0
	for _, dir := range m.directories {
		totalFiles += len(dir.files)
	}
	lines := []string{draw(columns(m.skin.Accent.Render("Nabe "+m.version), m.text("status.file_count", totalFiles), width))}
	title, contents := m.modal(width - 4)
	switch {
	case title != "":
		lines = append(lines, m.panel(title, contents, width, m.treeHeight(), true))
	case m.wide():
		left := width * 60 / 100
		tree := m.panel(m.text("panel.files"), m.treeLines(left-4), left, m.treeHeight(), !m.details)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, tree, m.detailView(width-left)))
	case m.details:
		lines = append(lines, m.detailView(width))
	default:
		lines = append(lines, m.panel(m.text("panel.files"), m.treeLines(width-4), width, m.treeHeight(), true))
	}
	status := m.status
	if m.scanning() {
		status = m.text("status.scanning")
	}
	if status == "" && m.dependencyManager != nil && m.cancelDependencies == nil && !m.dependencies[deps.FFprobe].Ready {
		status = m.text("status.probe_unavailable")
	}
	if m.searching {
		status = m.search.View()
	} else {
		status = safe(status)
	}
	return strings.Join(append(lines, draw(status), draw(m.text("footer.keys")), draw(m.text("status.operations_disabled"))), "\n")
}
