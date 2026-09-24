package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/redirect"
)

// Redirects, managed under Settings.
//
// The screen is deliberately plain: a list, a form, and validation that refuses
// a redirect which could not work. Nothing here creates a redirect by itself — a
// slug change is someone deciding to change a URL, and if they want the old one
// to keep working they say so — so every row is something a person meant, and
// the list stays worth reading.

// redirectRow is one redirect as the screen shows it.
type redirectRow struct {
	ID uint `json:"id"`
	// OldPath is the path that no longer resolves, site-relative.
	OldPath string `json:"old_path"`
	// ToKind is "page" or "url", so a row can say which it is without the SPA
	// inspecting two fields to find out.
	ToKind string `json:"to_kind"`
	// To is what the row displays: the destination page's title, or the URL.
	To string `json:"to"`
	// ToURL is the public URL a page destination currently resolves to. Empty
	// for a URL destination, and for a page that is not published.
	ToURL  string `json:"to_url,omitempty"`
	PageID *uint  `json:"page_id"`
	URL    string `json:"url"`
	// Temporary marks a 302; the usual answer is a 301, so the flag says which
	// of the two this row is not.
	Temporary bool   `json:"temporary"`
	SiteID    uint   `json:"site_id"`
	Hostname  string `json:"hostname,omitempty"`
	CreatedAt string `json:"created_at"`
	// Broken marks a redirect whose page destination is gone or unpublished: it
	// is stored, it can be edited, and it will not serve anyone.
	Broken bool `json:"broken,omitempty"`
}

// apiRedirectsList returns every site's redirects, each resolved enough for a
// reader to see where it leads. The list is per site because a redirect is:
// the same path on two hosts is two different rows.
func (s *Server) apiRedirectsList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sites, err := s.pages.ListSites(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing sites: "+err.Error())
		return
	}
	rows := make([]redirectRow, 0)
	for _, site := range sites {
		redirects, err := s.redirects.List(ctx, site.ID)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "listing redirects: "+err.Error())
			return
		}
		for _, rd := range redirects {
			rows = append(rows, s.redirectRow(ctx, site, rd))
		}
	}
	writeJSON(w, http.StatusOK, H{"redirects": rows})
}

// redirectRow renders one redirect for the list and for the edit screen.
func (s *Server) redirectRow(ctx context.Context, site page.Site, rd redirect.Redirect) redirectRow {
	row := redirectRow{
		ID:        rd.ID,
		OldPath:   rd.OldPath,
		PageID:    rd.PageID,
		URL:       rd.URL,
		Temporary: rd.Temporary,
		SiteID:    site.ID,
		Hostname:  site.Hostname,
		CreatedAt: rd.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if rd.PageID != nil && *rd.PageID != 0 {
		row.ToKind = "page"
		var p page.BasePage
		if err := s.db.WithContext(ctx).Select("title", "path", "live").First(&p, *rd.PageID).Error; err != nil {
			row.Broken = true
			row.To = "a page that no longer exists"
			return row
		}
		row.To = p.Title
		if !p.Live {
			// The row survives, but nothing serves it until the page is
			// published again: a redirect to a draft would publish the draft.
			row.Broken = true
			return row
		}
		row.ToURL = page.RelativeURL(s.urlBase(ctx), p.Path)
		return row
	}
	row.ToKind = "url"
	row.To = rd.URL
	return row
}

// redirectDestinationFields describes the part of a redirect that can change:
// where it goes, and whether the move is temporary. rd is the redirect being
// edited, or nil for a new one.
//
// The page destination is a chooser rather than a select of every page: a site
// with hundreds of pages makes a dropdown unusable, and the chooser searches and
// pages through them. Its value is the page id as a string, which is what the
// save handlers read back.
func (s *Server) redirectDestinationFields(ctx context.Context, rd *redirect.Redirect) ([]FieldView, error) {
	fields := []FieldView{
		{Name: "page", Label: "Send visitors to a page", Kind: "chooser",
			HelpText: "A page keeps the redirect working when it moves again. It has to be published: a redirect to a draft would put the draft in front of visitors."},
		{Name: "url", Label: "…or to a URL", Kind: "text",
			HelpText: "An absolute URL (https://example.com/…) or a site-relative path (/news). For a file, another site, or a path that was never a page here. Filled in, this wins over the page."},
		{Name: "permanent", Label: "Temporary redirect", Kind: "checkbox",
			HelpText: "Off sends 301, which clients and search engines remember: a redirect is usually permanent. Turn it on for a temporary move, which sends 302 and is not remembered."},
	}
	if rd == nil {
		return fields, nil
	}
	for i := range fields {
		switch fields[i].Name {
		case "page":
			if rd.PageID != nil && *rd.PageID != 0 {
				fields[i].Value = strconv.FormatUint(uint64(*rd.PageID), 10)
			}
		case "url":
			fields[i].Value = rd.URL
		case "permanent":
			fields[i].Checked = rd.Temporary
		}
	}
	return fields, nil
}

// apiRedirectNewForm describes the form for adding a redirect: the site and the
// old path it answers for, then the destination. ?path= pre-fills the path, so
// a screen that knows the URL that just stopped working can offer a link here
// with it already in place.
func (s *Server) apiRedirectNewForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fields, err := s.redirectDestinationFields(ctx, nil)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sites, err := s.pages.ListSites(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "listing sites: "+err.Error())
		return
	}
	siteOptions := make([]Option, 0, len(sites))
	for _, site := range sites {
		label := site.Hostname
		if site.IsDefaultSite {
			label += " (default)"
		}
		siteOptions = append(siteOptions, Option{Value: strconv.FormatUint(uint64(site.ID), 10), Label: label, Selected: site.IsDefaultSite})
	}
	head := []FieldView{
		{Name: "site", Label: "Site", Kind: "select", Options: siteOptions, Required: true,
			HelpText: "The site whose paths this answers for. The same path can mean different things on different hosts."},
		{Name: "old_path", Label: "Old path", Kind: "text", Required: true,
			Value:    redirect.NormalizePath(r.URL.Query().Get("path")),
			HelpText: "The path that no longer resolves, e.g. /about-us. A live page on this path wins over the redirect, so the two cannot collide."},
	}
	writeJSON(w, http.StatusOK, H{"fields": append(head, fields...)})
}

