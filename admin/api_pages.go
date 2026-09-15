package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gotailhq/gotail/core/page"
)

// pageRow is one row of the pages list: a page at the current level.
type pageRow struct {
	ID                    uint   `json:"id"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	URL                   string `json:"url,omitempty"`
	Live                  bool   `json:"live"`
	HasUnpublishedChanges bool  `json:"has_unpublished_changes,omitempty"`
	NumChild              int    `json:"numchild"`
}

// apiPagesList lists one level of the page tree: without parent_id the
// children of the (hidden) abstract root; with
// parent_id=ID that page's direct children. Rows with their own children get
// numchild > 0 so the SPA can offer a drill-down link.
//
// With flat=true it instead returns every page in the tree as simple rows
// (id, title, url), which is what chooser pickers need.
func (s *Server) apiPagesList(c *gin.Context) {
	ctx := c.Request.Context()

	if c.Query("flat") == "true" {
		p := parseListPaging(c)
		pages, err := s.pages.ListPages(ctx, "")
		if err != nil {
			apiError(c, http.StatusInternalServerError, "listing pages: "+err.Error())
			return
		}
		urlBase := page.Ltree(page.RootPath)
		if site, err := s.pages.FindDefaultSite(ctx); err == nil {
			if root, err2 := s.pages.GetPage(ctx, site.RootPageID); err2 == nil {
				urlBase = root.Path
			}
		}
		rows := make([]pageRow, 0, len(pages))
		for i := range pages {
			pg := &pages[i]
			if p.ID != 0 && pg.ID != p.ID {
				continue
			}
			if p.Query != "" && !strings.Contains(strings.ToLower(pg.Title), strings.ToLower(p.Query)) {
				continue
			}
			rows = append(rows, pageRow{
				ID:    pg.ID,
				Title: pg.Title,
				Type:  pg.ContentType,
				URL:   page.RelativeURL(urlBase, pg.Path),
				Live:  pg.Live,
			})
		}
		total, start, end := slicePage(rows, p)
		c.JSON(http.StatusOK, gin.H{
			"rows":     rows[start:end],
			"total":    total,
			"page":     p.Page,
			"per_page": effectivePerPage(p, total),
		})
		return
	}

	var section *page.BasePage
	if q := c.Query("parent_id"); q != "" {
		id, err := strconv.ParseUint(q, 10, 64)
		if err != nil || id == 0 {
			apiError(c, http.StatusBadRequest, "invalid parent_id")
			return
		}
		var p page.BasePage
		if err := s.db.WithContext(ctx).First(&p, id).Error; err != nil {
			apiError(c, http.StatusNotFound, "page not found")
			return
		}
		section = &p
	}

	// Public URLs are relative to the default site's root page; fall back to
	// the tree root when no site exists.
	urlBase := page.Ltree(page.RootPath)
	if site, err := s.pages.FindDefaultSite(ctx); err == nil {
		if root, err2 := s.pages.GetPage(ctx, site.RootPageID); err2 == nil {
			urlBase = root.Path
		}
	}

	var children []page.BasePage
	var err error
	if section != nil {
		children, err = s.pages.GetChildren(ctx, section)
	} else {
		var root page.BasePage
		if err = s.db.WithContext(ctx).Where("path = ?", page.RootPath).First(&root).Error; err == nil {
			children, err = s.pages.GetChildren(ctx, &root)
		}
	}
	if err != nil {
		apiError(c, http.StatusInternalServerError, "listing pages: "+err.Error())
		return
	}

	rows := make([]pageRow, 0, len(children))
	for i := range children {
		p := &children[i]
		rows = append(rows, pageRow{
			ID:                    p.ID,
			Title:                 p.Title,
			Type:                  p.ContentType,
			URL:                   page.RelativeURL(urlBase, p.Path),
			Live:                  p.Live,
			HasUnpublishedChanges: p.HasUnpublishedChanges,
			NumChild:              p.NumChild,
		})
	}

	crumbs := []crumb{{Label: "Pages"}}
	if section != nil {
		segs := section.Path.Segments()
		for i := 2; i < len(segs); i++ { // segs[0] is the hidden abstract root
			var a page.BasePage
			if err := s.db.WithContext(ctx).Where("path = ?", strings.Join(segs[:i], ".")).First(&a).Error; err == nil {
				crumbs = append(crumbs, crumb{Label: a.Title, URL: "/pages?section=" + strconv.FormatUint(uint64(a.ID), 10)})
			}
		}
		crumbs = append(crumbs, crumb{Label: section.Title})
	}
	if n := len(crumbs); n > 0 {
		crumbs[n-1].Last = true
	}

	c.JSON(http.StatusOK, gin.H{"rows": rows, "crumbs": crumbs})
}

// apiPageNewForm returns the create form: parent select, page-type select,
// title and slug.
func (s *Server) apiPageNewForm(c *gin.Context) {
	ctx := c.Request.Context()
	pages, err := s.pages.ListPages(ctx, "")
	if err != nil {
		apiError(c, http.StatusInternalServerError, "listing pages: "+err.Error())
		return
	}
	parents := make([]Option, 0, len(pages))
	for _, p := range pages {
		parents = append(parents, Option{Value: strconv.FormatUint(uint64(p.ID), 10), Label: p.Title})
	}
	types := creatablePageTypes()
	typeOptions := make([]Option, 0, len(types))
	for _, t := range types {
		typeOptions = append(typeOptions, Option{Value: t, Label: t})
	}
	if len(parents) > 0 {
		parents[0].Selected = true
	}
	if len(typeOptions) > 0 {
		typeOptions[0].Selected = true
	}
	c.JSON(http.StatusOK, gin.H{"fields": []FieldView{
		{Name: "parent", Label: "Parent page", Kind: "select", Options: parents, Required: true},
		{Name: "content_type", Label: "Page type", Kind: "select", Options: typeOptions, Required: true},
		{Name: "title", Label: "Title", Kind: "text", Required: true},
		{Name: "slug", Label: "Slug", Kind: "text", HelpText: "Lowercase letters, digits, hyphens and underscores.", Required: true},
	}})
}

// apiPageNew creates a page under the given parent with the given type.
func (s *Server) apiPageNew(c *gin.Context) {
	var in struct {
		Parent      string `json:"parent"`
		ContentType string `json:"content_type"`
		Title       string `json:"title"`
		Slug        string `json:"slug"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Slug = strings.TrimSpace(in.Slug)
	parentID, err := strconv.Atoi(in.Parent)
	if err != nil || parentID == 0 || in.ContentType == "" || in.Title == "" || in.Slug == "" {
		apiError(c, http.StatusBadRequest, "Parent, page type, title and slug are required.")
		return
	}
	if in.ContentType == page.RootPageContentType {
		apiError(c, http.StatusBadRequest, "The root page type cannot be created.")
		return
	}
	ctx := c.Request.Context()
	var parent page.BasePage
	if err := s.db.WithContext(ctx).First(&parent, uint(parentID)).Error; err != nil {
		apiError(c, http.StatusBadRequest, "Unknown parent page.")
		return
	}
	p, err := page.NewPageInstance(in.ContentType)
	if err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	base := p.GetBasePage()
	base.Title = in.Title
	base.Slug = in.Slug
	if err := s.pages.CreatePage(ctx, &parent, p); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if sess := currentSession(c); sess != nil {
		status := "draft"
		if p.GetBasePage().Live {
			status = "published"
		}
		s.recordPageRevision(ctx, p, sess.UserID, "Created", status)
	}
	c.JSON(http.StatusCreated, gin.H{"id": base.ID})
}

