package admin

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/internal/lookup"
)

// Redirects are only added by hand: changing a slug does not create one.

// redirectRow is one redirect as the screen shows it.
type redirectRow struct {
	ID uint `json:"id"`
	// OldPath is the path that no longer resolves, site-relative.
	OldPath string `json:"old_path"`
	// ToKind is "page" or "url".
	ToKind string `json:"to_kind"`
	// To is what the row displays: the destination page's title, or the URL.
	To string `json:"to"`
	// ToURL is the page's public URL. Empty for a URL destination or an unpublished page.
	ToURL  string `json:"to_url,omitempty"`
	PageID *uint  `json:"page_id"`
	URL    string `json:"url"`
	// Temporary marks a 302 instead of a 301.
	Temporary bool   `json:"temporary"`
	SiteID    uint   `json:"site_id"`
	Hostname  string `json:"hostname,omitempty"`
	CreatedAt string `json:"created_at"`
	// Broken marks a redirect to a page that is gone or unpublished: it serves nobody.
	Broken bool `json:"broken,omitempty"`
	// Trashed is set when that page is in the trash bin.
	Trashed bool `json:"trashed,omitempty"`
}

func (s *Server) apiRedirectsList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sites, err := s.Pages.ListSites(ctx)
	if err != nil {
		s.fail(w, r, "listing sites", err)
		return
	}
	var all []redirect.Redirect // also those of a site that was deleted, or nobody could see them any more
	if err := s.DB.WithContext(ctx).Order("site_id, id").Find(&all).Error; err != nil {
		s.fail(w, r, "listing redirects", err)
		return
	}
	rows, err := s.redirectRows(ctx, sites, all)
	if err != nil {
		s.fail(w, r, "loading the destinations", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"redirects": rows})
}

func (s *Server) redirectRows(ctx context.Context, sites []page.Site, redirects []redirect.Redirect) ([]redirectRow, error) {
	names := make(map[uint]string, len(sites))
	for _, site := range sites {
		names[site.ID] = site.Hostname
	}
	var ids []uint
	for _, rd := range redirects {
		if rd.PageID != nil {
			ids = append(ids, *rd.PageID)
		}
	}
	pages, err := s.Pages.GetPages(ctx, ids)
	if err != nil {
		return nil, err
	}
	var trashed []page.BasePage
	if slices.ContainsFunc(ids, func(id uint) bool { return pages[id].ID == 0 }) {
		all := s.DB.Model(&redirect.Redirect{}).Select("page_id")
		if err := s.DB.WithContext(ctx).Unscoped().Where("deleted_at IS NOT NULL AND id IN (?)", all).Find(&trashed).Error; err != nil {
			return nil, err
		}
	}
	for _, p := range trashed {
		pages[p.ID] = p
	}
	rows := make([]redirectRow, len(redirects))
	for i, rd := range redirects {
		rows[i] = newRedirectRow(names[rd.SiteID], rd, pages)
	}
	return rows, nil
}

func newRedirectRow(hostname string, rd redirect.Redirect, pages map[uint]page.BasePage) redirectRow {
	row := redirectRow{
		ID:        rd.ID,
		OldPath:   rd.OldPath,
		PageID:    rd.PageID,
		URL:       rd.URL,
		Temporary: rd.Temporary,
		SiteID:    rd.SiteID,
		Hostname:  hostname,
		CreatedAt: fmtTime(&rd.CreatedAt),
	}
	if rd.PageID != nil && *rd.PageID != 0 {
		row.ToKind = "page"
		p, ok := pages[*rd.PageID]
		if !ok {
			row.Broken = true
			row.To = "a page that no longer exists"
			return row
		}
		row.To, row.Trashed = p.Title, p.DeletedAt.Valid
		if !p.Live || row.Trashed {
			row.Broken = true
			return row
		}
		row.ToURL = p.URL()
		return row
	}
	row.ToKind = "url"
	row.To = rd.URL
	return row
}

// redirectDestinationFields are the fields that stay editable. rd is nil for a new one.
func redirectDestinationFields(rd *redirect.Redirect) []FieldView {
	fields := []FieldView{
		{Name: "page", Label: "Send visitors to a page", Kind: "page",
			HelpText: "The redirect keeps working when this page moves. The page has to be published."},
		{Name: "url", Label: "…or to an address", Kind: "text",
			HelpText: "Such as https://example.com/shop or /files/menu.pdf. Leave the page above empty then."},
		{Name: "temporary", Label: "Temporary redirect", Kind: "checkbox",
			HelpText: "Leave it off when the move is for good. Browsers and search engines then remember it."},
	}
	if rd == nil {
		return fields
	}
	for i := range fields {
		switch fields[i].Name {
		case "page":
			fields[i].Value = idValue(rd.PageID)
		case "url":
			fields[i].Value = rd.URL
		case "temporary":
			fields[i].Checked = rd.Temporary
		}
	}
	return fields
}

