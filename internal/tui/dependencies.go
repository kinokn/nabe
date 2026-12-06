package tui

import (
	"nabe/internal/deps"
	"nabe/internal/encoder"
	"nabe/internal/recording"
)

func (m *model) confirmEncoding(requests []encoder.Request) bool {
	if !m.canEncode(requests) {
		return false
	}
	for i := range requests {
		if requests[i].Codec == "" {
			requests[i].Codec = m.codec
		}
	}
	m.confirm = requests
	return true
}

func (m *model) canEncode(requests []encoder.Request) bool {
	for _, request := range requests {
		var file *recording.Recording
		if node := m.index[request.Path]; node != nil {
			file = node.file
		}
		if name := m.encodeBlocker(file); name != "" {
			m.notify("status.dependencies_encode", name)
			return false
		}
	}
	return true
}

func (m *model) encodeBlocker(file *recording.Recording) string {
	if m.dependencyManager == nil {
		return ""
	}
	for _, name := range []string{deps.FFmpeg, deps.FFprobe} {
		if !m.dependencies[name].Ready {
			return name
		}
	}
	if !m.dependencies[deps.Danmaku].Ready && (file == nil || file.Danmaku.State == recording.DanmakuPresent) {
		return deps.Danmaku
	}
	return ""
}

func (m *model) availablePaths(paths []string) []string {
	if m.dependencyManager == nil || m.dependencies.Missing() == 0 {
		return paths
	}
	var available []string
	for _, path := range paths {
		if node := m.index[path]; node != nil && m.encodeBlocker(node.file) == "" {
			available = append(available, path)
		}
	}
	return available
}
