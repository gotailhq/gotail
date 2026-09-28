package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/versioning"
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
		apiError(w, http.StatusInternalServerError, "listing sites: "+err.Error())
		return
	}
	// Every site's root title comes from one query rather than one per site.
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

// siteFormFields builds the site form fields (shared by new and edit). The root
// page is the admin's own page chooser (kind "page") rather than a select of
// every page: a site with hundreds of pages makes a dropdown unusable, and the
// chooser searches and pages through them. selectedRoot is the stored choice; a
// new site starts on the first page, which is the usual answer.
func (s *Server) siteFormFields(ctx context.Context, existing *page.Site, host, name string, checked bool, selectedRoot string) ([]FieldView, error) {
	if selectedRoot == "" {
		// The first page that may be a site root, in one row. The abstract root
		// sorts first by path and cannot be one, so it is skipped rather than
		// filtered: this is a default for an empty form, not a real choice.
		candidates, _, err := s.pages.PageList(ctx, page.PageQuery{Limit: 1, Offset: 1})
		if err != nil {
			return nil, fmt.Errorf("listing pages: %w", err)
		}
		if len(candidates) > 0 {
			selectedRoot = strconv.FormatUint(uint64(candidates[0].ID), 10)
		}
	}
	return []FieldView{
		{Name: "hostname", Label: "Hostname", Kind: "text", Value: host, Required: true},
		{Name: "site_name", Label: "Site name", Kind: "text", Value: name},
		{Name: "root_page", Label: "Root page", Kind: "page", Value: selectedRoot, Required: true, HelpText: "The page that serves / for this site."},
		{Name: "is_default_site", Label: "Default site", Kind: "checkbox", Checked: checked},
	}, nil
}

// apiSiteNewForm returns the site form fields for a new site.
func (s *Server) apiSiteNewForm(w http.ResponseWriter, r *http.Request) {
	fields, err := s.siteFormFields(r.Context(), nil, "", "", false, "")
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"fields": fields})
}

// apiSiteGet returns the site form fields with the stored values.
func (s *Server) apiSiteGet(w http.ResponseWriter, r *http.Request) {
	id, ok := s.idParam(w, r)
	if !ok {
		return
	}
	site, err := s.pages.GetSite(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusNotFound, "site not found")
		return
	}
	fields, err := s.siteFormFields(r.Context(), site, site.Hostname, site.SiteName, site.IsDefaultSite, strconv.FormatUint(uint64(site.RootPageID), 10))
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"id": id, "fields": fields})
}

// apiSiteNew creates a site.
func (s *Server) apiSiteNew(w http.ResponseWriter, r *http.Request) {
	site, err := s.siteFromBody(w, r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.pages.CreateSite(r.Context(), &site); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, H{"id": site.ID})
}

// apiSiteUpdate saves a site (the port is never edited in the form).
func (s *Server) apiSiteUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.idParam(w, r)
	if !ok {
		return
	}
	existing, err := s.pages.GetSite(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusNotFound, "site not found")
		return
	}
	site, err := s.siteFromBody(w, r)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	site.ID = id
	site.Port = existing.Port // port is not edited in the form
	if err := s.pages.UpdateSite(r.Context(), site); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"message": "Site saved"})
}

