package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"nabe/internal/config"
	"nabe/internal/export"
	"nabe/internal/media"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type exportForm struct {
	output, beside, register bool
	draft                    export.Settings
	cursor                   int
	input                    textinput.Model
}

func (m *model) exportTyping() bool {
	return m.exporting != nil && m.exporting.form != nil && m.exporting.form.input.Focused()
}

func (m *model) exportFields() []string {
	f := m.exporting.form
	if !f.output {
		return []string{"codec", "container", "cq", "preset", "audio"}
	}
	if f.beside {
		return []string{"location", "name"}
	}
	fields := []string{"location", "directory", "structure", "name"}
	if externalDirectory(f.draft.Export.Directory, m.config.WorkingDirs) {
		fields = append(fields, "register")
	}
	return fields
}

func (m *model) exportValue(s export.Settings, key string) string {
	e, o := s.Encoding, s.Export
	switch key {
	case "codec":
		return codecName(string(e.Codec))
	case "container":
		return strings.ToUpper(o.Container)
	case "cq":
		if e.CQ == 0 {
			return m.text("export.default")
		}
		return strconv.Itoa(e.CQ)
	case "preset":
		if e.Preset == "default" {
			return m.text("export.default")
		}
		return strings.ToUpper(e.Preset)
	case "audio":
		return m.text("export." + e.Audio)
	case "structure":
		return m.text("export." + string(o.Structure))
	case "location", "directory":
		if o.Directory == "" {
			return m.text("export.beside")
		}
		if key == "location" {
			return m.text("export.directory")
		}
		return safe(o.Directory)
	case "name":
		return safe(o.Name)
	}
	return ""
}

func (m *model) encodingSummary(s export.Settings) string {
	return strings.Join([]string{
		m.exportValue(s, "codec"), m.exportValue(s, "container"), "CQ " + m.exportValue(s, "cq"),
		m.text("export.preset") + " " + m.exportValue(s, "preset"),
		m.text("export.audio") + " " + m.exportValue(s, "audio"),
	}, " · ")
}

func (m *model) outputSummary(s export.Settings) string {
	parts := []string{m.exportValue(s, "directory")}
	if s.Export.Directory != "" {
		parts = append(parts, m.exportValue(s, "structure"))
	}
	return strings.Join(append(parts, safe(s.Export.Name)), " · ")
}

func (m *model) settingChanges() []string {
	var diff []string
	for _, key := range []string{"codec", "container", "cq", "preset", "audio", "directory", "structure", "name"} {
		a, b := m.exportValue(m.config.MediaSettings(), key), m.exportValue(m.exporting.request.Settings, key)
		if a != b {
			diff = append(diff, m.text("export."+key)+" "+a+" → "+b)
		}
	}
	if m.exporting.register != m.config.Export.AddToWorkspace {
		a, b := m.text("filter.yes"), m.text("filter.no")
		if m.exporting.register {
			a, b = b, a
		}
		diff = append(diff, m.text("export.register")+" "+a+" → "+b)
	}
	return diff
}

