package site

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"html/template"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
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

// render shows data to the visitor of ctx.
func (s *pageSet) render(ctx context.Context, data any) (page []byte, err error) {
	defer func() {
		if v := recover(); v != nil { // Go's templates only catch those of the functions and methods that they call
			err = fmt.Errorf("template: %s: panic: %v\n%s", s.tmpl.Name(), v, debug.Stack())
		}
	}()
	about, ok := data.(reflect.Value)
	if !ok {
		about = reflect.ValueOf(data)
	}
	var buf bytes.Buffer
	if err := s.tmpl.Execute(&buf, &showing{ctx, about}); err != nil {
		return nil, asWritten{err}
	}
	return buf.Bytes(), nil
}

func (h *Handler) isCurrent(s *pageSet) bool {
	for path, modified := range s.files {
		if !h.isPacked(path) && !h.modTime(path).Equal(modified) {
			return false
		}
	}
	return true
}

// templateFile is a file for a page or for a block, which need not be the same, see empties.
type templateFile struct {
	path    string
	isBlock bool
}

func (h *Handler) pageTemplate(path string) (*pageSet, error) {
	return h.template(templateFile{path: path})
}

// template returns the parsed template of a page, and reads it again after an edit. A file
// can use any other by name, relative to itself, and extends one by using it at its top level:
//
//	{{define "title"}}{{.Title}}{{end}}{{template "layout.html" .}}
//
// Its blocks never reach other pages, because every page has its own copy of the files.
func (h *Handler) template(file templateFile) (*pageSet, error) {
	if set, ok := h.templates.Load(file); ok && h.isCurrent(set.(*pageSet)) {
		return set.(*pageSet), nil
	}
	path := file.path
	empty := empties{project: h.Funcs, isBlock: file.isBlock}
	set := template.New("").Funcs(h.Funcs).Funcs(empty.funcs()) // the first Funcs panics if one of the project is no function for templates
	l := loader{h: h, set: set, paths: map[string]string{}, texts: map[string]string{}, open: map[string]bool{}, files: map[string]time.Time{}, content: sha256.New()}
	name := filepath.Base(path)
	if err := l.load(name, path); err != nil {
		return nil, err
	}
	for _, t := range l.set.Templates() {
		if t.Tree != nil {
			empty.adapt(t.Tree, t.Tree.ParseName, l.texts[t.Tree.ParseName])
		}
	}
	parsed := &pageSet{tmpl: l.set.Lookup(name), files: l.files, stamp: fmt.Sprintf("%x", l.content.Sum(nil)[:8])}
	h.templates.Store(file, parsed)
	return parsed, nil
}

// loader collects the files of one pageSet.
type loader struct {
	h       *Handler
	set     *template.Template
	paths   map[string]string // template name -> its file
	texts   map[string]string // template name -> what is in it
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
	l.texts[name] = string(body)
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

// Render is gotail.Render.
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
	site, _ := h.Pages.SiteForHost(r.Context(), r.Host)
	visit := h.visit(r, site)
	body, err := tmpl.render(visit.In(context.Background()), data)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	writePage(w, http.StatusOK, body, visit.Audience())
}
