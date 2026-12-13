package tui

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/media"
	"nabe/internal/workspace"
)

type node struct {
	path              string // Row identity. Virtual rows contain NUL, invalid in a real path.
	name              string
	fileKey           string // Absolute path shared by the original row and references.
	group             bool
	dir               *directoryScan
	children          []*node
	parent            *node
	eligible, checked int
	matched           bool
}

type row struct {
	node  *node
	depth int
}

func (m *model) rebuildTree() {
	m.links = workspace.Associate(m.files, m.config.Links, m.config.Filename)
	m.tree = &node{}
	folders := make(map[string]*node)
	names := make(map[string]int)
	for _, root := range m.config.WorkingDirs {
		names[directoryName(root)]++
	}
	for _, root := range m.config.WorkingDirs {
		name := directoryName(root)
		if names[name] > 1 {
			name = root
		}
		n := &node{path: root, name: name, dir: m.directories[root], parent: m.tree}
		m.tree.children = append(m.tree.children, n)
		folders[root] = n
	}
	var folder func(string) *node
	folder = func(path string) *node {
		if n := folders[path]; n != nil {
			return n
		}
		parent := folder(filepath.Dir(path))
		n := &node{path: path, name: filepath.Base(path), parent: parent}
		parent.children = append(parent.children, n)
		folders[path] = n
		return n
	}
	for _, dir := range m.directories {
		for _, path := range dir.folders {
			folder(path)
		}
	}
	for anchor, paths := range m.groupFiles() {
		parent := folder(filepath.Dir(anchor))
		members := slices.Sorted(maps.Keys(paths))
		if len(members) > 1 {
			name := strings.TrimSuffix(filepath.Base(anchor), filepath.Ext(anchor))
			group := &node{path: anchor + "\x00group", name: name, group: true, parent: parent}
			parent.children = append(parent.children, group)
			if _, known := m.expanded[group.path]; !known {
				m.expanded[group.path] = true
			}
			parent = group

			// Keep the source and its XML ahead of numbered and remote outputs.
			rank := func(p string) int {
				switch {
				case p == anchor:
					return 0
				case filepath.Dir(p) != filepath.Dir(anchor):
					return 3
				case workspace.StemKey(p) == workspace.StemKey(anchor):
					return 1
				default:
					return 2
				}
			}
			slices.SortStableFunc(members, func(a, b string) int { return rank(a) - rank(b) })
		}
		for _, path := range members {
			id := path
			if filepath.Dir(path) != filepath.Dir(anchor) {
				id = parent.path + "\x00" + path
			}
			parent.children = append(parent.children, &node{path: id, name: filepath.Base(path), parent: parent, fileKey: path})
		}
	}
	for _, dir := range folders {
		slices.SortFunc(dir.children, func(a, b *node) int {
			ad, bd := a.fileKey == "" && !a.group, b.fileKey == "" && !b.group
			if ad != bd {
				if ad {
					return -1
				}
				return 1
			}
			if a.name != b.name {
				return strings.Compare(a.name, b.name)
			}
			return strings.Compare(a.path, b.path)
		})
	}
	m.applyFilter()
}

func directoryName(path string) string {
	if filepath.Dir(path) == path {
		return path
	}
	return filepath.Base(path)
}

