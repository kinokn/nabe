package app

import (
	"nabe/internal/config"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

type totals struct {
	total, done                 int
	input, matchedInput, output int64
}

func (t *totals) add(f recording) {
	t.total++
	t.input += f.Size
	if f.Status == "done" {
		t.done++
		t.matchedInput += f.Size
		t.output += f.OutputSize
	}
}

type node struct {
	path     string
	file     *recording
	children []*node
	parent   *node
	stats    totals
	pending  []string
}

type row struct {
	node  *node
	depth int
}

func makeTree(directory string, files []recording) (*node, map[string]*node) {
	root := &node{path: directory}
	index := map[string]*node{directory: root}
	var folder func(string) *node
	folder = func(path string) *node {
		if found := index[path]; found != nil {
			return found
		}
		parent := folder(filepath.Dir(path))
		n := &node{path: path, parent: parent}
		parent.children = append(parent.children, n)
		index[path] = n
		return n
	}
	for i := range files {
		f := &files[i]
		if f.outputOnly {
			n := &node{path: f.Path, file: f, parent: root}
			index[f.Path] = n
			root.children = append(root.children, n)
			continue
		}
		if f.Path == directory || !config.Contains(directory, f.Path) {
			continue
		}
		parent := folder(filepath.Dir(f.Path))
		n := &node{path: f.Path, file: f, parent: parent}
		if f.selectable() {
			n.pending = []string{f.Path}
		}
		n.stats.add(*f)
		index[f.Path] = n
		parent.children = append(parent.children, n)
		for dir := parent; dir != nil; dir = dir.parent {
			dir.stats.add(*f)
			dir.pending = append(dir.pending, n.pending...)
		}
	}
	for _, dir := range index {
		sort.Slice(dir.children, func(i, j int) bool {
			a, b := dir.children[i], dir.children[j]
			if (a.file == nil) != (b.file == nil) {
				return a.file == nil
			}
			return a.path < b.path
		})
	}
	return root, index
}

func compactDate(value string) string {
	return strings.NewReplacer("-", "", "/", "", ".", "").Replace(value)
}

func matches(file *recording, filter int, terms []string) bool {
	done := file.Status == "done" || file.outputOnly
	if (filter == 1 && !done) || (filter == 2 && done) {
		return false
	}
	path := strings.ToLower(file.Path)
	for _, term := range terms {
		if strings.Contains(path, term) {
			continue
		}
		date := compactDate(term)
		if len(date) != 8 || strings.Trim(date, "0123456789") != "" || !strings.Contains(compactDate(path), date) {
			return false
		}
	}
	return true
}

func treeRows(root *node, expanded map[string]bool, filter int, query string) []row {
	if root == nil {
		return nil
	}
	terms := strings.Fields(strings.ToLower(query))
	visible := make(map[*node]bool)
	if filter != 0 || len(terms) != 0 {
		var classify func(*node) bool
		classify = func(n *node) bool {
			if n.file != nil {
				return matches(n.file, filter, terms)
			}
			found := false
			for _, child := range n.children {
				if classify(child) {
					found = true
				}
			}
			visible[n] = found
			return found
		}
		if !classify(root) {
			return nil
		}
	}
	var rows []row
	var walk func(*node, int)
	walk = func(n *node, depth int) {
		if n.file != nil {
			if matches(n.file, filter, terms) {
				rows = append(rows, row{n, depth})
			}
			return
		}
		if (filter != 0 || len(terms) != 0) && !visible[n] {
			return
		}
		rows = append(rows, row{n, depth})
		if expanded[n.path] {
			for _, child := range n.children {
				walk(child, depth+1)
			}
		}
	}
	walk(root, 0)
	return rows
}

func (n *node) publish(output string, bytes int64) {
	if n == nil || n.file == nil {
		return
	}
	wasDone, delta := n.file.Status == "done", bytes
	if wasDone {
		delta -= n.file.OutputSize
	}
	n.file.Status, n.file.Output, n.file.OutputSize = "done", output, bytes
	for parent := n; parent != nil; parent = parent.parent {
		if !wasDone {
			parent.stats.done++
			parent.stats.matchedInput += n.file.Size
		}
		parent.stats.output += delta
		if index := slices.Index(parent.pending, n.path); index >= 0 {
			parent.pending = slices.Delete(parent.pending, index, index+1)
		}
	}
}
