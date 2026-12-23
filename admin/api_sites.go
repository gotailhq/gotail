package admin

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/lookup"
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
	sites, err := s.pages.ListSites(ctx)
	if err != nil {
		s.fail(w, r, "listing sites", err)
		return
	}
	ids := make([]uint, 0, len(sites))
	for _, site := range sites {
		ids = append(ids, site.RootPageID)
	}
	roots, err := s.pages.GetPages(ctx, ids)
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
func (s *Server) siteFormFields(ctx context.Context, existing *page.Site, host, name string, checked bool, selectedRoot string) ([]FieldView, error) {
	if selectedRoot == "" {
		// The offset skips the abstract root, which sorts first but cannot be chosen.
		candidates, _, err := s.pages.PageList(ctx, page.PageQuery{Limit: 1, Offset: 1})
		if err != nil {
			return nil, fmt.Errorf("listing pages: %w", err)
		}
		if len(candidates) > 0 {
			selectedRoot = strconv.FormatUint(uint64(candidates[0].ID), 10)
		}
	}
	return []FieldView{
		{Name: "hostname", Label: "Hostname", Kind: "text", Value: host, Required: true, HelpText: "Such as example.com, without https:// or a path."},
		{Name: "site_name", Label: "Site name", Kind: "text", Value: name},
		{Name: "root_page", Label: "Root page", Kind: "page", Value: selectedRoot, Required: true, HelpText: "The page that visitors see first. The pages below it make up the site."},
		{Name: "is_default_site", Label: "Default site", Kind: "checkbox", Checked: checked, HelpText: "Answers for every hostname that has no site of its own."},
	}, nil
}

func (s *Server) apiSiteNewForm(w http.ResponseWriter, r *http.Request) {
	fields, err := s.siteFormFields(r.Context(), nil, "", "", false, "")
	if err != nil {
		s.fail(w, r, "loading the site form", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"fields": fields})
}

func (s *Server) loadSite(w http.ResponseWriter, r *http.Request) (*page.Site, bool) {
	id, ok := routeID(w, r, "site")
	if !ok {
		return nil, false
	}
	site, err := s.pages.GetSite(r.Context(), id)
	if err != nil {
		s.loadError(w, r, err, "site")
		return nil, false
	}
	auditObject(r, "site", id, site.Hostname)
	return site, true
}

func (s *Server) apiSiteGet(w http.ResponseWriter, r *http.Request) {
	site, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	fields, err := s.siteFormFields(r.Context(), site, site.Hostname, site.SiteName, site.IsDefaultSite, strconv.FormatUint(uint64(site.RootPageID), 10))
	if err != nil {
		s.fail(w, r, "loading the site form", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"id": site.ID, "fields": fields})
}

func (s *Server) apiSiteNew(w http.ResponseWriter, r *http.Request) {
	site, ok := s.siteFromBody(w, r, page.Site{})
	if !ok {
		return
	}
	sites, err := s.pages.ListSites(r.Context())
	if err != nil {
		s.fail(w, r, "reading the sites", err)
		return
	}
	if len(sites) > 0 && s.pages.BaseURL() == "" {
		apiError(w, http.StatusBadRequest, "The project has to set BaseURL in its gotail.Config first. With several sites, links need the address of the main one.")
		return
	}
	if err := s.pages.CreateSite(r.Context(), &site); err != nil {
		s.saveError(w, r, err)
		return
	}
	auditObject(r, "site", site.ID, site.Hostname)
	s.searchPages(r.Context())
	writeJSON(w, http.StatusCreated, H{"id": site.ID})
}

func (s *Server) apiSiteUpdate(w http.ResponseWriter, r *http.Request) {
	existing, ok := s.loadSite(w, r)
	if !ok {
		return
	}
	site, ok := s.siteFromBody(w, r, *existing)
	if !ok {
		return
	}
	if err := s.pages.UpdateSite(r.Context(), site); err != nil {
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
	if err := s.pages.DeleteSite(r.Context(), site.ID); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.searchPages(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

var hostname = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9_.-]{0,251}[a-z0-9])?$`)

// siteFromBody reads a site. One that is not sent as the default or not stays as it is.
func (s *Server) siteFromBody(w http.ResponseWriter, r *http.Request, stored page.Site) (page.Site, bool) {
	refuse := func(reason string) (page.Site, bool) {
		apiError(w, http.StatusBadRequest, reason)
		return page.Site{}, false
	}
	var in struct {
		Hostname      string  `json:"hostname"`
		SiteName      string  `json:"site_name"`
		RootPage      string  `json:"root_page"`
		IsDefaultSite *string `json:"is_default_site"`
	}
	if !readJSON(w, r, &in) {
		return page.Site{}, false
	}
	host := strings.TrimSpace(in.Hostname)
	if !hostname.MatchString(host) && net.ParseIP(host) == nil {
		return refuse("Hostname must be a name such as example.com, without https:// or a path.")
	}
	rootID := parseID(in.RootPage)
	if rootID == 0 {
		return refuse("Root page is required.")
	}
	var root page.BasePage
	if err := lookup.First(s.db.WithContext(r.Context()), &root, uint(rootID)); err != nil {
		return refuse("Unknown root page.")
	}
	if page.IsRoot(&root) {
		return refuse("The root page cannot be a site root.")
	}
	stored.Hostname, stored.SiteName, stored.RootPageID = host, strings.TrimSpace(in.SiteName), rootID
	if in.IsDefaultSite != nil {
		stored.IsDefaultSite = ticked(*in.IsDefaultSite)
	}
	return stored, true
}