func (m *model) exportFormKey(msg tea.KeyMsg) tea.Cmd {
	d, key := m.exporting, msg.String()
	f := d.form
	fields := m.exportFields()
	field := fields[f.cursor]
	s := &f.draft
	e, o := &s.Encoding, &s.Export
	if f.input.Focused() {
		switch key {
		case "esc", "ctrl+c":
			f.input.Blur()
		case "enter":
			value := f.input.Value()
			switch field {
			case "cq":
				n, err := strconv.Atoi(value)
				if value != "" && (err != nil || n < 0) {
					m.notify("export.invalid_cq")
					return nil
				}
				e.CQ = n
			case "directory":
				if value == "" || filepath.VolumeName(value) != "" && !filepath.IsAbs(value) {
					m.notify("export.invalid_dir")
					return nil
				}
				o.Directory = filepath.Clean(config.Layout(m.config.Base).Path(value))
			case "name":
				o.Name = value
			}
			f.input.Blur()
		default:
			var cmd tea.Cmd
			f.input, cmd = f.input.Update(msg)
			return cmd
		}
		return nil
	}
	switch key {
	case "esc", "ctrl+c":
		d.form = nil
	case "s":
		if f.output && !f.beside && o.Directory == "" {
			m.notify("export.invalid_dir")
			return nil
		}
		if err := s.Validate(); err != nil {
			m.status = err.Error()
			return nil
		}
		d.form = nil
		if !externalDirectory(o.Directory, m.config.WorkingDirs) {
			f.register = m.config.Export.AddToWorkspace
		}
		d.register = f.register
		if *s == d.request.Settings {
			if !m.defaultsChanged() {
				d.save = false
			}
			return nil
		}
		d.request.Settings = *s
		d.save = false
		return m.checkExport(false)
	case "p":
		if field == "directory" {
			return m.browseTo(m.config.Base)
		}
	case "enter", " ", "left", "right", "h", "l":
		step := 1
		if key == "left" || key == "h" {
			step = -1
		}
		cycle := func(v string, values ...string) string {
			return values[(slices.Index(values, v)+len(values)+step)%len(values)]
		}
		switch field {
		case "codec":
			codecs := media.VideoCodecs()
			e.Codec = codecs[(slices.Index(codecs[:], e.Codec)+len(codecs)+step)%len(codecs)]
		case "container":
			o.Container = cycle(o.Container, "mp4", "mkv")
		case "preset":
			e.Preset = cycle(e.Preset, "default", "p1", "p2", "p3", "p4", "p5", "p6", "p7")
		case "audio":
			e.Audio = cycle(e.Audio, "copy", "aac")
		case "structure":
			o.Structure = export.Structure(cycle(string(o.Structure), string(export.Preserve), string(export.Flat)))
		case "location":
			f.beside = !f.beside
			if f.beside {
				o.Directory = ""
				o.Structure = m.config.Export.Structure
				f.register = m.config.Export.AddToWorkspace
			} else {
				o.Directory = d.request.Export.Directory
			}
		case "register":
			f.register = !f.register
		case "cq", "directory", "name":
			if key != "enter" && key != " " {
				if field == "cq" {
					e.CQ = max(0, e.CQ+step)
				}
				return nil
			}
			f.input = textinput.New()
			f.input.Prompt = "› "
			resizeInput(&f.input, m.width-2)
			value := o.Name
			if field == "directory" {
				value = o.Directory
			}
			if field == "cq" {
				value = strconv.Itoa(e.CQ)
			}
			f.input.SetValue(value)
			f.input.CursorEnd()
			return f.input.Focus()
		}
	default:
		f.cursor = moveCursor(key, f.cursor, len(fields), 1)
	}
	return nil
}

func (m *model) exportFormView() string {
	d := m.exporting
	f := d.form
	w := m.width - 2
	title := "export.encoding"
	if f.output {
		title = "export.output"
	}
	fields := m.exportFields()
	key := fields[f.cursor]
	hint := ""
	switch key {
	case "directory":
		hint = m.text("export.dir_hint")
	case "cq":
		hint = m.text("export.cq_hint")
	case "name":
		hint = "{name} · {filename} · {ext} · {codec}"
	}
	var rows []string
	for i, field := range fields {
		value := m.exportValue(f.draft, field)
		switch field {
		case "location":
			if !f.beside {
				value = m.text("export.directory")
			}
			value = "‹ " + value + " ›"
		case "directory":
			if f.draft.Export.Directory == "" {
				value = "—"
			}
		case "register", "name", "cq":
		default:
			value = "‹ " + value + " ›"
		}
		line := fit(m.text("export."+field), 13) + middle(value, w-15)
		if field == "register" {
			line = checkBox(f.register) + m.text("export.register")
		}
		rows = append(rows, m.menuLine(i == f.cursor, line))
	}
	example := m.encodingSummary(f.draft)
	if f.output {
		path := d.list().current()
		if path == "" {
			path = d.videos.paths[0]
		}
		target, err := d.request.Workspace.Target(path, f.draft)
		example = ""
		if err == nil && (f.beside || f.draft.Export.Directory != "") {
			example = fmt.Sprintf("%s → %s", filepath.Base(path), target)
		}
	}
	if err := f.draft.Validate(); err != nil {
		hint = err.Error()
	}
	foot := m.dialogFooter(hint, m.keys(m.exportKeys()))
	if f.input.Focused() {
		foot = append([]string{f.input.View()}, foot...)
	}
	page := max(1, m.height-len(foot)-3)
	if len(rows) < page && example != "" {
		if len(rows)+1 < page {
			rows = append(rows, "")
		}
		rows = append(rows, m.skin.Secondary.Render(middle(safe(example), w)))
	}
	return m.frame([]string{m.title(m.text("export.title")+" / "+m.text(title), "")}, rows[windowTop(0, f.cursor, page):], foot)
}
