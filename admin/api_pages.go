package admin

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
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
		q := page.PageQuery{
			ID:        p.ID,
			Search:    p.Query,
			Live:      r.URL.Query().Get("live_only") == "true",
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
		if types := r.URL.Query().Get("types"); types != "" {
			q.Types = strings.Split(types, ",")
		}
		pages, total, err := s.pages.PageList(ctx, q)
		if err != nil {
			s.fail(w, r, "listing pages", err)
			return
		}
		rows := make([]pageRow, 0, len(pages))
		for i := range pages {
			rows = append(rows, flatRow(&pages[i]))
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
		id := parseID(q)
		if id == 0 {
			apiError(w, http.StatusBadRequest, "invalid parent_id")
			return
		}
		var p page.BasePage
		if err := lookup.First(s.db.WithContext(ctx), &p, id); err != nil {
			apiError(w, http.StatusNotFound, "page not found")
			return
		}
		section = &p
	}

	// Pages being moved are left out, so that a picker cannot walk into one.
	var excluded []string
	if len(p.Exclude) > 0 {
		if err := s.db.WithContext(ctx).Model(&page.BasePage{}).
			Where("id IN ?", p.Exclude).Pluck("path", &excluded).Error; err != nil {
			s.fail(w, r, "listing pages", err)
			return
		}
	}

	var children []page.BasePage
	var err error
	if section != nil {
		children, err = s.pages.GetChildren(ctx, section)
	} else {
		var root page.BasePage
		if err = lookup.First(s.db.WithContext(ctx).Where("path = ?", page.RootPath), &root); err == nil {
			children, err = s.pages.GetChildren(ctx, &root)
		}
	}
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	if len(excluded) > 0 {
		kept := children[:0]
		for i := range children {
			for _, ex := range excluded {
				if page.Path(ex).IsAncestorOf(children[i].Path) {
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
		rows = append(rows, rowOf(&children[i]))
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

func rowOf(p *page.BasePage) pageRow {
	return pageRow{
		ID:                    p.ID,
		Title:                 p.Title,
		Type:                  p.ContentType,
		URL:                   p.GetURL(),
		Live:                  p.Live,
		HasUnpublishedChanges: p.HasUnpublishedChanges,
		NumChild:              p.NumChild,
	}
}

func flatRow(p *page.BasePage) pageRow {
	row := rowOf(p)
	row.Path = string(p.Path)
	return row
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
	if !readJSON(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Slug = strings.TrimSpace(in.Slug)
	parentID := parseID(in.Parent)
	if parentID == 0 && in.Parent != "0" || in.ContentType == "" || in.Title == "" || in.Slug == "" {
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
			s.fail(w, r, "reading the top level", err)
			return
		}
		parent = *root
	} else if err := lookup.First(s.db.WithContext(ctx), &parent, uint(parentID)); err != nil {
		apiError(w, http.StatusBadRequest, "Unknown parent page.")
		return
	}
	p, err := page.NewPageInstance(in.ContentType)
	if err != nil {
		apiError(w, http.StatusBadRequest, "Unknown page type.")
		return
	}
	base := p.GetBasePage()
	base.Title = in.Title
	base.Slug = in.Slug
	if err := s.pages.CreatePage(ctx, &parent, p); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "page", base.ID, base.Title)
	s.recordPageRevision(ctx, p, "Created", pageStatus(base))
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
	if !readJSON(w, r, &vals) {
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

	if err := bindForm(reflectValueOf(obj), vals, nil, false); err != nil {
		s.saveError(w, r, err)
		return
	}
	if err := s.pages.SavePage(r.Context(), obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.recordPageRevision(r.Context(), obj, "Draft saved", pageStatus(b))
	writeJSON(w, http.StatusOK, H{"message": "Draft saved"})
}

// apiPagePublish publishes the current draft as live.
func (s *Server) apiPagePublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.publish(r.Context(), obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Page published"})
}

// publish refuses a page that its own form would refuse, such as one just created.
func (s *Server) publish(ctx context.Context, obj page.PageInterface) error {
	if _, orphan := obj.(*page.OrphanPage); orphan {
		return refusal.New("The project no longer has the page type %s. This page can only be moved or deleted.", obj.ContentType())
	}
	vals := snapshotStrings(contentSnapshot(pageFormFields(obj)))
	if err := bindForm(reflect.New(reflectValueOf(obj).Type()), vals, nil, true); err != nil {
		return err
	}
	if err := s.pages.Publish(ctx, obj); err != nil {
		return err
	}
	s.markLatestRevisionPublished(ctx, obj)
	return nil
}

func (s *Server) unpublish(ctx context.Context, obj page.PageInterface) error {
	if err := s.pages.Unpublish(ctx, obj); err != nil {
		return err
	}
	s.recordPageRevision(ctx, obj, "Unpublished", "unpublished")
	return nil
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

// apiPageUnpublish takes the live page back to draft state.
func (s *Server) apiPageUnpublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.unpublish(r.Context(), obj); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Page unpublished"})
}

// apiPageDelete removes the page, its subtree and the redirects that point at them.
func (s *Server) apiPageDelete(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if _, err := deletePage(s, r.Context(), obj, nil); err != nil {
		s.saveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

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
