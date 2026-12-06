package tui

import (
	"path/filepath"
	"sort"
	"strings"

	"nabe/internal/cleanup"
	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
)

type node struct {
	key, path string
	record    *recording.Recording
	file      *cleanup.Candidate
	children  []*node
	parent    *node
}

type row struct {
	node  *node
	depth int
}

func makeTree(c config.Settings, records map[string]recording.Recording) (*node, map[string]*node) {
	root := &node{key: "dir:" + c.Source, path: c.Source}
	folders := map[string]*node{c.Source: root}
	index := make(map[string]*node, len(records))
	var folder func(string) *node
	folder = func(path string) *node {
		if n := folders[path]; n != nil {
			return n
		}
		parent := folder(filepath.Dir(path))
		n := &node{key: "dir:" + path, path: path, parent: parent}
		parent.children = append(parent.children, n)
		folders[path] = n
		return n
	}
	for _, r := range records {
		dir := filepath.Dir(r.Path)
		if r.OutputOnly() {
			relative, err := filepath.Rel(c.Output, dir)
			if err != nil || !filesystem.Contains(c.Output, dir) {
				continue
			}
			dir = filepath.Join(c.Source, relative)
		}
		if !filesystem.Contains(c.Source, dir) {
			continue
		}
		parent := folder(dir)
		group := &node{key: "record:" + r.Path, path: r.Path, record: &r, parent: parent}
		for _, file := range cleanup.Candidates(r) {
			group.children = append(group.children, &node{key: "file:" + file.Path, path: file.Path, record: &r, file: &file, parent: group})
		}
		index[r.Path] = group
		parent.children = append(parent.children, group)
	}
	for _, dir := range folders {
		sort.Slice(dir.children, func(i, j int) bool {
			a, b := dir.children[i], dir.children[j]
			if (a.record == nil) != (b.record == nil) {
				return a.record == nil
			}
			return filepath.Base(a.path) < filepath.Base(b.path)
		})
	}
	return root, index
}

var compactDate = strings.NewReplacer("-", "", "/", "", ".", "")

func matches(r *recording.Recording, filter int, terms []string) bool {
	done := r.Output.Verification == recording.Verified || r.OutputOnly()
	if (filter == 1 && !done) || (filter == 2 && done) {
		return false
	}
	paths := strings.ToLower(strings.Join([]string{r.Path, r.Danmaku.Path, r.Output.Path}, "\n"))
	for _, term := range terms {
		if strings.Contains(paths, term) {
			continue
		}
		date := compactDate.Replace(term)
		if len(date) != 8 || strings.Trim(date, "0123456789") != "" ||
			!strings.Contains(compactDate.Replace(paths), date) {
			return false
		}
	}
	return true
}

func treeRows(root *node, expanded, searchCollapsed map[string]bool, cleanupMode bool, filter int, query string) []row {
	if root == nil {
		return nil
	}
	terms := searchTerms(query)
	filtering := filter != 0 || len(terms) != 0
	visible := make(map[*node]bool)
	var classify func(*node) bool
	classify = func(n *node) bool {
		if n.record != nil {
			return matches(n.record, filter, terms)
		}
		for _, child := range n.children {
			if classify(child) {
				visible[n] = true
			}
		}
		return visible[n]
	}
	if filtering && !classify(root) {
		return nil
	}
	var rows []row
	var walk func(*node, int)
	walk = func(n *node, depth int) {
		if filtering {
			if n.record == nil && !visible[n] || n.record != nil && !matches(n.record, filter, terms) {
				return
			}
		}
		rows = append(rows, row{node: n, depth: depth})
		open := expanded[n.key]
		if len(terms) > 0 {
			open = !searchCollapsed[n.key]
		}
		if open && (n.record == nil || cleanupMode) {
			for _, child := range n.children {
				walk(child, depth+1)
			}
		}
	}
	walk(root, 0)
	return rows
}

func (m *model) canEncode(r *recording.Recording, redo bool) bool {
	if r.Source.Info == nil || !r.EncodeEligible(m.config.Danmaku) {
		return false
	}
	if redo {
		return r.Output.Verification == recording.Verified && r.Output.Info != nil
	}
	return !r.Output.Present()
}

func (m *model) canSelectFile(n *node) bool {
	if n.file == nil || n.file.Info == nil || n.file.Recent {
		return false
	}
	return n.file.Kind != cleanup.Output || n.record.Source.Info == nil ||
		!filesystem.SameVersion(n.record.Source.Info, n.file.Info)
}

func selectionMark(selected int, count int) string {
	switch {
	case count == 0:
		return "   "
	case selected == count:
		return "[x]"
	case selected == 0:
		return "[ ]"
	default:
		return "[-]"
	}
}

type selectionCount struct {
	selected, total int
}

func (m *model) choices(n *node, visit func(string)) {
	if n.record == nil {
		for _, child := range n.children {
			m.choices(child, visit)
		}
		return
	}
	if !m.cleanup {
		if m.canEncode(n.record, m.redoSelected[n.path]) {
			visit(n.path)
		}
		return
	}
	if n.file != nil {
		if m.canSelectFile(n) {
			visit(n.path)
		}
		return
	}
	for _, child := range n.children {
		m.choices(child, visit)
	}
}

// Compute directory checkbox states bottom-up so rendering each row does not
// repeatedly traverse all descendant recordings.
func (m *model) selectionMarks() map[*node]selectionCount {
	result := make(map[*node]selectionCount)
	var count func(*node) selectionCount
	count = func(n *node) selectionCount {
		var value selectionCount
		if n.record == nil || m.cleanup && n.file == nil {
			for _, child := range n.children {
				total := count(child)
				value.selected += total.selected
				value.total += total.total
			}
		} else {
			m.choices(n, func(path string) {
				value.total++
				if m.modeSelection()[path] {
					value.selected++
				}
			})
		}
		result[n] = value
		return value
	}
	if m.tree != nil {
		count(m.tree)
	}
	return result
}