// apiSiteDelete removes a site.
func (s *Server) apiSiteDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.idParam(w, r)
	if !ok {
		return
	}
	if err := s.pages.DeleteSite(r.Context(), id); err != nil {
		apiError(w, http.StatusNotFound, "site not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// siteFromBody reads and validates the site JSON body.
func (s *Server) siteFromBody(w http.ResponseWriter, r *http.Request) (page.Site, error) {
	var in struct {
		Hostname      string `json:"hostname"`
		SiteName      string `json:"site_name"`
		RootPage      string `json:"root_page"`
		IsDefaultSite bool   `json:"is_default_site"`
	}
	if err := decodeJSON(r, &in); err != nil {
		return page.Site{}, errors.New("invalid JSON body")
	}
	host := strings.TrimSpace(in.Hostname)
	if host == "" {
		return page.Site{}, errors.New("Hostname is required.")
	}
	rootID, err := strconv.Atoi(in.RootPage)
	if err != nil || rootID == 0 {
		return page.Site{}, errors.New("Root page is required.")
	}
	var root page.BasePage
	if err := s.db.WithContext(r.Context()).First(&root, uint(rootID)).Error; err != nil {
		return page.Site{}, errors.New("Unknown root page.")
	}
	if page.IsRoot(&root) {
		return page.Site{}, errors.New("The root page cannot be a site root.")
	}
	return page.Site{
		Hostname:      host,
		SiteName:      strings.TrimSpace(in.SiteName),
		RootPageID:    uint(rootID),
		IsDefaultSite: in.IsDefaultSite,
	}, nil
}

// idParam parses the :id route parameter.
func (s *Server) idParam(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid site id")
		return 0, false
	}
	return uint(id), true
}

// apiSettings returns the settings overview: the locales, which Settings
// sections the signed-in user may open, and the ordered list of sub-sections
// (Sites, Groups, then every setting type that is not Direct) both the Settings
// page and the sidebar render.
func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) {
	sess := currentSession(r)
	canView := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermSettingsView))
	// The section is offered only when there is a log to read: a project that
	// turned auditing off (Config.DisableAudit) would otherwise be shown an
	// empty screen that looks like lost data.
	canAudit := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermAuditView)) && !s.auditOff
	// Redirects are offered only when the feature is on: a project that turned
	// them off should not be shown a screen whose every request would 404.
	canRedirects := canView && s.redirects != nil
	writeJSON(w, http.StatusOK, H{
		"locales":        strings.Join(s.catalog.Locales(), ", "),
		"show_sites":     canView,
		"show_groups":    canView,
		"show_audit":     canAudit,
		"show_redirects": canRedirects,
		"items":          s.settingsSections(canView),
	})
}

// settingsSection is one sub-section of Settings, as listed by /settings.
type settingsSection struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url"`
	// Icon is three-state: null for the section's default glyph, "" when the
	// type's icon was explicitly disabled, or a /static/ URL.
	Icon interface{} `json:"icon"`
}

// settingsSections builds the ordered Settings sub-sections: the built-in
// screens first (Sites and Groups, for the users who may see them), then every
// registered setting type that is not Direct.
//
// Redirects are deliberately not in this list. A section here is a row on the
// Settings page, and the redirects screen has its own card beside the audit log
// instead.
func (s *Server) settingsSections(canView bool) []settingsSection {
	items := make([]settingsSection, 0, len(setting.AllSettings())+1)
	if canView {
		items = append(items, settingsSection{
			Key:         "sites",
			Label:       "Sites",
			Description: "Hostname → root page mappings, with one default site.",
			URL:         "/settings/sites",
			Icon:        "globe",
		})
		items = append(items, settingsSection{
			Key:         "groups",
			Label:       "Groups",
			Description: "The groups accounts can be assigned to, and what each one may do.",
			URL:         "/settings/groups",
			Icon:        "users",
		})
	}
	for _, reg := range setting.AllSettings() {
		if reg.Meta.Direct {
			continue // has its own sidebar entry; not listed here
		}
		var icon interface{}
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		items = append(items, settingsSection{
			Key:         reg.Proto.TableName(),
			Label:       reg.Proto.DisplayName(),
			Description: reg.Meta.Description,
			URL:         "/settings/" + reg.Proto.TableName(),
			Icon:        icon,
		})
	}
	return items
}

// apiSettingsTypes lists every registered setting type: the data the Settings
// page and the sidebar need for the project's own setting screens. The icon is
// three-state: null when no icon was registered (the UI shows the section's
// default glyph), "" when the icon was explicitly disabled, and a
// /static/<path> URL when a custom icon was registered. direct marks types that
// get their own sidebar entry instead of the Settings directory.
func (s *Server) apiSettingsTypes(w http.ResponseWriter, r *http.Request) {
	types := make([]H, 0, len(setting.AllSettings()))
	for _, reg := range setting.AllSettings() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.Proto.DisplayName(),
			"description":  reg.Meta.Description,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	writeJSON(w, http.StatusOK, H{"types": types})
}