// apiRedirectEditForm describes the form for changing where a redirect goes,
// with the redirect itself beside it. The path and the site are not fields: a
// redirect that answers for a different path is a different redirect, so the
// screen shows them and the API does not accept changes to them.
func (s *Server) apiRedirectEditForm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid redirect id")
		return
	}
	ctx := r.Context()
	rd, err := s.redirects.Get(ctx, id)
	if err != nil {
		apiError(w, http.StatusNotFound, "redirect not found")
		return
	}
	fields, err := s.redirectDestinationFields(ctx, rd)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The row carries the hostname the list shows; a site that has since been
	// deleted leaves it empty rather than failing the screen.
	var site page.Site
	_ = s.db.WithContext(ctx).First(&site, rd.SiteID).Error
	writeJSON(w, http.StatusOK, H{"redirect": s.redirectRow(ctx, site, *rd), "fields": fields})
}

// apiRedirectCreate stores a redirect from raw form values.
func (s *Server) apiRedirectCreate(w http.ResponseWriter, r *http.Request) {
	vals, ok := decodeForm(w, r)
	if !ok {
		return
	}
	siteID, err := strconv.ParseUint(strings.TrimSpace(vals["site"]), 10, 64)
	if err != nil || siteID == 0 {
		apiError(w, http.StatusBadRequest, "A site is required.")
		return
	}
	rd, ok := redirectFromValues(w, vals)
	if !ok {
		return
	}
	rd.SiteID = uint(siteID)
	if err := s.redirects.Create(r.Context(), rd); err != nil {
		apiError(w, redirectStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, H{"id": rd.ID})
}

// apiRedirectUpdate changes where a redirect goes.
func (s *Server) apiRedirectUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid redirect id")
		return
	}
	if _, err := s.redirects.Get(r.Context(), id); err != nil {
		apiError(w, http.StatusNotFound, "redirect not found")
		return
	}
	vals, ok := decodeForm(w, r)
	if !ok {
		return
	}
	rd, ok := redirectFromValues(w, vals)
	if !ok {
		return
	}
	rd.ID = id
	if err := s.redirects.Update(r.Context(), rd); err != nil {
		apiError(w, redirectStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Redirect saved"})
}

// apiRedirectDelete removes a redirect. The old path simply stops answering,
// which is the state it was in before the redirect existed.
func (s *Server) apiRedirectDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid redirect id")
		return
	}
	if err := s.redirects.Delete(r.Context(), id); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// redirectFromValues reads the destination out of a submitted form. The last
// result is false when the form was answered with an error.
func redirectFromValues(w http.ResponseWriter, vals map[string]string) (*redirect.Redirect, bool) {
	rd := redirect.Redirect{
		OldPath: vals["old_path"],
		URL:     strings.TrimSpace(vals["url"]),
		// The checkbox is "temporary", so an absent field is the permanent
		// redirect it usually is; that also makes an old client's body safe.
		Temporary: boolValue(vals["temporary"]),
	}
	if raw := strings.TrimSpace(vals["page"]); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			apiError(w, http.StatusBadRequest, "invalid page")
			return nil, false
		}
		pageID := uint(id)
		rd.PageID = &pageID
	}
	return &rd, true
}

// decodeForm reads a form body: the flat map of string values the SPA submits
// for every generic form.
func decodeForm(w http.ResponseWriter, r *http.Request) (map[string]string, bool) {
	var vals map[string]string
	if err := decodeJSON(r, &vals); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return nil, false
	}
	return vals, true
}

// boolValue reads a checkbox out of a form body, which arrives as "true" or
// "false" from the SPA and as "on"/"1"/nothing from anything else.
func boolValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "on", "1", "yes":
		return true
	}
	return false
}

// redirectStatus puts a refusal in the right HTTP class: a conflict for a target
// that is taken or nonsensical, a bad request for a shape that is wrong.
func redirectStatus(err error) int {
	if err == redirect.ErrExists || err == redirect.ErrPathInUse || err == redirect.ErrSelf {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}
