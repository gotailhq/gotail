package site

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash"
	"html/template"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"text/template/parse"
	"time"
)

// pageSet is a page's template, parsed together with every file it uses.
type pageSet struct {
	tmpl *template.Template
	// files holds the modification time of each file, zero for one that does not exist.
	files map[string]time.Time
	stamp string // changes with the content of the files
}

func (s *pageSet) render(data any) ([]byte, error) {
	var buf bytes.Buffer
	err := s.tmpl.Execute(&buf, data)
	return buf.Bytes(), err
}

func (h *Handler) isCurrent(s *pageSet) bool {
	for path, modified := range s.files {
		if !h.modTime(path).Equal(modified) {
			return false
		}
	}
	return true
}

// pageTemplate returns the parsed template of a page, and reads it again after an edit. A file
// can use any other by name, relative to itself, and extends one by using it at its top level:
//
//	{{define "title"}}{{.Title}}{{end}}{{template "layout.html" .}}
//
// Its blocks never reach other pages, because every page has its own copy of the files.
func (h *Handler) pageTemplate(path string) (*pageSet, error) {
	if set, ok := h.templates.Load(path); ok && h.isCurrent(set.(*pageSet)) {
		return set.(*pageSet), nil
	}
	set := template.New("").Funcs(h.Funcs).Funcs(template.FuncMap{shown: orNothing})
	if strings.HasPrefix(path, blockTemplates) {
		set.Option("missingkey=error") // {{.}} is a map there, which does not mind a wrong name
	}
	l := loader{h: h, set: set, paths: map[string]string{}, open: map[string]bool{}, files: map[string]time.Time{}, content: sha256.New()}
	name := filepath.Base(path)
	if err := l.load(name, path); err != nil {
		return nil, err
	}
	for _, t := range l.set.Templates() {
		if t.Tree != nil {
			printNothing(t.Tree.Root)
		}
	}
	parsed := &pageSet{tmpl: l.set.Lookup(name), files: l.files, stamp: fmt.Sprintf("%x", l.content.Sum(nil)[:8])}
	h.templates.Store(path, parsed)
	return parsed, nil
}

const shown = "_gotail_shown"

// printNothing lets {{.Subtitle}} print nothing, and not "<nil>", for an optional field that is empty.
func printNothing(node parse.Node) {
	branch := func(b *parse.BranchNode) { printNothing(b.List); printNothing(b.ElseList) }
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				printNothing(child)
			}
		}
	case *parse.IfNode:
		branch(&n.BranchNode)
	case *parse.RangeNode:
		branch(&n.BranchNode)
	case *parse.WithNode:
		branch(&n.BranchNode)
	case *parse.ActionNode:
		at := len(n.Pipe.Cmds)
		if last, ok := n.Pipe.Cmds[at-1].Args[0].(*parse.IdentifierNode); ok && (last.Ident == "html" || last.Ident == "urlquery") {
			at-- // html/template wants these to stay the last
		}
		if at > 0 && len(n.Pipe.Decl) == 0 {
			call := &parse.CommandNode{NodeType: parse.NodeCommand, Pos: n.Pos, Args: []parse.Node{parse.NewIdentifier(shown).SetPos(n.Pos)}}
			n.Pipe.Cmds = slices.Insert(n.Pipe.Cmds, at, call)
		}
	}
}

type nothing struct{}

func (nothing) String() string               { return "" }
func (nothing) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func orNothing(v any) any {
	if p := reflect.ValueOf(v); p.Kind() == reflect.Pointer && p.IsNil() {
		return nothing{}
	}
	return v
}

// loader collects the files of one pageSet.
type loader struct {
	h       *Handler
	set     *template.Template
	paths   map[string]string // template name -> its file
	open    map[string]bool   // the files whose own templates are being loaded
	files   map[string]time.Time
	content hash.Hash
}

// load parses the files that path uses, then path itself, so that its blocks win.
func (l *loader) load(name, path string) error {
	l.paths[name] = path
	l.open[name] = true
	defer delete(l.open, name)

	l.files[path] = l.h.modTime(path) // before reading, so that a later edit is noticed
	body, err := l.h.readFile(path)
	if err != nil {
		return err
	}
	fmt.Fprintln(l.content, path, len(body))
	l.content.Write(body)
	own, err := template.New(name).Funcs(l.h.Funcs).Parse(string(body))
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
		l.files[path] = l.h.modTime(path)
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

var defaultHandler atomic.Pointer[Handler]

func UseDefault(h *Handler) { defaultHandler.Store(h) }

// Render answers with a template, for a route of your own.
func Render(w http.ResponseWriter, r *http.Request, path string, data any) {
	h := defaultHandler.Load()
	if h == nil {
		http.Error(w, "gotail: app.Setup has to run first", http.StatusInternalServerError)
		return
	}
	tmpl, err := h.pageTemplate(path)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	body, err := tmpl.render(data)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	writePage(w, body, Everybody)
}
