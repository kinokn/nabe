package tui

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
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

func (m *model) bar(fraction float64, width int) string {
	width = max(1, width)
	full := int(math.Round(max(0, min(1, fraction)) * float64(width)))
	return tone(strings.Repeat("━", full), m.skin.Colors.Accent) + tone(strings.Repeat("─", width-full), m.skin.Colors.Border)
}

func FormatSize(bytes int64) string {
	return formatSize(bytes, false)
}

func formatSize(bytes int64, compact bool) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value := float64(bytes)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	if compact {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", value), ".0") + " " + units[unit][:1]
	}
	return fmt.Sprintf("%.2f %s", value, units[unit])
}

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

func middle(s string, width int) string {
	if ansi.StringWidth(s) <= width {
		return s
	}
	head := ansi.Truncate(s, max(0, min(width/2, width-8)), "")
	return head + tail(s, width-ansi.StringWidth(head))
}

func (m *model) menuLine(selected bool, value string) string {
	if selected {
		return m.skin.Selected.Render("› " + value)
	}
	return "  " + value
}

func (m *model) heading(title string, focused bool) string {
	style := m.skin.Secondary
	if focused {
		style = style.Foreground(m.skin.Colors.Focus).Bold(true)
	}
	return style.Render(title)
}

func (m *model) title(page, summary string) string {
	brand := "Nabe " + m.version
	if ansi.StringWidth(brand+" / "+page+"  "+summary) > m.width-2 {
		brand = "Nabe"
	}
	return columns(m.skin.Accent.Render(brand)+" / "+page, summary, m.width-2)
}

// Pack whole shortcuts in priority order. The rest are available in Help.
func (m *model) keys(groups ...string) []string {
	width := m.width - 2
	var lines []string
	line := ""
	for _, group := range groups {
		if line != "" && len(lines) == 0 {
			lines = append(lines, line)
			line = ""
		}
		for _, action := range strings.Split(group, " · ") {
			if action == "" || ansi.StringWidth(action) > width {
				continue
			}
			if line != "" && ansi.StringWidth(line+" · "+action) > width {
				lines = append(lines, line)
				if len(lines) == 2 {
					return lines
				}
				line = ""
			}
			if line != "" {
				line += " · "
			}
			key, label, _ := strings.Cut(action, " ")
			line += tone(key, m.skin.Colors.Focus) + " " + m.skin.Secondary.Render(label)
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func (m *model) frame(head, body, foot []string) string {
	width := m.width - 2
	rule := tone(strings.Repeat("─", width), m.skin.Colors.Border)
	lines := append(head, rule)
	end := m.height - 1 - len(foot)
	lines = append(lines, body[:min(len(body), max(0, end-len(lines)))]...)
	for len(lines) < end {
		lines = append(lines, "")
	}
	lines = append(lines, rule)
	lines = append(lines, foot...)
	// Lip Gloss resets both colors after each styled span. Restore the
	// theme between spans, including the space after the pane divider.
	start, reset, _ := strings.Cut(m.skin.Body.Render(" "), " ")
	for i, line := range lines {
		line = fit(line, width)
		if reset != "" {
			line = strings.ReplaceAll(line, reset, reset+start)
		}
		lines[i] = start + " " + line + " " + reset
	}
	return strings.Join(lines, "\n")
}

func (m *model) wide() bool { return m.width >= 96 && m.height >= 20 }

func (m *model) paneWidths() (int, int) {
	if !m.wide() {
		return m.width - 2, m.width - 2
	}
	left := (m.width - 5) * 3 / 5
	return left, m.width - 5 - left
}

func (m *model) panes(left, right []string, focusRight bool, height int) []string {
	if !m.wide() {
		if focusRight {
			return right
		}
		return left
	}
	width, _ := m.paneWidths()
	divider := tone(" │ ", m.skin.Colors.Border)
	lines := make([]string, height)
	for i := range lines {
		var a, b string
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		lines[i] = fit(a, width) + divider + b
	}
	return lines
}

func resizeInput(input *textinput.Model, width int) {
	input.Width = max(1, width-ansi.StringWidth(input.Prompt)-1)
	// Bubbles recalculates the horizontal viewport when the cursor is set.
	input.SetCursor(input.Position())
}

func (m *model) tooSmall() bool { return m.width < 40 || m.height < 12 }

func (m *model) View() string {
	switch {
	case m.tooSmall():
		return clip(m.text("ui.nabe_window_too_small"), max(1, m.width))
	case m.help:
		return m.helpView()
	case m.setup != nil:
		return m.setupView()
	case m.editor != nil:
		return m.filterView()
	case m.linking != nil:
		return m.linkView()
	case m.picker != nil || m.settings != nil:
		return m.settingsView()
	case m.cleanup != nil:
		return m.cleanupView()
	case m.processing != nil:
		return m.processingView()
	case m.exporting != nil:
		return m.exportView()
	default:
		return m.workspaceView()
	}
}

func (m *model) dialogFooter(hint string, keys []string) []string {
	if m.saving {
		return []string{m.text("settings.saving")}
	}
	if m.status != "" {
		hint = safe(m.status)
	}
	if hint == "" {
		return keys
	}
	notes := strings.Split(ansi.Wrap(hint, m.width-2, ""), "\n")
	if len(notes) > 2 {
		notes = []string{middle(hint, m.width-2)}
	}
	for i, s := range notes {
		if m.status != "" {
			notes[i] = tone(s, m.skin.Colors.Warning)
		} else {
			notes[i] = m.skin.Secondary.Render(s)
		}
	}
	return append(notes, keys...)
}
