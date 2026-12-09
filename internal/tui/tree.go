package tui

import (
	"path/filepath"
	"sort"
	"strings"
)

type node struct {
	path     string
	name     string
	fileKey  string
	dir      *directoryScan
	children []*node
	parent   *node
	scanErr  error
}

type row struct {
	node  *node
	depth int
}

func makeTree(paths []string, directories map[string]*directoryScan) *node {
	root := &node{}
	names := make(map[string]int, len(paths))
	for _, path := range paths {
		names[directoryName(path)]++
	}
	for _, path := range paths {
		name := directoryName(path)
		if names[name] > 1 {
			name = path
		}
		child := &node{path: path, name: name, parent: root}
		if dir := directories[path]; dir != nil {
			child.scanErr = dir.err
			buildDirectoryTree(child, dir)
		}
		root.children = append(root.children, child)
	}
	return root
}

func directoryName(path string) string {
	if filepath.Dir(path) == path {
		return path
	}
	return filepath.Base(path)
}

func buildDirectoryTree(root *node, dir *directoryScan) {
	folders := map[string]*node{root.path: root}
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
	for _, path := range dir.folders {
		folder(path)
	}
	for _, f := range dir.files {
		parent := folder(filepath.Dir(f.Path))
		parent.children = append(parent.children, &node{path: f.Path, name: filepath.Base(f.Path), fileKey: f.RelativePath, dir: dir, parent: parent})
	}
	for _, dir := range folders {
		sort.Slice(dir.children, func(i, j int) bool {
			a, b := dir.children[i], dir.children[j]
			if (a.fileKey == "") != (b.fileKey == "") {
				return a.fileKey == ""
			}
			return a.name < b.name
		})
	}
}

func treeRows(root *node, expanded, searchCollapsed map[string]bool, query string) []row {
	terms := strings.Fields(strings.ToLower(query))
	var rows []row
	var visit func(*node, int)
	visit = func(n *node, depth int) {
		if n.fileKey != "" {
			path := strings.ToLower(n.path)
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
			if len(rows) == start+1 && n.scanErr == nil {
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