// apiDashboard returns the dashboard overview: counts, snippet totals, and
// the five most recent revisions.
func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// The counts are subqueries of one row: the overview costs one statement per
	// group of tables rather than one per table.
	var counts struct {
		LivePages int64
		Images    int64
		Documents int64
	}
	livePages := s.db.WithContext(ctx).Model(&page.BasePage{}).Where("live = ?", true).Select("count(*)")
	images := s.db.WithContext(ctx).Model(media.NewImage()).Select("count(*)")
	documents := s.db.WithContext(ctx).Model(media.NewDocument()).Select("count(*)")
	if err := s.db.WithContext(ctx).
		Raw("SELECT (?) AS live_pages, (?) AS images, (?) AS documents", livePages, images, documents).
		Scan(&counts).Error; err != nil {
		s.logf("dashboard counts: %v", err)
	}

	type snippetRow struct {
		Name  string `json:"name"`
		Count int64  `json:"count"`
	}
	rows := []snippetRow{} // non-nil so the JSON is [] when no snippets exist
	// One statement for every snippet type, each table counted in its own
	// subquery.
	type snippetType struct {
		Table string `gorm:"column:table_name"`
		Total int64  `gorm:"column:total"`
	}
	var counted []snippetType
	parts := []string{}
	args := []any{}
	for _, reg := range snippet.AllSnippets() {
		if reg.Meta.Direct {
			continue // has its own sidebar entry; not part of the snippets directory
		}
		parts = append(parts, "SELECT ? AS table_name, (?) AS total")
		args = append(args, reg.Proto.TableName(), s.db.WithContext(ctx).Model(reg.Proto).Select("count(*)"))
	}
	totals := map[string]int64{}
	if len(parts) > 0 {
		if err := s.db.WithContext(ctx).
			Raw(strings.Join(parts, " UNION ALL "), args...).
			Scan(&counted).Error; err != nil {
			s.logf("dashboard snippet counts: %v", err)
		}
		for _, c := range counted {
			totals[c.Table] = c.Total
		}
	}
	for _, reg := range snippet.AllSnippets() {
		if reg.Meta.Direct {
			continue
		}
		if n, ok := totals[reg.Proto.TableName()]; ok {
			rows = append(rows, snippetRow{Name: reg.DisplayName, Count: n})
		}
	}

	type revisionRow struct {
		PageID    uint   `json:"page_id"`
		Title     string `json:"title"`
		Path      string `json:"path,omitempty"`
		CreatedBy string `json:"created_by"`
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
	}
	var revs []versioning.Revision
	revRows := []revisionRow{} // non-nil so the JSON is [] when no revisions exist
	// Page revisions only: snippets share the revisions table, but this feed
	// links to a page and resolves each row as one.
	err := s.db.WithContext(ctx).Where("content_type NOT LIKE ?", "snippet:%").
		Order("created_at DESC, id DESC").Limit(5).Find(&revs).Error
	if err == nil {
		// The pages behind the feed, in one query rather than one per row.
		ids := make([]uint, 0, len(revs))
		for _, r := range revs {
			ids = append(ids, r.ObjectID)
		}
		titles, terr := s.pages.GetPages(ctx, ids)
		if terr != nil {
			titles = nil
		}
		authors := s.revisionAuthorNames(ctx, revisionAuthorIDs(revs))
		for _, r := range revs {
			row := revisionRow{PageID: r.ObjectID, CreatedBy: authors[r.CreatedBy], Status: s.revisionDisplayStatus(r), CreatedAt: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")}
			if p, ok := titles[r.ObjectID]; ok {
				row.Title = p.Title
				row.Path = string(p.Path)
			} else {
				row.Title = r.ContentType // object no longer resolvable (e.g. deleted page)
			}
			revRows = append(revRows, row)
		}
	}

	writeJSON(w, http.StatusOK, H{
		"live_pages": counts.LivePages,
		"images":     counts.Images,
		"documents":  counts.Documents,
		"snippets":   rows,
		"revisions":  revRows,
	})
}
