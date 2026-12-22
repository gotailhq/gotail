package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
)

// pageRow is one row of the pages list.
type pageRow struct {
	ID                    uint   `json:"id"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	URL                   string `json:"url,omitempty"`
	Live                  bool   `json:"live"`
	HasUnpublishedChanges bool   `json:"has_unpublished_changes,omitempty"`
	NumChild              int    `json:"numchild"`
	// Path is the tree path ("root.home.kid"), set only in the flat listing.
	Path string `json:"path,omitempty"`
}

// apiPagesList lists one level of the page tree: the children of parent_id, or the top
// level. With flat=true it lists every page instead, narrowed by types and live_only.
// exclude leaves out pages with everything below them, for the move dialog.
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
		// NotIn rather than NoSubtree, because every page is below the abstract root. The
		// move dialog still gets it by id, to name the top level.
		if p.ID == 0 {
			if root, err := s.pages.EnsureAbstractRoot(ctx); err == nil {
				q.NotIn = append(q.NotIn, root.ID)
			}
		}
		// One type is filtered in SQL, several only after paging.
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

	urlBase := s.urlBase(ctx)

	// Pages being moved are left out, so that a picker cannot walk into one.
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

	crumbs := []crumb{{Label: "Pages", URL: "/pages"}}
	if section != nil {
		if ancestors, err := s.pages.GetAncestors(ctx, section); err == nil {
			for i := range ancestors {
				a := &ancestors[i]
				if page.IsRoot(a) {
					continue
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

// pathExcluded reports whether a page is in one of the given subtrees.
func pathExcluded(path string, subtrees []string) bool {
	for _, p := range subtrees {
		if path == p || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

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
		{Name: "parent", Label: "Parent page", Kind: "page", Value: "0", Required: true, AllowRoot: true},
		{Name: "content_type", Label: "Page type", Kind: "select", Options: typeOptions, Required: true},
		{Name: "title", Label: "Title", Kind: "text", Required: true},
		{Name: "slug", Label: "Slug", Kind: "text", HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true},
	}})
}

// apiPageNew creates a page. Parent 0 means the top level.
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
		pageSaveError(w, err, http.StatusBadRequest)
		return
	}
	if sess := currentSession(r); sess != nil {
		s.recordPageRevision(ctx, p, sess.UserID, "Created", pageStatus(base))
	}
	writeJSON(w, http.StatusCreated, H{"id": base.ID})
}

// apiPageGet returns one page and its edit form.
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
			"breadcrumbs":             s.pageBreadcrumbs(r.Context(), obj.GetBasePage()),
		},
		"fields": pageFormFields(obj),
	})
}

// apiPageUpdate saves a page from raw form values keyed by field name.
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
	// Only the missing ones are named, because the editor opens the tab of the first.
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
		pageSaveError(w, err, http.StatusBadRequest)
		return
	}
	if sess := currentSession(r); sess != nil {
		s.recordPageRevision(r.Context(), obj, sess.UserID, "Draft saved", pageStatus(b))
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
		pageSaveError(w, err, http.StatusInternalServerError)
		return
	}
	s.markLatestRevisionPublished(r.Context(), obj)
	writeJSON(w, http.StatusOK, H{"message": "Page published"})
}

// pageStatus names a page's state for its revision history.
func pageStatus(b *page.BasePage) string {
	switch {
	case b.Live && b.HasUnpublishedChanges:
		return "published + draft"
	case b.Live:
		return "published"
	default:
		return "draft"
	}
}

// pageSaveError reports why a page was not stored. A refused slug blames its field, and any
// other error answers with status.
func pageSaveError(w http.ResponseWriter, err error, status int) {
	switch {
	case errors.Is(err, page.ErrSlugTaken):
		apiFieldError(w, http.StatusConflict, "Another page here already uses this slug.", "slug")
	case errors.Is(err, page.ErrInvalidSlug):
		apiFieldError(w, http.StatusBadRequest, "A slug may have only lowercase letters, digits, hyphens and underscores.", "slug")
	default:
		apiError(w, status, err.Error())
	}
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

// apiPageDelete removes the page, its subtree and the redirects that point at them.
func (s *Server) apiPageDelete(w http.ResponseWriter, r *http.Request) {
	base, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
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

// subtreeIDs lists the ids of a page's descendants.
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
