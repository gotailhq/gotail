package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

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
	SiteName      string   `json:"site_name"`
	Port          int    `json:"port"`
	IsDefaultSite bool   `json:"is_default_site"`
	RootPageTitle string `json:"root_page_title,omitempty"`
}

// apiSitesList returns all sites with their root page titles.
func (s *Server) apiSitesList(c *gin.Context) {
	ctx := c.Request.Context()
	sites, err := s.pages.ListSites(ctx)
	if err != nil {
		apiError(c, http.StatusInternalServerError, "listing sites: "+err.Error())
		return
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
		if root, err := s.pages.GetPage(ctx, site.RootPageID); err == nil {
			row.RootPageTitle = root.Title
		}
		rows = append(rows, row)
	}
	c.JSON(http.StatusOK, gin.H{"sites": rows})
}

// siteFormFields builds the site form fields (shared by new and edit). The
// root-page select lists every non-root page; selectedRoot marks the current
// choice.
func (s *Server) siteFormFields(ctx context.Context, existing *page.Site, host, name string, checked bool, selectedRoot string) ([]FieldView, error) {
	pages, err := s.pages.ListPages(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("listing pages: %w", err)
	}
	options := make([]Option, 0, len(pages))
	for _, p := range pages {
		if page.IsRoot(&p) { // the hidden abstract root cannot be a site root
			continue
		}
		options = append(options, Option{Value: strconv.FormatUint(uint64(p.ID), 10), Label: p.Title})
	}
	if selectedRoot == "" && len(options) > 0 {
		selectedRoot = options[0].Value
	}
	for i := range options {
		options[i].Selected = options[i].Value == selectedRoot
	}
	return []FieldView{
		{Name: "hostname", Label: "Hostname", Kind: "text", Value: host, Required: true},
		{Name: "site_name", Label: "Site name", Kind: "text", Value: name},
		{Name: "root_page", Label: "Root page", Kind: "select", Options: options, Required: true, HelpText: "The page that serves / for this site."},
		{Name: "is_default_site", Label: "Default site", Kind: "checkbox", Checked: checked},
	}, nil
}

// apiSiteNewForm returns the site form fields for a new site.
func (s *Server) apiSiteNewForm(c *gin.Context) {
	fields, err := s.siteFormFields(c.Request.Context(), nil, "", "", false, "")
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"fields": fields})
}

// apiSiteGet returns the site form fields with the stored values.
func (s *Server) apiSiteGet(c *gin.Context) {
	id, ok := s.idParam(c)
	if !ok {
		return
	}
	site, err := s.pages.GetSite(c.Request.Context(), id)
	if err != nil {
		apiError(c, http.StatusNotFound, "site not found")
		return
	}
	fields, err := s.siteFormFields(c.Request.Context(), site, site.Hostname, site.SiteName, site.IsDefaultSite, strconv.FormatUint(uint64(site.RootPageID), 10))
	if err != nil {
		apiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "fields": fields})
}

// apiSiteNew creates a site.
func (s *Server) apiSiteNew(c *gin.Context) {
	site, err := s.siteFromBody(c)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.pages.CreateSite(c.Request.Context(), &site); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": site.ID})
}

// apiSiteUpdate saves a site (the port is never edited in the form).
func (s *Server) apiSiteUpdate(c *gin.Context) {
	id, ok := s.idParam(c)
	if !ok {
		return
	}
	existing, err := s.pages.GetSite(c.Request.Context(), id)
	if err != nil {
		apiError(c, http.StatusNotFound, "site not found")
		return
	}
	site, err := s.siteFromBody(c)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	site.ID = id
	site.Port = existing.Port // port is not edited in the form
	if err := s.pages.UpdateSite(c.Request.Context(), site); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Site saved"})
}

// apiSiteDelete removes a site.
func (s *Server) apiSiteDelete(c *gin.Context) {
	id, ok := s.idParam(c)
	if !ok {
		return
	}
	if err := s.pages.DeleteSite(c.Request.Context(), id); err != nil {
		apiError(c, http.StatusNotFound, "site not found")
		return
	}
	c.Status(http.StatusNoContent)
}

