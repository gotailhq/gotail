package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
)

// apiPageNewForm offers the types that fit under ?parent=, where 0 is the top level.
// Without a parent the page goes below the home page of the default site.
func (s *Server) apiPageNewForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := parseID(r.URL.Query().Get("parent"))
	if !r.URL.Query().Has("parent") {
		if site, err := s.Pages.FindDefaultSite(ctx); err == nil {
			id = site.RootPageID
		} else if !errors.Is(err, page.ErrNoSite) {
			s.fail(w, r, "reading the default site", err)
			return
		}
	}
	parent := &page.BasePage{ContentType: page.RootPageContentType, Path: page.RootPath}
	if id != 0 {
		var err error
		if parent, err = s.Pages.GetPage(ctx, id); err != nil {
			s.loadError(w, r, err, "parent page")
			return
		}
	}
	crumbs, err := s.pageCrumbs(ctx, parent)
	if err != nil {
		s.fail(w, r, "reading the pages above", err)
		return
	}
	types := []Option{}
	for i, t := range page.ChildTypes(parent.ContentType) {
		types = append(types, Option{Value: t, Label: page.TypeLabel(t), Selected: i == 0})
	}
	writeJSON(w, http.StatusOK, H{
		"crumbs":     crumbs,
		"parent_url": parent.URL(),
		"fields": []FieldView{
			{Name: "parent", Label: "Parent page", Kind: "page", Value: fmt.Sprint(id), Required: true, IsParent: true},
			{Name: "content_type", Label: "Page type", Kind: "select", Options: types, Required: true},
			{Name: "title", Label: "Title", Kind: "text", Required: true},
			{Name: "slug", Label: "Slug", Kind: "text", HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true},
		},
	})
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
		root, err := s.Pages.EnsureAbstractRoot(ctx)
		if err != nil {
			s.fail(w, r, "reading the top level", err)
			return
		}
		parent = *root
	} else if err := lookup.First(s.DB.WithContext(ctx), &parent, parentID); err != nil {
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
	if err := s.Pages.CreatePage(ctx, &parent, p); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "page", base.ID, base.Title)
	s.recordPageRevision(ctx, base.ID, "Created")
	writeJSON(w, http.StatusCreated, H{"id": base.ID})
}

func (s *Server) apiPageGet(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	draft := obj.GetBasePage()
	crumbs, err := s.pageCrumbs(r.Context(), draft)
	if err != nil {
		s.fail(w, r, "reading the pages above", err)
		return
	}
	review, err := s.openReview(r.Context(), draft.ID)
	if err != nil {
		s.fail(w, r, "reading the review", err)
		return
	}
	fields := pageFormFields(obj)
	changed, err := s.lastChangeOf(r.Context(), draft.ContentType, draft.ID, fields)
	if err != nil {
		s.fail(w, r, "reading the last change", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"page": rowOf(draft), "crumbs": crumbs, "fields": fields, "version": versionOf(fields),
		"changed": changed, "review": review, "preview": s.previewLink(obj, "") != "", "published": draft.LastPublishedAt})
}

// apiPageUpdate saves raw form values keyed by field name, and answers what has become of them.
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
	slug := b.Slug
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

	err := setFields(obj, vals, nil) // a draft may be unfinished: publishing asks for what is missing
	if err == nil {
		err = s.mayRename(r, b, slug)
	}
	if err == nil {
		err = s.savePage(r.Context(), obj, asSeen(r))
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	s.recordPageRevision(r.Context(), b.ID, "Draft saved")
	s.apiPageGet(w, r)
}

func (s *Server) apiPagePublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.publish(r.Context(), obj, asSeen(r)); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Page published"})
}

// checkPublishable refuses a page that its own form would refuse, such as one just created.
func checkPublishable(obj page.PageInterface) error {
	if _, orphan := obj.(*page.OrphanPage); orphan {
		return page.ErrUnknownType
	}
	vals := snapshotStrings(contentSnapshot(pageFormFields(obj)))
	return bindForm(reflect.New(reflect.TypeOf(obj).Elem()).Interface(), vals, nil, true)
}

func (s *Server) publish(ctx context.Context, obj page.PageInterface, when ...page.Condition) error {
	if err := checkPublishable(obj); err != nil {
		return err
	}
	if err := s.Pages.PublishBy(ctx, obj, accountID(ctx), when...); err != nil {
		return err
	}
	s.markLatestRevisionPublished(ctx, obj)
	return nil
}

func (s *Server) unpublish(ctx context.Context, obj page.PageInterface) error {
	if err := s.Pages.Unpublish(ctx, obj); err != nil {
		return err
	}
	s.recordPageRevision(ctx, obj.GetBasePage().ID, "Unpublished")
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
	err := s.mayTouchLive(r, "delete", obj.GetBasePage())
	if err == nil {
		err = s.deletePage(r.Context(), obj)
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePage(ctx context.Context, p page.PageInterface) error {
	base := p.GetBasePage()
	ids := []uint{base.ID}
	below, _ := s.Pages.GetDescendants(ctx, base)
	for _, child := range below {
		ids = append(ids, child.ID)
	}
	if err := s.Pages.DeletePage(ctx, base, true); err != nil {
		return err
	}
	if s.Redirects != nil {
		if _, err := s.Redirects.DeleteByPage(ctx, ids...); err != nil {
			s.logf("redirects: cleaning up after page %d: %v", base.ID, err)
		}
	}
	return nil
}

// loadPage loads the page in the route and its concrete type, or answers with an error.
func (s *Server) loadPage(w http.ResponseWriter, r *http.Request) (*page.BasePage, page.PageInterface, bool) {
	id, ok := routeID(w, r, "page")
	if !ok {
		return nil, nil, false
	}
	base, obj, err := s.findPage(r.Context(), id)
	if err != nil {
		s.loadError(w, r, err, "page")
		return nil, nil, false
	}
	auditObject(r, "page", id, base.Title)
	return base, obj, true
}

// findPage loads one page and its concrete type. The hidden root is refused.
func (s *Server) findPage(ctx context.Context, id uint) (*page.BasePage, page.PageInterface, error) {
	var base page.BasePage
	if err := lookup.First(s.DB.WithContext(ctx), &base, id); err != nil {
		return nil, nil, err
	}
	if page.IsRoot(&base) {
		return nil, nil, page.ErrNotFound
	}
	obj, err := s.Pages.GetDraft(ctx, id)
	if errors.Is(err, page.ErrUnknownType) {
		return &base, &page.OrphanPage{BasePage: base}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &base, obj, nil
}

// mayRename is mayTouchLive for a new slug. A page that is online keeps the old one until it is published.
func (s *Server) mayRename(r *http.Request, p *page.BasePage, was string) error {
	if p.Live || p.Slug == was {
		return nil
	}
	return s.mayTouchLive(r, "move", p)
}

// mayTouchLive refuses to delete or move what visitors see to an account that could not
// take it offline or publish it.
func (s *Server) mayTouchLive(r *http.Request, action string, p *page.BasePage) error {
	needed, does := rbac.PermPageUnpublish, "take it offline"
	switch action {
	case "delete":
	case "move":
		needed, does = rbac.PermPagePublish, "change its address"
	default:
		return nil
	}
	if s.can(r, needed) {
		return nil
	}
	live, err := s.Pages.HasLivePages(r.Context(), p)
	if err != nil {
		return err
	}
	if live {
		return refusal.New("“%s” or a page below it is published, and your group may not %s.", p.Title, does)
	}
	return nil
}
