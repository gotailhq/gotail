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
		{Name: "hostname", Label: "Hostname", Kind: "text", Value: host, Required: true},
		{Name: "site_name", Label: "Site name", Kind: "text", Value: name},
		{Name: "root_page", Label: "Root page", Kind: "page", Value: selectedRoot, Required: true, HelpText: "The page that serves / for this site."},
		{Name: "is_default_site", Label: "Default site", Kind: "checkbox", Checked: checked},
	}, nil
}

func (s *Server) apiSiteNewForm(w http.ResponseWriter, r *http.Request) {
	fields, err := s.siteFormFields(r.Context(), nil, "", "", false, "")
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, H{"fields": fields})
}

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

func (s *Server) idParam(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id == 0 {
		apiError(w, http.StatusBadRequest, "invalid site id")
		return 0, false
	}
	return uint(id), true
}

// apiSettings returns the overview that the Settings page is built from.
func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) {
	sess := currentSession(r)
	canView := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermSettingsView))
	canAudit := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermAuditView)) && !s.auditOff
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
	// Icon is a glyph name or a URL, null for the default glyph, or "" for none.
	Icon interface{} `json:"icon"`
}

// settingsSections lists Sites and Groups, then the setting types that are not Direct.
// The audit log and redirects have cards of their own.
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

// apiSettingsTypes is not used: the route calls apiSettingTypes.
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

// apiDashboard returns the counts and the five most recent page revisions.
func (s *Server) apiDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Subqueries, so that the counts cost one statement.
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
	// Snippets share the revisions table, but this feed is about pages.
	err := s.db.WithContext(ctx).Where("content_type NOT LIKE ?", "snippet:%").
		Order("created_at DESC, id DESC").Limit(5).Find(&revs).Error
	if err == nil {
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