// apiRedirectNewForm returns the form for a new redirect. ?path= fills in the old path.
func (s *Server) apiRedirectNewForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fields := redirectDestinationFields(nil)
	sites, err := s.Pages.ListSites(ctx)
	if err != nil {
		s.fail(w, r, "listing sites", err)
		return
	}
	siteOptions := make([]Option, 0, len(sites))
	for _, site := range sites {
		label := site.Hostname
		if site.IsDefaultSite {
			label += " (default)"
		}
		siteOptions = append(siteOptions, Option{Value: idValue(&site.ID), Label: label, Selected: site.IsDefaultSite})
	}
	head := []FieldView{
		{Name: "site", Label: "Site", Kind: "select", Options: siteOptions, Required: true,
			HelpText: "The site that the old path belongs to."},
		{Name: "old_path", Label: "Old path", Kind: "text", Required: true,
			Value:    redirect.NormalizePath(r.URL.Query().Get("path")),
			HelpText: "Such as /about-us or /media/documents/menu.pdf. While a published page or a file has this path, visitors get that."},
	}
	writeJSON(w, http.StatusOK, H{"fields": append(head, fields...)})
}

// apiRedirectEditForm returns a redirect and the form for its destination. The path and
// the site cannot change.
func (s *Server) apiRedirectEditForm(w http.ResponseWriter, r *http.Request) {
	rd, ok := s.loadRedirect(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	fields := redirectDestinationFields(rd)
	// A deleted site leaves the hostname empty.
	var site page.Site
	_ = lookup.First(s.DB.WithContext(ctx), &site, rd.SiteID)
	rows, err := s.redirectRows(ctx, []page.Site{site}, []redirect.Redirect{*rd})
	if err != nil {
		s.fail(w, r, "loading the destination", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"redirect": rows[0], "fields": fields})
}

func (s *Server) loadRedirect(w http.ResponseWriter, r *http.Request) (*redirect.Redirect, bool) {
	find := func(ctx context.Context, id uint) (*redirect.Redirect, error) {
		var found redirect.Redirect
		return &found, lookup.First(s.DB.WithContext(ctx), &found, id)
	}
	return load(s, w, r, "redirect", find, func(rd *redirect.Redirect) string { return rd.OldPath })
}

// apiRedirectCreate stores a redirect from raw form values.
func (s *Server) apiRedirectCreate(w http.ResponseWriter, r *http.Request) {
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	siteID := parseID(vals["site"])
	if siteID == 0 {
		apiError(w, http.StatusBadRequest, "A site is required.")
		return
	}
	rd := &redirect.Redirect{SiteID: siteID, OldPath: vals["old_path"]}
	if !setDestination(w, rd, vals) {
		return
	}
	if err := s.DB.WithContext(r.Context()).Create(rd).Error; err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "redirect", rd.ID, rd.OldPath)
	writeJSON(w, http.StatusCreated, H{"id": rd.ID})
}

// apiRedirectUpdate changes where a redirect goes.
func (s *Server) apiRedirectUpdate(w http.ResponseWriter, r *http.Request) {
	var vals map[string]string
	if !s.readJSON(w, r, &vals) {
		return
	}
	rd, ok := s.loadRedirect(w, r) // after the form, which can take long to arrive
	if !ok || !setDestination(w, rd, vals) {
		return
	}
	if err := s.DB.WithContext(r.Context()).Save(rd).Error; err != nil {
		s.saveError(w, r, err)
		return
	}
	s.apiRedirectEditForm(w, r)
}

func (s *Server) apiRedirectDelete(w http.ResponseWriter, r *http.Request) {
	rd, ok := s.loadRedirect(w, r)
	if !ok {
		return
	}
	if err := s.DB.WithContext(r.Context()).Delete(rd).Error; err != nil {
		s.fail(w, r, "deleting a redirect", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setDestination puts what was sent into a redirect, or answers with an error. The rest stays as it is.
func setDestination(w http.ResponseWriter, rd *redirect.Redirect, vals map[string]string) bool {
	if id, sent := vals["page"]; sent {
		if rd.PageID = optionalID(id); rd.PageID == nil && strings.TrimSpace(id) != "" {
			apiError(w, http.StatusBadRequest, "invalid page")
			return false
		}
	}
	if url, sent := vals["url"]; sent {
		rd.URL = strings.TrimSpace(url)
	}
	if box, sent := vals["temporary"]; sent {
		rd.Temporary = ticked(box)
	}
	return true
}