// apiPageGet returns the edit view: page metadata (breadcrumbs, live state)
// and the full field list with current values.
func (s *Server) apiPageGet(c *gin.Context) {
	base, obj, ok := s.loadPage(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"page": gin.H{
			"id":                      base.ID,
			"path":                    string(base.Path),
			"live":                    base.Live,
			"has_unpublished_changes": base.HasUnpublishedChanges,
			"breadcrumbs":             s.pageBreadcrumbs(c.Request.Context(), base),
		},
		"fields": pageFormFields(obj),
	})
}

// apiPageUpdate saves the draft: title/slug/SEO plus the content-type
// specific fields, submitted as raw form values keyed by field name.
func (s *Server) apiPageUpdate(c *gin.Context) {
	_, obj, ok := s.loadPage(c)
	if !ok {
		return
	}
	var vals map[string]string
	if err := c.ShouldBindJSON(&vals); err != nil {
		apiError(c, http.StatusBadRequest, "invalid JSON body")
		return
	}
	b := obj.GetBasePage()
	b.Title = strings.TrimSpace(vals["title"])
	b.Slug = strings.TrimSpace(vals["slug"])
	b.MetaTitle = vals["meta_title"]
	b.MetaDescription = vals["meta_description"]

	// Content-type-specific fields, applied to the same object that SavePage
	// persists (the embedded BasePage above is its live copy).
	v := reflectValueOf(obj)
	for i := 0; i < v.NumField(); i++ {
		f := v.Type().Field(i)
		if !f.IsExported() || f.Anonymous || skipFieldNames[f.Name] {
			continue
		}
		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" && tag != "-" {
			name = tag
		}
		form := vals[name]
		if isRequiredField(f) && form == "" {
			apiError(c, http.StatusBadRequest, fmt.Sprintf("field %s is required", f.Name))
			return
		}
		fv := v.Field(i)
		kind, _, _, _ := describeField(f, fv)
		var min, max *float64
		if kind == kindNumber || kind == kindFloat {
			min, max, _ = numberParams(f)
		}
		if err := setFieldValue(fv, kind, form, min, max); err != nil {
			apiError(c, http.StatusBadRequest, fmt.Sprintf("Field %s: %v", f.Name, err))
			return
		}
	}

	if err := s.pages.SavePage(c.Request.Context(), obj); err != nil {
		apiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if sess := currentSession(c); sess != nil {
		status := "draft"
		if obj.GetBasePage().Live {
			// Saving on top of a live page: the page was published when this
			// revision was made.
			status = "published + draft"
		}
		s.recordPageRevision(c.Request.Context(), obj, sess.UserID, "Draft saved", status)
	}
	c.JSON(http.StatusOK, gin.H{"message": "Draft saved"})
}

