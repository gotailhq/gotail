package admin

import (
	"cmp"
	"context"
	"net/http"
	"net/url"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

// SetPreviewURL sets where a page without a template is shown while it is edited: at a front
// end of the project's own.
func (s *Server) SetPreviewURL(of func(p *page.BasePage) *url.URL) { s.previewURL = of }

// previewLink is where p can be seen while it is edited, or "" when there is no such place.
func (s *Server) previewLink(p page.PageInterface, token string) string {
	base := p.GetBasePage()
	if page.HasPublicTemplate(p) {
		// The page's own path, so that the relative addresses in its template are right. A page
		// outside every site has none, and gets one that no page can have.
		path := page.RelativeURL(base.Site().RootPath, base.Path)
		return page.PreviewLink(url.URL{Path: cmp.Or(path, "/~preview")}, base.ContentType, token)
	}
	if _, orphan := p.(*page.OrphanPage); orphan || s.previewURL == nil {
		return ""
	}
	return page.PreviewLink(*s.previewURL(base), base.ContentType, token)
}

// apiPagePreview keeps the form values in the body for a look at the page, without saving
// it, and answers where that is. ?share is for a link that is given away now, and ?version
// for a form that is closed without saving: without values it goes back to that version.
func (s *Server) apiPagePreview(w http.ResponseWriter, r *http.Request) {
	if st := auditStateOf(r); st != nil {
		st.recorded = true // it comes at every pause in the typing, and changes no page
	}
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	var vals map[string]string
	if !readJSON(w, r, &vals) {
		return
	}
	ctx, base := r.Context(), obj.GetBasePage()
	if err := asSeen(r)(obj); err != nil {
		// The edits were thrown away, and what is saved is from somebody else by now. That is
		// not for the people who have this link.
		if err := s.pages.EndPreviews(ctx, accountID(ctx), base.ID); err != nil {
			s.fail(w, r, "ending a preview", err)
			return
		}
		s.saveError(w, r, err)
		return
	}
	if s.previewLink(obj, "") == "" {
		apiError(w, http.StatusNotFound, "Nothing can show a page of this type.")
		return
	}
	// Everybody can open the link, so whoever may only look at a page cannot make one up.
	if s.can(r, rbac.PermPageEdit) {
		applyBaseFields(base, vals)
		showFields(reflectValueOf(obj), vals)
	}
	token, err := s.pages.KeepPreview(ctx, obj, accountID(ctx), r.URL.Query().Has("share"))
	if err != nil {
		s.fail(w, r, "keeping a preview", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"url": s.previewLink(obj, token)})
}

// savePage saves a page for the signed-in account, and shows it to whom it has given a link.
func (s *Server) savePage(ctx context.Context, p page.PageInterface, when ...page.Condition) error {
	if err := s.pages.SavePage(ctx, p, when...); err != nil {
		return err
	}
	if err := s.pages.UpdatePreview(ctx, p, accountID(ctx)); err != nil {
		s.logf("the preview of page %d: %v", p.GetBasePage().ID, err)
	}
	return nil
}
