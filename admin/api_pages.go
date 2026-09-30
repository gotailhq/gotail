package admin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
)

// pageRow is one row of the pages list: a page at the current level.
type pageRow struct {
	ID                    uint   `json:"id"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	URL                   string `json:"url,omitempty"`
	Live                  bool   `json:"live"`
	HasUnpublishedChanges bool   `json:"has_unpublished_changes,omitempty"`
	NumChild              int    `json:"numchild"`
	// Path is the materialized tree path ("root.home.kid"). The flat listing
	// carries it so a caller can tell what sits below a page — the move dialog
	// leaves a page's own subtree out of its destinations.
	Path string `json:"path,omitempty"`
}

// apiPagesList lists one level of the page tree: without parent_id the
// children of the (hidden) abstract root; with
// parent_id=ID that page's direct children. Rows with their own children get
// numchild > 0 so the SPA can offer a drill-down link.
//
// With flat=true it instead returns every page in the tree as simple rows
// (id, title, url, path), which is what chooser pickers need. A constrained
// chooser narrows that here rather than in the browser: types=shop.ProductPage,news.NewsPage
// keeps only those content types, live_only=true keeps only published pages, and
// exclude=<ids> leaves out those pages with everything below them — which is what
// a move destination picker asks for, since a page may not go under itself, under
// anything inside it, or under another page that is moving with it. The abstract
// root is never in a flat listing.
func (s *Server) apiPagesList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := parseListPaging(r)

	if r.URL.Query().Get("flat") == "true" {
		wanted := listFilter(r.URL.Query().Get("types"))
		liveOnly := r.URL.Query().Get("live_only") == "true"
		urlBase := s.urlBase(ctx)
		q := page.PageQuery{
			ID:        p.ID,
			Search:    p.Query,
			Live:      liveOnly,
			NoSubtree: p.Exclude,
			Limit:     p.PerPage,
			Offset:    (p.Page - 1) * p.PerPage,
		}
		// The abstract root holds the sites rather than being a page anyone can
		// open, so a flat listing does not offer it. It is left out on its own, not
		// with its subtree: its path is the prefix of the whole tree. A caller that
		// asks for it by id still gets it, which is how the move dialog names the
		// top level.
		if p.ID == 0 {
			if root, err := s.pages.EnsureAbstractRoot(ctx); err == nil {
				q.NotIn = append(q.NotIn, root.ID)
			}
		}
		// A type filter narrows in SQL when it names one type; several types are
		// rare and cheap to check after the fact.
		if len(wanted) == 1 {
			for t := range wanted {
				q.Type = t
			}
		}
		pages, total, err := s.pages.PageList(ctx, q)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "listing pages: "+err.Error())
			return
		}
		rows := make([]pageRow, 0, len(pages))
		for i := range pages {
			pg := &pages[i]
			if !matchesFilter(wanted, pg.ContentType) {
				continue
			}
			rows = append(rows, flatRow(pg, urlBase))
		}
		writeJSON(w, http.StatusOK, H{
			"rows":     rows,
			"total":    total,
			"page":     p.Page,
			"per_page": effectivePerPage(p, total),
		})
		return
	}

	var section *page.BasePage
	if q := r.URL.Query().Get("parent_id"); q != "" {
		id, err := strconv.ParseUint(q, 10, 64)
		if err != nil || id == 0 {
			apiError(w, http.StatusBadRequest, "invalid parent_id")
			return
		}
		var p page.BasePage
		if err := s.db.WithContext(ctx).First(&p, id).Error; err != nil {
			apiError(w, http.StatusNotFound, "page not found")
			return
		}
		section = &p
	}

	// Public URLs are relative to the default site's root page; fall back to
	// the tree root when no site exists.
	urlBase := s.urlBase(ctx)

	// Pages being moved are left out of the level, with everything below them, so
	// a picker browsing for a destination cannot walk into one.
	var excluded []string
	if len(p.Exclude) > 0 {
		if err := s.db.WithContext(ctx).Model(&page.BasePage{}).
			Where("id IN ?", p.Exclude).Pluck("path", &excluded).Error; err != nil {
			apiError(w, http.StatusInternalServerError, "listing pages: "+err.Error())
			return
		}
	}

	var children []page.BasePage
	var err error
	if section != nil {
		children, err = s.pages.GetChildren(ctx, section)
	} else {
		var root page.BasePage
		if err = s.db.WithContext(ctx).Where("path = ?", page.RootPath).First(&root).Error; err == nil {
			children, err = s.pages.GetChildren(ctx, &root)
		}
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing pages: "+err.Error())
		return
	}
	if len(excluded) > 0 {
		kept := children[:0]
		for i := range children {
			for _, ex := range excluded {
				if page.Ltree(ex).IsAncestorOf(children[i].Path) {
					goto next
				}
			}
			kept = append(kept, children[i])
		next:
		}
		children = kept
	}

	rows := make([]pageRow, 0, len(children))
	for i := range children {
		p := &children[i]
		rows = append(rows, pageRow{
			ID:                    p.ID,
			Title:                 p.Title,
			Type:                  p.ContentType,
			URL:                   page.RelativeURL(urlBase, p.Path),
			Live:                  p.Live,
			HasUnpublishedChanges: p.HasUnpublishedChanges,
			NumChild:              p.NumChild,
		})
	}

	// The way back up: the page tree, then each section on the way down to the one
	// being browsed. All of them are links — the level you are on is where you
	// came from, so its crumb is clickable rather than a second "you are here".
	// The ancestors are the browsed page's path segments, so they come from one
	// query rather than one per level.
	crumbs := []crumb{{Label: "Pages", URL: "/pages"}}
	if section != nil {
		if ancestors, err := s.pages.GetAncestors(ctx, section); err == nil {
			for i := range ancestors {
				a := &ancestors[i]
				if page.IsRoot(a) {
					continue // segs[0] is the hidden abstract root
				}
				crumbs = append(crumbs, crumb{
					Label: a.Title,
					URL:   "/pages?section=" + strconv.FormatUint(uint64(a.ID), 10),
				})
			}
		}
		crumbs = append(crumbs, crumb{Label: section.Title})
	}
	if n := len(crumbs); n > 0 {
		crumbs[n-1].Last = true
	}

	writeJSON(w, http.StatusOK, H{"rows": rows, "crumbs": crumbs})
}

// flatRow is one page as a flat listing's row: the id, title and type, where its
// public URL lands, whether it is live, and the tree path the picker needs to
// tell what sits below it.
func flatRow(p *page.BasePage, urlBase page.Ltree) pageRow {
	return pageRow{
		ID:    p.ID,
		Title: p.Title,
		Type:  p.ContentType,
		URL:   page.RelativeURL(urlBase, p.Path),
		Live:  p.Live,
		Path:  string(p.Path),
	}
}

// pathExcluded reports whether a page sits inside one of the given subtrees. A
// subtree is its own path plus every path that starts with it and a dot.
func pathExcluded(path string, subtrees []string) bool {
	for _, p := range subtrees {
		if path == p || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

// apiPageNewForm returns the create form: parent picker, page-type select, title
// and slug. The parent is a page chooser rather than a select of every page —
// a tree of any size stays usable, and the form does not carry the tree.
func (s *Server) apiPageNewForm(w http.ResponseWriter, r *http.Request) {
	types := creatablePageTypes()
	typeOptions := make([]Option, 0, len(types))
	for _, t := range types {
		typeOptions = append(typeOptions, Option{Value: t, Label: t})
	}
	if len(typeOptions) > 0 {
		typeOptions[0].Selected = true
	}
	writeJSON(w, http.StatusOK, H{"fields": []FieldView{
		// A new page starts at the top level, which is where the + on a page row
		// overrides it: allow_root is what makes the top level an answer at all.
		{Name: "parent", Label: "Parent page", Kind: "page", Value: "0", Required: true, AllowRoot: true},
		{Name: "content_type", Label: "Page type", Kind: "select", Options: typeOptions, Required: true},
		{Name: "title", Label: "Title", Kind: "text", Required: true},
		{Name: "slug", Label: "Slug", Kind: "text", HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true},
	}})
}

// apiPageNew creates a page under the given parent with the given type. A parent
// of 0 is the top level, which is the page that holds the sites rather than a
// page anyone opens.
func (s *Server) apiPageNew(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Parent      string `json:"parent"`
		ContentType string `json:"content_type"`
		Title       string `json:"title"`
		Slug        string `json:"slug"`
	}
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Slug = strings.TrimSpace(in.Slug)
	parentID, err := strconv.Atoi(in.Parent)
	if err != nil || in.ContentType == "" || in.Title == "" || in.Slug == "" {
		apiError(w, http.StatusBadRequest, "Parent, page type, title and slug are required.")
		return
	}
	if in.ContentType == page.RootPageContentType {
		apiError(w, http.StatusBadRequest, "The root page type cannot be created.")
		return
	}
	ctx := r.Context()
	var parent page.BasePage
	if parentID == 0 {
		root, err := s.pages.EnsureAbstractRoot(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "reading the top level: "+err.Error())
			return
		}
		parent = *root
	} else if err := s.db.WithContext(ctx).First(&parent, uint(parentID)).Error; err != nil {
		apiError(w, http.StatusBadRequest, "Unknown parent page.")
		return
	}
	p, err := page.NewPageInstance(in.ContentType)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	base := p.GetBasePage()
	base.Title = in.Title
	base.Slug = in.Slug
	if err := s.pages.CreatePage(ctx, &parent, p); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if sess := currentSession(r); sess != nil {
		status := "draft"
		if p.GetBasePage().Live {
			status = "published"
		}
		s.recordPageRevision(ctx, p, sess.UserID, "Created", status)
	}
	writeJSON(w, http.StatusCreated, H{"id": base.ID})
}

// apiPageGet returns the edit view: page metadata (breadcrumbs, live state)
// and the full field list with current values.
func (s *Server) apiPageGet(w http.ResponseWriter, r *http.Request) {
	base, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, H{
		"page": H{
			"id":                      base.ID,
			"path":                    string(base.Path),
			"type":                    base.ContentType,
			"live":                    base.Live,
			"has_unpublished_changes": base.HasUnpublishedChanges,
			"breadcrumbs":             s.pageBreadcrumbs(r.Context(), base),
		},
		"fields": pageFormFields(obj),
	})
}

// apiPageUpdate saves the draft: title/slug/SEO plus the content-type
// specific fields, submitted as raw form values keyed by field name.
func (s *Server) apiPageUpdate(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	b := obj.GetBasePage()
	applyBaseFields(b, vals)
	// The form marks both required; say so rather than storing a page with no
	// address. Creating a page enforces the same pair (see apiPageNew). Only the
	// fields that are actually missing are blamed: the editor opens the tab of
	// the first one, and blaming both would send an editor who emptied the slug
	// to the title instead.
	var missing []string
	if b.Title == "" {
		missing = append(missing, "title")
	}
	if b.Slug == "" {
		missing = append(missing, "slug")
	}
	if len(missing) > 0 {
		apiFieldError(w, http.StatusBadRequest, "Title and slug are required.", missing...)
		return
	}

	// Content-type-specific fields, applied to the same object that SavePage
	// persists (the embedded BasePage above is its live copy).
	v := reflectValueOf(obj)
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		form := vals[name]
		if isRequiredField(f) && form == "" {
			apiFieldError(w, http.StatusBadRequest, fmt.Sprintf("field %s is required", f.Name), name)
			return
		}
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		var min, max *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, _ = numberParams(f)
		}
		if err := setFieldValue(fv, kind, form, min, max); err != nil {
			apiFieldError(w, http.StatusBadRequest, fmt.Sprintf("Field %s: %v", f.Name, err), name)
			return
		}
	}

	if err := s.pages.SavePage(r.Context(), obj); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if sess := currentSession(r); sess != nil {
		status := "draft"
		if obj.GetBasePage().Live {
			// Saving on top of a live page: the page was published when this
			// revision was made.
			status = "published + draft"
		}
		s.recordPageRevision(r.Context(), obj, sess.UserID, "Draft saved", status)
	}
	writeJSON(w, http.StatusOK, H{"message": "Draft saved"})
}

// apiPagePublish publishes the current draft as live.
func (s *Server) apiPagePublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.pages.Publish(r.Context(), obj); err != nil {
		apiError(w, http.StatusInternalServerError, "publish: "+err.Error())
		return
	}
	s.markLatestRevisionPublished(r.Context(), obj)
	writeJSON(w, http.StatusOK, H{"message": "Page published"})
}

// apiPageUnpublish takes the live page back to draft state.
func (s *Server) apiPageUnpublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.pages.Unpublish(r.Context(), obj); err != nil {
		apiError(w, http.StatusInternalServerError, "unpublish: "+err.Error())
		return
	}
	if sess := currentSession(r); sess != nil {
		s.recordPageRevision(r.Context(), obj, sess.UserID, "Unpublished", "unpublished")
	}
	writeJSON(w, http.StatusOK, H{"message": "Page unpublished"})
}

// apiPageDelete removes the page and its subtree.
//
// Redirects that point at the page go with it: a redirect promises a
// destination, and one whose destination no longer exists is worse than no
// redirect at all — a visitor lands on a 404 they were told would not happen.
func (s *Server) apiPageDelete(w http.ResponseWriter, r *http.Request) {
	base, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	// Every page in the subtree, so a redirect pointing at a child is caught
	// too: the child's path is part of the page being deleted.
	if s.redirects != nil {
		ids := append([]uint{base.ID}, s.subtreeIDs(r.Context(), obj)...)
		for _, id := range ids {
			if _, err := s.redirects.DeleteByPage(r.Context(), id); err != nil {
				s.logf("redirects: cleaning up after page %d: %v", id, err)
			}
		}
	}
	if err := s.pages.DeletePage(r.Context(), base, true); err != nil {
		apiError(w, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// subtreeIDs lists the ids of a page's descendants, for the cleanup above.
func (s *Server) subtreeIDs(ctx context.Context, obj page.PageInterface) []uint {
	descendants, err := s.pages.GetDescendants(ctx, obj.GetBasePage())
	if err != nil {
		return nil
	}
	ids := make([]uint, 0, len(descendants))
	for i := range descendants {
		ids = append(ids, descendants[i].ID)
	}
	return ids
}