// apiPagePublish publishes the current draft as live.
func (s *Server) apiPagePublish(c *gin.Context) {
	_, obj, ok := s.loadPage(c)
	if !ok {
		return
	}
	if err := s.pages.Publish(c.Request.Context(), obj); err != nil {
		apiError(c, http.StatusInternalServerError, "publish: "+err.Error())
		return
	}
	s.markLatestRevisionPublished(c.Request.Context(), obj)
	c.JSON(http.StatusOK, gin.H{"message": "Page published"})
}

// apiPageUnpublish takes the live page back to draft state.
func (s *Server) apiPageUnpublish(c *gin.Context) {
	_, obj, ok := s.loadPage(c)
	if !ok {
		return
	}
	if err := s.pages.Unpublish(c.Request.Context(), obj); err != nil {
		apiError(c, http.StatusInternalServerError, "unpublish: "+err.Error())
		return
	}
	if sess := currentSession(c); sess != nil {
		s.recordPageRevision(c.Request.Context(), obj, sess.UserID, "Unpublished", "unpublished")
	}
	c.JSON(http.StatusOK, gin.H{"message": "Page unpublished"})
}

// apiPageDelete removes the page and its subtree.
func (s *Server) apiPageDelete(c *gin.Context) {
	base, _, ok := s.loadPage(c)
	if !ok {
		return
	}
	if err := s.pages.DeletePage(c.Request.Context(), base, true); err != nil {
		apiError(c, http.StatusInternalServerError, "delete: "+err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
