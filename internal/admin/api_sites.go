package admin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"

	"gotail.org/core/page"
	"gotail.org/internal/lookup"
)

type siteRow struct {
	ID            uint   `json:"id"`
	Hostname      string `json:"hostname"`
	SiteName      string `json:"site_name"`
	Port          int    `json:"port"`
	IsDefaultSite bool   `json:"is_default_site"`
	RootPageTitle string `json:"root_page_title,omitempty"`
}

// apiSitesList returns all sites with their root page titles.
func (s *Server) apiSitesList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sites, err := s.Pages.ListSites(ctx)
	if err != nil {
		s.fail(w, r, "listing sites", err)
		return
	}
	ids := make([]uint, 0, len(sites))
	for _, site := range sites {
		ids = append(ids, site.RootPageID)
	}
	roots, err := s.Pages.GetPages(ctx, ids)
	if err != nil {
		s.logf("listing sites: resolving root pages: %v", err)
	}
	rows := make([]siteRow, 0, len(sites))
	for _, site := range sites {
		row := siteRow{
			ID:            site.ID,
			Hostname:      site.Hostname,
			SiteName:      site.SiteName,
			Port:          site.Port,
			IsDefaultSite: site.IsDefaultSite,
		}
		if root, ok := roots[site.RootPageID]; ok {
			row.RootPageTitle = root.Title
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, H{"sites": rows})
}

// siteFormFields builds the site form. A new site starts with the first page as its root.
func (s *Server) siteFormFields(ctx context.Context, site page.Site) ([]FieldView, error) {
	if site.RootPageID == 0 {
		// The offset skips the abstract root, which sorts first but cannot be chosen.
		candidates, _, err := s.Pages.PageList(ctx, page.PageQuery{Limit: 1, Offset: 1})
		if err != nil {
			return nil, fmt.Errorf("listing pages: %w", err)
		}
		if len(candidates) > 0 {
			site.RootPageID = candidates[0].ID
		}
	}
	return []FieldView{
		{Name: "hostname", Label: "Hostname", Kind: "text", Value: site.Hostname, Required: true, HelpText: "Such as example.com, without https:// or a path."},
		{Name: "site_name", Label: "Site name", Kind: "text", Value: site.SiteName},
		{Name: "root_page", Label: "Root page", Kind: "page", Value: idValue(&site.RootPageID), Required: true, HelpText: "The page that visitors see first. The pages below it make up the site."},
		{Name: "is_default_site", Label: "Default site", Kind: "checkbox", Checked: site.IsDefaultSite, HelpText: "Answers for every hostname that has no site of its own."},
	}, nil
}

func (s *Server) apiSiteNewForm(w http.ResponseWriter, r *http.Request) {
	fields, err := s.siteFormFields(r.Context(), page.Site{})
	if err != nil {
		s.fail(w, r, "loading the site form", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"fields": fields})
}

func (s *Server) loadSite(w http.ResponseWriter, r *http.Request) (*page.Site, bool) {
	return load(s, w, r, "site", s.Pages.GetSite, func(site *page.Site) string { return site.Hostname })
}

func (s *Server) apiSiteGet(w http.ResponseWriter, r *http.Request) {
	site, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	fields, err := s.siteFormFields(r.Context(), *site)
	if err != nil {
		s.fail(w, r, "loading the site form", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"id": site.ID, "fields": fields})
}

func (s *Server) apiSiteNew(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if !s.readJSON(w, r, &in) {
		return
	}
	var site page.Site
	if !s.setSite(w, r, &site, in) {
		return
	}
	sites, err := s.Pages.ListSites(r.Context())
	if err != nil {
		s.fail(w, r, "reading the sites", err)
		return
	}
	if len(sites) > 0 && s.Pages.BaseURL() == "" {
		apiError(w, http.StatusBadRequest, "The project has to set BaseURL in its gotail.Config first. With several sites, links need the address of the main one.")
		return
	}
	if err := s.Pages.CreateSite(r.Context(), &site); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "site", site.ID, site.Hostname)
	s.searchPages(r.Context())
	writeJSON(w, http.StatusCreated, H{"id": site.ID})
}

func (s *Server) apiSiteUpdate(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if !s.readJSON(w, r, &in) {
		return
	}
	site, ok := s.loadSite(w, r) // after the form, which can take long to arrive
	if !ok || !s.setSite(w, r, site, in) {
		return
	}
	if err := s.Pages.UpdateSite(r.Context(), *site); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchPages(r.Context())
	writeJSON(w, http.StatusOK, H{"message": "Site saved"})
}

func (s *Server) apiSiteDelete(w http.ResponseWriter, r *http.Request) {
	site, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	if err := s.Pages.DeleteSite(r.Context(), site.ID); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchPages(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

var hostname = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9_.-]{0,251}[a-z0-9])?$`)

// setSite puts what was sent into a site, or answers with an error. The rest stays as it is.
func (s *Server) setSite(w http.ResponseWriter, r *http.Request, site *page.Site, in map[string]string) bool {
	refuse := func(field, reason string) bool {
		apiFieldError(w, http.StatusBadRequest, reason, field)
		return false
	}
	if text, sent := in["hostname"]; sent {
		site.Hostname = strings.TrimSpace(text)
	}
	if text, sent := in["site_name"]; sent {
		site.SiteName = strings.TrimSpace(text)
	}
	if id, sent := in["root_page"]; sent {
		site.RootPageID = parseID(id)
	}
	if box, sent := in["is_default_site"]; sent {
		site.IsDefaultSite = ticked(box)
	}
	if !hostname.MatchString(site.Hostname) && net.ParseIP(site.Hostname) == nil {
		return refuse("hostname", "Hostname must be a name such as example.com, without https:// or a path.")
	}
	if site.RootPageID == 0 {
		return refuse("root_page", "Root page is required.")
	}
	var root page.BasePage
	if err := lookup.First(s.DB.WithContext(r.Context()), &root, site.RootPageID); err != nil {
		return refuse("root_page", "Unknown root page.")
	}
	if page.IsRoot(&root) {
		return refuse("root_page", "The root page cannot be a site root.")
	}
	return true
}
