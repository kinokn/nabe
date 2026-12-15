package tui

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"nabe/internal/filesystem"
	"nabe/internal/media"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) cleanupKeys() string {
	d := m.cleanup
	switch {
	case d.detail:
		return m.text("footer.back")
	case d.pending != nil:
		return m.text("cleanup.confirm_keys")
	case d.result:
		return m.text("cleanup.result_keys")
	}
	keys := m.text("cleanup.keys")
	for _, item := range d.items {
		if !item.keep && m.cleanupAvailable(item) {
			return m.text("cleanup.review_key") + " · " + keys
		}
	}
	return keys
}

// Escaping control characters keeps different filenames distinguishable during review.
func cleanupName(name string) string {
	if !utf8.ValidString(name) || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return strconv.Quote(name)
	}
	return name
}

func (m *model) cleanupStatus(item cleanupItem) string {
	if !m.cleanup.result {
		switch {
		case !m.cleanupAvailable(item):
			return m.text("detail.unconfirmed")
		case item.keep:
			return m.text("cleanup.keep")
		default:
			return m.text("cleanup.delete")
		}
	}
	switch {
	case item.err == nil:
		return m.text("cleanup.deleted")
	case item.attempted:
		return m.text("cleanup.failed")
	case errors.Is(item.err, fs.ErrNotExist):
		return m.text("cleanup.missing")
	case errors.Is(item.err, filesystem.ErrFileChanged):
		return m.text("cleanup.changed")
	case errors.Is(item.err, filesystem.ErrMountChanged):
		return m.text("cleanup.mount")
	case errors.Is(item.err, filesystem.ErrDirectoryChanged):
		return m.text("cleanup.directory")
	default:
		return m.text("cleanup.unverified")
	}
}

func (m *model) cleanupDetails() []string {
	item := m.cleanup.items[m.cleanup.cursor]
	width := m.width - 2
	lines := wrap(cleanupName(item.path), width)
	lines = append(lines, wrap(m.cleanupStatus(item)+" · "+FormatSize(item.stamp.Size), width)...)
	switch item.err {
	case nil, filesystem.ErrFileChanged, filesystem.ErrMountChanged, filesystem.ErrDirectoryChanged:
	case errUnconfirmed:
		lines = append(lines, wrap(m.text("detail.unconfirmed_hint"), width)...)
	default:
		lines = append(lines, wrap(safe(item.err.Error()), width)...)
	}
	return lines
}

// Wrap between counts, keeping each number with its label or unit.
func cleanupLines(summary string, width int) []string {
	parts := strings.Split(summary, " · ")
	lines := []string{parts[0]}
	for _, part := range parts[1:] {
		last := len(lines) - 1
		if ansi.StringWidth(lines[last]+" · "+part) > width {
			lines = append(lines, part)
		} else {
			lines[last] += " · " + part
		}
	}
	return lines
}

func (m *model) cleanupSummary() []string {
	d := m.cleanup
	width := m.width - 2
	var total int64
	if d.result {
		var deleted, skipped, failed int
		for _, item := range d.items {
			switch {
			case item.err == nil:
				deleted++
				total += item.stamp.Size
			case item.attempted:
				failed++
			default:
				skipped++
			}
		}
		lines := cleanupLines(m.text("cleanup.counts", deleted, skipped, failed), width)
		return append(lines, wrap(m.text("cleanup.removed", FormatSize(total)), width)...)
	}
	var count, xml int
	items := d.items
	if d.pending != nil {
		items = d.pending
	}
	for _, item := range items {
		if d.pending == nil && (item.keep || !m.cleanupAvailable(item)) {
			continue
		}
		count++
		total += item.stamp.Size
		if media.KindOf(item.path) == media.XML {
			xml++
		}
	}
	summary := m.text("cleanup.summary", count, count-xml, xml, FormatSize(total))
	return cleanupLines(summary, width)
}

func (m *model) cleanupView() string {
	d := m.cleanup
	width := m.width - 2
	title := "cleanup.title"
	if d.result {
		title = "cleanup.result"
	} else if d.pending != nil {
		title = "cleanup.confirm"
	}
	head := []string{m.title(m.text(title), "")}
	if d.running != nil {
		return m.frame(head, []string{m.text("cleanup.running")}, nil)
	}
	keys := m.keys(m.cleanupKeys())
	if d.detail {
		lines := m.cleanupDetails()
		d.scroll = min(d.scroll, max(0, len(lines)-(m.height-4)))
		return m.frame(head, lines[d.scroll:], keys)
	}
	if d.pending != nil {
		body := m.cleanupSummary()
		body = append(body, tone(m.text("cleanup.warning"), m.skin.Colors.Warning), "")
		prompt := m.text("cleanup.prompt")
		input := tail(safe(string(d.input)), width-ansi.StringWidth(prompt)-3)
		body = append(body, prompt+"["+m.heading(input+"_", true)+"]")
		return m.frame(head, body, m.dialogFooter("", keys))
	}
	foot := keys
	if !d.result {
		foot = m.dialogFooter(m.text("cleanup.warning"), keys)
	}
	head = append(head, m.cleanupSummary()...)
	height := m.height - len(head) - len(foot) - 2
	var body []string
	if d.result {
		d.page = height
		d.top = windowTop(d.top, d.cursor, height)
		for i := d.top; i < min(len(d.items), d.top+height); i++ {
			item := d.items[i]
			status := m.cleanupStatus(item)
			path := middle(cleanupName(item.path), width-ansi.StringWidth(status)-4)
			if i != d.cursor && item.err != nil {
				status = tone(status, m.skin.Colors.Warning)
			}
			body = append(body, m.menuLine(i == d.cursor, columns(path, status, width-2)))
		}
		return m.frame(head, body, foot)
	}

	// Count directory headings as rows, including a repeated heading when
	// the viewport begins in the middle of a directory.
	d.top = min(d.top, d.cursor)
	for i, used := d.cursor, 2; i > d.top; i-- {
		used++
		if filepath.Dir(d.items[i].path) != filepath.Dir(d.items[i-1].path) {
			used++
		}
		if used > height {
			d.top = i
			break
		}
	}
	d.page = 0
	var dir string
	for i := d.top; i < len(d.items) && len(body) < height; i++ {
		item := d.items[i]
		if next := filepath.Dir(item.path); dir != next {
			if len(body)+2 > height {
				break
			}
			dir = next
			body = append(body, m.heading(middle(cleanupName(dir), width), true))
		}
		d.page++
		available := m.cleanupAvailable(item)
		box := checkBox(!item.keep)
		if !available {
			box = "[·] "
		}
		label := m.cleanupStatus(item)
		status := FormatSize(item.stamp.Size) + "  " + fit(label, max(6, ansi.StringWidth(label)))
		name := middle(cleanupName(filepath.Base(item.path)), width-ansi.StringWidth(status)-8)
		line := columns(box+name, status, width-2)
		if i != d.cursor && (item.keep || !available) {
			line = m.skin.Muted.Render(line)
		}
		body = append(body, m.menuLine(i == d.cursor, line))
	}
	return m.frame(head, body, foot)
}
