package site

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"html/template"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"text/template/parse"
	"time"
)

// pageSet is a page's template, parsed together with every file it uses.
type pageSet struct {
	tmpl *template.Template
	// files holds the modification time of each file, zero for one that does not exist.
	files map[string]time.Time
	// stamp changes when one of the files does.
	stamp string
}

func (s *pageSet) render(data any) ([]byte, error) {
	var buf bytes.Buffer
	err := s.tmpl.Execute(&buf, data)
	return buf.Bytes(), err
}

func (s *pageSet) isCurrent() bool {
	for path, modified := range s.files {
		if !modTime(path).Equal(modified) {
			return false
		}
	}
	return true
}

// modTime is zero when there is no file at path.
func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return time.Time{}
	}
	return info.ModTime()
}

// pageTemplate returns the parsed template of a page, and reads it again after an edit. A
// file can use any other by name, relative to itself. It extends one by invoking it at its
// own top level:
//
//	{{define "title"}}{{.Title}}{{end}}{{template "layout.html" .}}
//
// Every page has its own copy of the files it uses, so its blocks never reach other pages.
func (h *Handler) pageTemplate(path string) (*pageSet, error) {
	if set, ok := h.templates.Load(path); ok && set.(*pageSet).isCurrent() {
		return set.(*pageSet), nil
	}
	l := loader{set: template.New(""), paths: map[string]string{}, open: map[string]bool{}, files: map[string]time.Time{}}
	name := filepath.Base(path)
	if err := l.load(name, path); err != nil {
		return nil, err
	}
	sum := sha256.New()
	for _, file := range slices.Sorted(maps.Keys(l.files)) {
		fmt.Fprintln(sum, file, l.files[file].UnixNano())
	}
	set := &pageSet{tmpl: l.set.Lookup(name), files: l.files, stamp: fmt.Sprintf("%x", sum.Sum(nil)[:8])}
	h.templates.Store(path, set)
	return set, nil
}

// loader collects the files of one pageSet.
type loader struct {
	set *template.Template
	// paths maps each loaded template name to its file.
	paths map[string]string
	// open holds the files whose own templates are being loaded.
	open  map[string]bool
	files map[string]time.Time
}

// load parses the files that path uses, then path itself, so that its blocks win.
func (l *loader) load(name, path string) error {
	l.paths[name] = path
	l.open[name] = true
	defer delete(l.open, name)

	l.files[path] = modTime(path) // before reading, so that a later edit is noticed
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	own, err := template.New(name).Parse(string(body))
	if err != nil {
		return err
	}
	parent, partials := usedNames(own)
	for _, used := range append(partials, parent) {
		if used == "" {
			continue
		}
		if used == parent && l.open[used] {
			return fmt.Errorf("site: template %s extends itself", path)
		}
		file := l.find(filepath.Dir(path), used)
		if file == "" {
			continue // defined in another file, or else rendering reports it
		}
		if loaded, ok := l.paths[used]; !ok {
			if err := l.load(used, file); err != nil {
				return err
			}
		} else if loaded != file {
			return fmt.Errorf("site: %q names both %s and %s: rename one", used, loaded, file)
		}
	}
	_, err = l.set.New(name).Parse(string(body))
	return err
}

// find returns the file that name stands for: relative to dir, or as it is written.
func (l *loader) find(dir, name string) string {
	for _, path := range []string{filepath.Join(dir, name), filepath.Clean(name)} {
		l.files[path] = modTime(path)
		if !l.files[path].IsZero() {
			return path
		}
	}
	return ""
}

// usedNames returns the templates that a file uses and does not define. The parent is the
// first one invoked at its top level, outside any {{if}}, {{range}} or {{with}}.
func usedNames(file *template.Template) (parent string, partials []string) {
	defined := map[string]bool{}
	for _, t := range file.Templates() {
		defined[t.Name()] = t.Name() != file.Name()
	}
	used := map[string]bool{}
	var walk func(node parse.Node, top bool)
	lists := func(b *parse.BranchNode) {
		walk(b.List, false)
		if b.ElseList != nil {
			walk(b.ElseList, false)
		}
	}
	walk = func(node parse.Node, top bool) {
		switch n := node.(type) {
		case *parse.ListNode:
			for _, child := range n.Nodes {
				walk(child, top)
			}
		case *parse.IfNode:
			lists(&n.BranchNode)
		case *parse.RangeNode:
			lists(&n.BranchNode)
		case *parse.WithNode:
			lists(&n.BranchNode)
		case *parse.TemplateNode:
			if defined[n.Name] {
				return
			}
			if top && parent == "" {
				parent = n.Name
			}
			used[n.Name] = true
		}
	}
	for _, t := range file.Templates() {
		if t.Tree != nil {
			walk(t.Tree.Root, t.Name() == file.Name())
		}
	}
	delete(used, parent)
	return parent, slices.Sorted(maps.Keys(used))
}
