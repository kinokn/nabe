package tui

import (
	"path/filepath"
	"sort"
	"strings"

	"nabe/internal/fileindex"
)

type node struct {
	path     string
	file     *fileindex.File
	children []*node
	parent   *node
}

type row struct {
	node  *node
	depth int
}

func makeTree(directory string, files map[string]fileindex.File) *node {
	if directory == "" {
		return nil
	}
	root := &node{path: directory}
	folders := map[string]*node{directory: root}
	var folder func(string) *node
	folder = func(path string) *node {
		if n := folders[path]; n != nil {
			return n
		}
		parent := folder(filepath.Dir(path))
		n := &node{path: path, parent: parent}
		parent.children = append(parent.children, n)
		folders[path] = n
		return n
	}
	for _, f := range files {
		parent := folder(filepath.Dir(f.Path))
		parent.children = append(parent.children, &node{path: f.Path, file: &f, parent: parent})
	}
	for _, dir := range folders {
		sort.Slice(dir.children, func(i, j int) bool {
			a, b := dir.children[i], dir.children[j]
			if (a.file == nil) != (b.file == nil) {
				return a.file == nil
			}
			return filepath.Base(a.path) < filepath.Base(b.path)
		})
	}
	return root
}

func treeRows(root *node, expanded, searchCollapsed map[string]bool, query string) []row {
	terms := strings.Fields(strings.ToLower(query))
	var rows []row
	var visit func(*node, int)
	visit = func(n *node, depth int) {
		if n.file != nil {
			path := strings.ToLower(n.file.RelativePath)
			for _, term := range terms {
				if !strings.Contains(path, term) {
					return
				}
			}
			rows = append(rows, row{n, depth})
			return
		}
		start := len(rows)
		rows = append(rows, row{n, depth})
		searching := len(terms) > 0
		if searching || expanded[n.path] {
			for _, child := range n.children {
				visit(child, depth+1)
			}
		}
		if searching {
			if len(rows) == start+1 {
				rows = rows[:start]
			} else if searchCollapsed[n.path] {
				rows = rows[:start+1]
			}
		}
	}
	if root != nil {
		visit(root, 0)
	}
	return rows
}