// Group only within each physical directory. Follow one local owner per file,
// never joining two source groups through an ambiguous output or a reference.
func (m *model) groupFiles() map[string]map[string]bool {
	paths := slices.Sorted(maps.Keys(m.files))
	local := make(map[string]string)
	stems := make(map[string]string)
	for _, path := range paths {
		if _, manual := m.config.Links[path]; manual {
			continue
		}
		key := workspace.StemKey(path)
		if stems[key] == "" || media.KindOf(stems[key]) == media.XML {
			stems[key] = path
		}
	}
	for _, path := range paths {
		sources := m.links.Inputs[path]
		// Automatic XML stays with its own stem even if one of several
		// same-name videos has been assigned to a different group.
		if _, manual := m.config.Links[path]; manual && media.KindOf(path) == media.XML {
			sources = m.links.Videos[path]
		}
		for _, src := range sources {
			if filepath.Dir(src) != filepath.Dir(path) {
				continue
			}
			if prev := local[path]; prev != "" && workspace.StemKey(prev) != workspace.StemKey(src) {
				delete(local, path)
				break
			}
			local[path] = src
		}
		if _, manual := m.config.Links[path]; !manual && local[path] == "" {
			local[path] = stems[workspace.StemKey(path)]
		}
	}
	anchors := make(map[string]string)
	groups := make(map[string]map[string]bool)
	for _, path := range paths {
		// Mark the chain as we walk it so even a circular template terminates.
		var chain []string
		anchor := path
		for anchors[anchor] == "" {
			anchors[anchor] = anchor
			chain = append(chain, anchor)
			next := local[anchor]
			if next == "" || next == anchor {
				break
			}
			anchor = next
		}
		anchor = anchors[anchor]
		for _, p := range chain {
			anchors[p] = anchor
		}
		if groups[anchor] == nil {
			groups[anchor] = make(map[string]bool)
		}
		groups[anchor][path] = true
	}
	for _, path := range paths {
		for _, targets := range [][]string{m.links.Outputs[path], m.links.XML[path]} {
			for _, target := range targets {
				if filepath.Dir(path) != filepath.Dir(target) {
					groups[anchors[path]][target] = true
				}
			}
		}
	}
	return groups
}

func (m *model) applyFilter() {
	filter, err := m.config.Filter.Compile()
	if err != nil {
		m.status = err.Error()
		return
	}
	m.filter = filter
	m.matches = make(map[string]workspace.MatchStatus, len(m.files))
	for path, f := range m.files {
		m.matches[path] = filter.Match(f, m.links).Status
	}
	for path, stamp := range m.selected {
		f := m.files[path]
		if stamp != f.Stamp || m.matches[path] != workspace.Matched || !f.Confirmed && m.scans[f.Directory] == nil {
			delete(m.selected, path)
		}
	}
	m.refreshRows()
}

func (n *node) summarize(m *model) {
	n.eligible, n.checked, n.matched = 0, 0, false
	if path := n.fileKey; path != "" {
		f := m.files[path]
		n.matched = m.matches[path] == workspace.Matched
		if n.matched && f.Confirmed && f.Stamp.Identity != "" {
			n.eligible = 1
			if _, ok := m.selected[path]; ok {
				n.checked = 1
			}
		}
		return
	}
	// Repeated references cannot change the empty/partial/full predicate.
	// All numerical totals are computed over real files only.
	for _, child := range n.children {
		child.summarize(m)
		n.eligible += child.eligible
		n.checked += child.checked
		n.matched = n.matched || child.matched
	}
}

func (m *model) toggleSelection() {
	n := m.current()
	if n == nil || n.eligible == 0 {
		return
	}
	selectAll := n.checked != n.eligible
	var visit func(*node)
	visit = func(child *node) {
		if child.eligible == 0 {
			return
		}
		if path := child.fileKey; path != "" {
			if selectAll {
				m.selected[path] = m.files[path].Stamp
			} else {
				delete(m.selected, path)
			}
		}
		for _, c := range child.children {
			visit(c)
		}
	}
	visit(n)
	m.tree.summarize(m)
}

func (m *model) treeRows() []row {
	terms := strings.Fields(strings.ToLower(m.query()))
	var rows []row
	var visit func(*node, int)
	visit = func(n *node, depth int) {
		if (n.fileKey != "" || n.group) && !m.showAll && !n.matched {
			return
		}
		if n.fileKey != "" {
			if len(terms) > 0 {
				path := strings.ToLower(n.fileKey)
				for _, term := range terms {
					if !strings.Contains(path, term) {
						return
					}
				}
			}
			rows = append(rows, row{n, depth})
			return
		}
		start := len(rows)
		rows = append(rows, row{n, depth})
		if len(terms) > 0 || m.expanded[n.path] {
			for _, child := range n.children {
				visit(child, depth+1)
			}
		}
		if len(terms) > 0 {
			if len(rows) == start+1 && (n.dir == nil || n.dir.err == nil) {
				rows = rows[:start]
			} else if m.searchCollapsed[n.path] {
				rows = rows[:start+1]
			}
		}
	}
	if m.tree != nil {
		m.tree.summarize(m)
		visit(m.tree, 0)
	}
	return rows
}
