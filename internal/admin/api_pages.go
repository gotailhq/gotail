package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/formfield"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
	"gotail.org/internal/slugs"
	"gotail.org/internal/trash"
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
	offered := page.ChildTypes(parent.ContentType)
	suggested, err := s.suggestedType(ctx, parent, offered)
	if err != nil {
		s.fail(w, r, "reading which types the pages have", err)
		return
	}
	types := []Option{}
	for _, t := range offered {
		types = append(types, Option{Value: t, Label: page.TypeLabel(t), Selected: t == suggested})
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

// suggestedType is the one of offered that most pages below parent have, or else most pages of the site. When there are none
// yet, it is not the type of the front page, if there is another one.
func (s *Server) suggestedType(ctx context.Context, parent *page.BasePage, offered []string) (string, error) {
	for _, path := range []page.Path{parent.Path, ""} {
		usual, err := s.Pages.UsualTypes(ctx, path)
		if err != nil {
			return "", err
		}
		for _, t := range usual {
			if slices.Contains(offered, t) {
				return t, nil
			}
		}
	}
	for _, t := range offered {
		if t != parent.ContentType {
			return t, nil
		}
	}
	return cmp.Or(offered...), nil
}

// apiPageNew creates a page. Parent 0 means the top level.
func (s *Server) apiPageNew(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Parent      string `json:"parent"`
		ContentType string `json:"content_type"`
		Title       string `json:"title"`
		Slug        string `json:"slug"`
	}
	if !s.readJSON(w, r, &in) {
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
	if err := s.recording(ctx, "Created").CreatePage(ctx, &parent, p); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "page", base.ID, base.Title)
	writeJSON(w, http.StatusCreated, H{"id": base.ID})
}

func (s *Server) apiPageGet(w http.ResponseWriter, r *http.Request) { s.answerPage(w, r, "") }

func (s *Server) answerPage(w http.ResponseWriter, r *http.Request, unscheduled string) {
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
	row := []pageRow{s.rowOf(draft)}
	if err := s.addSchedules(r.Context(), row); err != nil {
		s.fail(w, r, "reading the schedule", err)
		return
	}
	fields := pageFormFields(obj)
	changed, err := s.lastChangeOf(r.Context(), draft.ContentType, draft.ID, obj, fields)
	if err != nil {
		s.fail(w, r, "reading the last change", err)
		return
	}
	writeJSON(w, http.StatusOK, withUnscheduled(r.Context(), H{"page": row[0], "crumbs": crumbs, "fields": fields, "version": versionOf(fields),
		"changed": changed, "review": review, "preview": s.previewLink(obj, "") != "", "published": draft.LastPublishedAt}, unscheduled))
}

// apiPageUpdate saves raw form values keyed by field name, and answers what has become of them.
func (s *Server) apiPageUpdate(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	b, seen := obj.GetBasePage(), asSeen(r, obj)
	slug, isMade := b.Slug, b.Slug == slugs.OfTitle(b.Title)
	s.referToImages(r, obj, vals)
	applyBaseFields(b, vals)
	// Before a page is online for the first time, its address follows its title. The editor does that by itself, if the form has a slug.
	made, isShown := slugs.OfTitle(b.Title), slices.ContainsFunc(pageFormFields(obj), func(f FieldView) bool { return f.Name == "slug" })
	if isMade && !isShown && b.LastPublishedAt == nil && b.NumChild == 0 && page.ValidateSlug(made) == nil {
		b.Slug = made
	}
	switch {
	case b.Title == "" && b.Slug == "":
		apiFieldError(w, http.StatusBadRequest, "Title and slug are required.", "title", "slug")
		return
	case b.Title == "":
		apiFieldError(w, http.StatusBadRequest, "Title is required.", "title")
		return
	case b.Slug == "":
		apiFieldError(w, http.StatusBadRequest, "Slug is required.", "slug")
		return
	}

	err := bindDraft(obj, vals)
	if err == nil {
		err = s.mayRename(r, b, slug)
	}
	if err == nil {
		err = s.savePage(r.Context(), obj, "Draft saved", seen)
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	s.answerPage(w, r, unscheduledAt(obj))
}

func (s *Server) apiPagePublish(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	if err := s.publish(r, obj); err != nil {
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
	empty := reflect.New(reflect.TypeOf(obj).Elem())
	for _, f := range formfield.Of(empty.Type().Elem()) {
		if kind := controlOf(f); kind == kindSelect || kind == kindChoices { // the page may have had a choice since before the code lost it
			empty.Elem().FieldByIndex(f.Index).Set(reflect.ValueOf(obj).Elem().FieldByIndex(f.Index))
		}
	}
	return bindForm(empty.Interface(), vals, nil, true)
}

func (s *Server) publish(r *http.Request, obj page.PageInterface) error {
	if err := checkPublishable(obj); err != nil {
		return err
	}
	ctx := r.Context()
	return s.publishing(ctx).PublishBy(ctx, obj, accountID(ctx), asSeen(r, obj))
}

func (s *Server) unpublish(ctx context.Context, obj page.PageInterface) error {
	return s.recording(ctx, "Unpublished").Unpublish(ctx, obj)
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
	writeJSON(w, http.StatusOK, withUnscheduled(r.Context(), H{"message": "Page unpublished"}, unscheduledAt(obj)))
}

// apiPageDelete removes the page and its subtree, and answers with its entry in the trash.
func (s *Server) apiPageDelete(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	err := s.mayTouchLive(r, "delete", obj.GetBasePage())
	if err == nil {
		err = s.Pages.DeletePage(r.Context(), obj.GetBasePage(), true)
	}
	if err != nil {
		s.saveError(w, r, err)
		return
	}
	s.answerDeleted(w, r, trash.Page, obj.GetBasePage().ID)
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
