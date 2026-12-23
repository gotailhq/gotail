package admin

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
)

type pageRow struct {
	ID                    uint   `json:"id"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	TypeLabel             string `json:"type_label"`
	URL                   string `json:"url,omitempty"`
	Live                  bool   `json:"live"`
	HasUnpublishedChanges bool   `json:"has_unpublished_changes,omitempty"`
	NumChild              int    `json:"numchild"`
	TakesPages            bool   `json:"takes_pages"` // some type may be placed below it
	// Location names the pages above it, set only in the flat listing.
	Location string `json:"location,omitempty"`
}

// apiPagesList lists one level of the page tree: the children of parent_id, or the top
// level. With flat=true it lists every page instead, narrowed by types and live_only.
// exclude leaves out pages with everything below them, for the move dialog.
func (s *Server) apiPagesList(w http.ResponseWriter, r *http.Request) {
	ctx, params := r.Context(), r.URL.Query()
	p := parseListPaging(r)
	root, err := s.pages.EnsureAbstractRoot(ctx)
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	q := page.PageQuery{Search: p.Query, NoSubtree: p.Exclude, Limit: p.PerPage, Offset: (p.Page - 1) * p.PerPage}
	flat, section := params.Get("flat") == "true", root
	if flat {
		q.ID, q.Live = p.ID, params.Get("live_only") == "true"
		// The move dialog asks for the hidden root by id, to name the top level.
		if p.ID == 0 {
			q.NotIn = []uint{root.ID}
		}
		if types := params.Get("types"); types != "" {
			q.Types = strings.Split(types, ",")
		}
	} else {
		if parent := params.Get("parent_id"); parent != "" {
			id := parseID(parent)
			if id == 0 {
				apiError(w, http.StatusBadRequest, "invalid parent_id")
				return
			}
			if section, err = s.pages.GetPage(ctx, id); err != nil {
				s.loadError(w, r, err, "page")
				return
			}
		}
		q.ChildrenOf = section.Path
	}
	pages, total, err := s.pages.PageList(ctx, q)
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	rows := make([]pageRow, len(pages))
	for i := range pages {
		rows[i] = rowOf(&pages[i])
	}
	out := H{"rows": rows, "total": total, "page": p.Page, "per_page": effectivePerPage(p, total)}
	if flat {
		err = s.addLocations(ctx, pages, rows)
	} else {
		out["takes_pages"] = len(page.ChildTypes(section.ContentType)) > 0
		out["crumbs"], err = s.sectionCrumbs(ctx, section)
	}
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addLocations(ctx context.Context, pages []page.BasePage, rows []pageRow) error {
	var above []string
	for _, p := range pages {
		segments := p.Path.Segments()
		for depth := 2; depth < len(segments); depth++ {
			above = append(above, strings.Join(segments[:depth], "."))
		}
	}
	titles := map[string]string{}
	slices.Sort(above)
	for some := range slices.Chunk(slices.Compact(above), 1000) {
		var found []page.BasePage
		if err := s.db.WithContext(ctx).Select("path", "title").Where("path IN ?", some).Find(&found).Error; err != nil {
			return err
		}
		for _, p := range found {
			titles[string(p.Path)] = p.Title
		}
	}
	for i, p := range pages {
		segments, names := p.Path.Segments(), []string(nil)
		for depth := 2; depth < len(segments); depth++ {
			names = append(names, titles[strings.Join(segments[:depth], ".")])
		}
		rows[i].Location = strings.Join(names, " › ")
	}
	return nil
}

func (s *Server) sectionCrumbs(ctx context.Context, section *page.BasePage) ([]crumb, error) {
	crumbs := []crumb{{Label: "Pages", URL: "/pages"}}
	if page.IsRoot(section) {
		return crumbs, nil
	}
	ancestors, err := s.pages.GetAncestors(ctx, section)
	for _, a := range ancestors {
		if !page.IsRoot(&a) {
			crumbs = append(crumbs, crumb{Label: a.Title, URL: "/pages?section=" + strconv.FormatUint(uint64(a.ID), 10)})
		}
	}
	return append(crumbs, crumb{Label: section.Title}), err
}

func rowOf(p *page.BasePage) pageRow {
	return pageRow{
		ID:                    p.ID,
		Title:                 p.Title,
		Type:                  p.ContentType,
		TypeLabel:             page.TypeLabel(p.ContentType),
		URL:                   p.GetURL(),
		Live:                  p.Live,
		HasUnpublishedChanges: p.HasUnpublishedChanges,
		NumChild:              p.NumChild,
		TakesPages:            len(page.ChildTypes(p.ContentType)) > 0,
	}
}

// apiPageNewForm offers the types that fit under ?parent=, or at the top level.
func (s *Server) apiPageNewForm(w http.ResponseWriter, r *http.Request) {
	parent, parentType := parseID(r.URL.Query().Get("parent")), page.RootPageContentType
	if parent != 0 {
		p, err := s.pages.GetPage(r.Context(), parent)
		if err != nil {
			s.loadError(w, r, err, "parent page")
			return
		}
		parentType = p.ContentType
	}
	types := []Option{}
	for i, t := range page.ChildTypes(parentType) {
		types = append(types, Option{Value: t, Label: page.TypeLabel(t), Selected: i == 0})
	}
	writeJSON(w, http.StatusOK, H{"fields": []FieldView{
		{Name: "parent", Label: "Parent page", Kind: "page", Value: strconv.FormatUint(uint64(parent), 10), Required: true, AllowRoot: true},
		{Name: "content_type", Label: "Page type", Kind: "select", Options: types, Required: true},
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
			"type_label":              page.TypeLabel(base.ContentType),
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