// siteFromBody reads and validates the site JSON body.
func (s *Server) siteFromBody(c *gin.Context) (page.Site, error) {
	var in struct {
		Hostname      string `json:"hostname"`
		SiteName      string `json:"site_name"`
		RootPage      string `json:"root_page"`
		IsDefaultSite bool   `json:"is_default_site"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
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
	if err := s.db.WithContext(c.Request.Context()).First(&root, uint(rootID)).Error; err != nil {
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
func (s *Server) idParam(c *gin.Context) (uint, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id == 0 {
		apiError(c, http.StatusBadRequest, "invalid site id")
		return 0, false
	}
	return uint(id), true
}

// apiSettings returns the settings overview: the locales, which Settings
// sections the signed-in user may open, and the ordered list of sub-sections
// (Sites, Groups, then every setting type that is not Direct) both the Settings
// page and the sidebar render.
func (s *Server) apiSettings(c *gin.Context) {
	sess := currentSession(c)
	canView := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermSettingsView))
	// The section is offered only when there is a log to read: a project that
	// turned auditing off (Config.DisableAudit) would otherwise be shown an
	// empty screen that looks like lost data.
	canAudit := sess != nil && (sess.Superuser || s.enforcer.HasPerm(rbac.UserKey(sess.UserID), rbac.PermAuditView)) && !s.auditOff
	c.JSON(http.StatusOK, gin.H{
		"locales":     strings.Join(s.catalog.Locales(), ", "),
		"show_sites":  canView,
		"show_groups": canView,
		"show_audit":  canAudit,
		"items":       s.settingsSections(canView),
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

// settingsSections builds the ordered Settings sub-sections: the two built-in
// screens first (Sites for users who may see them), then every registered
// setting type that is not Direct.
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
func (s *Server) apiSettingsTypes(c *gin.Context) {
	types := make([]gin.H, 0, len(setting.AllSettings()))
	for _, reg := range setting.AllSettings() {
		var icon interface{} = nil
		switch {
		case reg.Meta.DisableIcon:
			icon = ""
		case reg.Meta.Icon != "":
			icon = "/static/" + reg.Meta.Icon
		}
		types = append(types, gin.H{
			"table":        reg.Proto.TableName(),
			"display_name": reg.Proto.DisplayName(),
			"description":  reg.Meta.Description,
			"icon":         icon,
			"direct":       reg.Meta.Direct,
		})
	}
	c.JSON(http.StatusOK, gin.H{"types": types})
}

// apiDashboard returns the dashboard overview: counts, snippet totals, and
// the five most recent revisions.
func (s *Server) apiDashboard(c *gin.Context) {
	ctx := c.Request.Context()

	var livePages, images, documents int64
	_ = s.db.WithContext(ctx).Model(&page.BasePage{}).Where("live = ?", true).Count(&livePages).Error
	_ = s.db.WithContext(ctx).Model(media.NewImage()).Count(&images).Error
	_ = s.db.WithContext(ctx).Model(media.NewDocument()).Count(&documents).Error

	type snippetRow struct {
		Name  string `json:"name"`
		Count int64  `json:"count"`
	}
	rows := []snippetRow{} // non-nil so the JSON is [] when no snippets exist
	for _, reg := range snippet.AllSnippets() {
		if reg.Meta.Direct {
			continue // has its own sidebar entry; not part of the snippets directory
		}
		var n int64
		if err := s.db.WithContext(ctx).Model(reg.Proto).Count(&n).Error; err == nil {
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
		for _, r := range revs {
			row := revisionRow{PageID: r.ObjectID, CreatedBy: s.revisionAuthorName(ctx, r.CreatedBy), Status: s.revisionDisplayStatus(r), CreatedAt: r.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")}
			var p page.BasePage
			if err := s.db.WithContext(ctx).First(&p, r.ObjectID).Error; err == nil {
				row.Title = p.Title
				row.Path = string(p.Path)
			} else {
				row.Title = r.ContentType // object no longer resolvable (e.g. deleted page)
			}
			revRows = append(revRows, row)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"live_pages": livePages,
		"images":     images,
		"documents":  documents,
		"snippets":   rows,
		"revisions":  revRows,
	})
}
