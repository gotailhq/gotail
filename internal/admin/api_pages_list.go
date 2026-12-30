package admin

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/versioning"
)

type pageRow struct {
	ID                    uint   `json:"id"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	TypeLabel             string `json:"type_label"`
	URL                   string `json:"url,omitempty"`
	Link                  string `json:"link,omitempty"` // where visitors see it
	Live                  bool   `json:"live"`
	HasUnpublishedChanges bool   `json:"has_unpublished_changes,omitempty"`
	NumChild              int    `json:"numchild"`
	TakesPages            bool   `json:"takes_pages"` // some type may be placed below it
	// Location names the pages above it, set only in the flat listing.
	Location string `json:"location,omitempty"`
	Review   string `json:"review,omitempty"` // "waiting", or "rejected" when it was sent back
	// Schedule is filled in by addSchedules.
	Schedule *scheduleView `json:"schedule,omitempty"`
	Changed  *lastChange   `json:"changed,omitempty"` // filled in by addChanges

	site uint
}

// apiPagesList lists one level of the page tree: the children of parent_id, or the top
// level. With flat=true it lists every page instead, narrowed by types and live_only. With
// show it lists every page below parent_id that somebody looks for, see page.Show.
// For the move dialog, exclude leaves out pages with everything below them, and with
// child_type takes_pages is about that type alone.
func (s *Server) apiPagesList(w http.ResponseWriter, r *http.Request) {
	ctx, params := r.Context(), r.URL.Query()
	p := parseListPaging(r)
	root, err := s.Pages.EnsureAbstractRoot(ctx)
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	q := page.PageQuery{Search: p.Query, Show: page.Show(params.Get("show")), NoSubtree: p.Exclude, Limit: p.PerPage, Offset: (p.Page - 1) * p.PerPage}
	flat, section := params.Get("flat") == "true", root
	if flat {
		q.IDs, q.Live = p.IDs, params.Get("live_only") == "true"
		// The move dialog asks for the hidden root by id, to name the top level.
		if p.ID != 0 {
			q.IDs = []uint{p.ID}
		} else {
			q.NotIn = []uint{root.ID}
		}
		if types := params.Get("types"); types != "" {
			q.Types = strings.Split(types, ",")
		}
	} else {
		if parent := params.Get("parent_id"); parent != "" {
			id := parseID(parent)
			if id == 0 {
				apiError(w, http.StatusBadRequest, "invalid parent_id")
				return
			}
			if section, err = s.Pages.GetPage(ctx, id); err != nil {
				s.loadError(w, r, err, "page")
				return
			}
		}
		if q.Show == "" {
			q.ChildrenOf = section.Path
		} else {
			q.Below = section.Path
		}
	}
	pages, total, err := s.Pages.PageList(ctx, q)
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	child := params.Get("child_type")
	takesPages := func(contentType string) bool {
		types := page.ChildTypes(contentType)
		return len(types) > 0 && (child == "" || slices.Contains(types, child))
	}
	rows := make([]pageRow, len(pages))
	for i := range pages {
		rows[i] = s.rowOf(&pages[i])
		rows[i].TakesPages = takesPages(rows[i].Type)
	}
	if err := s.addReviews(ctx, rows); err != nil {
		s.fail(w, r, "listing the reviews", err)
		return
	}
	if err := s.addSchedules(ctx, rows); err != nil {
		s.fail(w, r, "listing the schedules", err)
		return
	}
	if err = s.addChanges(ctx, pages, rows); err == nil && q.ChildrenOf == "" {
		err = s.addLocations(ctx, pages, rows)
	}
	out := H{"rows": rows, "total": total, "page": p.Page, "per_page": effectivePerPage(p, total)}
	if err == nil && !flat {
		out["takes_pages"] = takesPages(section.ContentType)
		out["crumbs"], err = s.pageCrumbs(ctx, section)
	}
	if err != nil {
		s.fail(w, r, "listing pages", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// addChanges says who has saved each page last. Code of the project leaves no name.
func (s *Server) addChanges(ctx context.Context, pages []page.BasePage, rows []pageRow) error {
	var ids []uint
	for _, p := range pages {
		if p.LatestRevisionID != nil {
			ids = append(ids, *p.LatestRevisionID)
		}
	}
	var last []versioning.Revision
	if err := s.DB.WithContext(ctx).Select("id", "created_by", "created_at").Where("id IN ?", ids).Find(&last).Error; err != nil {
		return err
	}
	names, err := s.revisionAuthors(ctx, last)
	for i := range pages {
		rows[i].Changed = &lastChange{At: fmtTime(&pages[i].UpdatedAt)}
		for _, rev := range last {
			if id := pages[i].LatestRevisionID; id != nil && rev.ID == *id {
				rows[i].Changed = &lastChange{names[rev.CreatedBy], fmtTime(&rev.CreatedAt), rev.CreatedBy == accountID(ctx)}
			}
		}
	}
	return err
}

func (s *Server) rowOf(p *page.BasePage) pageRow {
	return pageRow{
		ID:                    p.ID,
		Title:                 p.Title,
		Type:                  p.ContentType,
		TypeLabel:             page.TypeLabel(p.ContentType),
		URL:                   p.URL(),
		Link:                  s.linkTo(p),
		Live:                  p.Live,
		HasUnpublishedChanges: p.HasUnpublishedChanges,
		NumChild:              p.NumChild,
		TakesPages:            len(page.ChildTypes(p.ContentType)) > 0,
		site:                  p.Site().ID,
	}
}

// linkTo is the address of p, with the host of the front end in front when that shows p elsewhere.
func (s *Server) linkTo(p *page.BasePage) string {
	at := p.URL()
	if s.PreviewURL == nil || !strings.HasPrefix(at, "/") || page.HasTemplate(p.ContentType) {
		return at
	}
	if front := s.PreviewURL(p); front.Host != "" {
		return front.Scheme + "://" + front.Host + at
	}
	return at
}

// placedRows returns the pages that are still there, in the order of ids, with their locations.
func (s *Server) placedRows(ctx context.Context, ids []uint) ([]pageRow, error) {
	pages, err := s.Pages.GetPages(ctx, ids)
	if err != nil {
		return nil, err
	}
	found, rows := []page.BasePage{}, []pageRow{}
	for _, id := range ids {
		if p, ok := pages[id]; ok {
			found, rows = append(found, p), append(rows, s.rowOf(&p))
		}
	}
	return rows, s.addLocations(ctx, found, rows)
}

func (s *Server) addLocations(ctx context.Context, pages []page.BasePage, rows []pageRow) error {
	var above []string
	for _, p := range pages {
		segments := p.Path.Segments()
		for depth := 2; depth < len(segments); depth++ {
			above = append(above, strings.Join(segments[:depth], "."))
		}
	}
	titles := map[string]string{}
	slices.Sort(above)
	for some := range slices.Chunk(slices.Compact(above), 1000) {
		var found []page.BasePage
		if err := s.DB.WithContext(ctx).Select("path", "title").Where("path IN ?", some).Find(&found).Error; err != nil {
			return err
		}
		for _, p := range found {
			titles[string(p.Path)] = p.Title
		}
	}
	for i, p := range pages {
		segments, names := p.Path.Segments(), []string(nil)
		for depth := 2; depth < len(segments); depth++ {
			names = append(names, titles[strings.Join(segments[:depth], ".")])
		}
		rows[i].Location = strings.Join(names, " › ")
	}
	return nil
}

// crumb is one breadcrumb item. URLs are relative to /admin.
type crumb struct {
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
}

// pageCrumbs is the trail from "Pages" to p, without the hidden root. Each crumb opens the
// list of the pages below it.
func (s *Server) pageCrumbs(ctx context.Context, p *page.BasePage) ([]crumb, error) {
	out := []crumb{{Label: "Pages", URL: "/pages"}}
	ancestors, err := s.Pages.GetAncestors(ctx, p)
	for _, a := range append(ancestors, *p) {
		if !page.IsRoot(&a) {
			out = append(out, crumb{Label: a.Title, URL: fmt.Sprintf("/pages?section=%d", a.ID)})
		}
	}
	return out, err
}
