package admin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
)

// The box is for finding something, not for browsing.
const (
	searchFew  = 4  // results of a section
	searchMost = 50 // or this many, if ?all= names it
	openedMost = 10
)

// searchSection has the results of one kind.
type searchSection struct {
	Name string `json:"name"` // "pages", "images", "documents", "snippets" or "settings"
	// Count is searchMost+1 if there are more than searchMost.
	Count   int            `json:"count"`
	Whole   bool           `json:"whole,omitempty"` // it was named in ?all=
	Results []searchResult `json:"results"`

	types []string
	best  float64 // the score of the first result
}

// searchResult is something that has a screen of its own.
type searchResult struct {
	Title string `json:"title"`
	// TypeLabel names the type for a reader: "Story", "Authors", "Image".
	TypeLabel string `json:"type_label"`
	// URL is the SPA-relative path of the object's edit screen.
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
	// Site is the name of a page's site, if there are several.
	Site string `json:"site,omitempty"`
	// Page says where a page is, and what visitors see of it.
	Page  *pageRow  `json:"page,omitempty"`
	Image *mediaRow `json:"image,omitempty"`

	id uint
}

// apiSearch answers the search box. The section with the best result comes first. Every account may search, but only what it
// may see. ?site= leaves out the pages of other sites, and ?all=images shows all images.
func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) {
	params, sections := r.URL.Query(), []searchSection{}
	q := strings.TrimSpace(params.Get("q"))
	if runes := []rune(q); len(runes) > 512 {
		q = string(runes[:512])
	}
	if q == "" {
		writeJSON(w, http.StatusOK, H{"q": q, "sections": sections})
		return
	}
	sites, err := s.Pages.SiteTrees(r.Context())
	if err != nil {
		s.fail(w, r, "reading the sites", err)
		return
	}
	opts := search.SearchOptions{Limit: searchMost + 1, Fuzzy: true}
	if i := slices.IndexFunc(sites, func(site page.SiteTree) bool { return site.ID == parseID(params.Get("site")) }); i >= 0 {
		opts.Site = sites[i]
	}
	for _, section := range s.searchable(r) {
		opts.ContentTypes = section.types
		hits, err := s.Search.Search(r.Context(), q, opts)
		if err != nil {
			s.fail(w, r, "search failed", err)
			return
		}
		if len(hits) == 0 {
			continue
		}
		section.Count, section.best, section.Whole = len(hits), hits[0].Score, slices.Contains(params["all"], section.Name)
		shown := searchFew
		if section.Whole {
			shown = searchMost
		}
		var rows []searchResult
		for _, hit := range hits[:min(shown, len(hits))] {
			label := strings.TrimPrefix(hit.TypeLabel, "Snippet: ")
			rows = append(rows, searchResult{Title: cmp.Or(hit.Title, label), TypeLabel: label, URL: resultRoute(hit), Snippet: hit.Snippet, id: hit.ID})
		}
		if err := s.nameSnippets(r.Context(), rows); err != nil {
			s.fail(w, r, "reading the names of the results", err)
			return
		}
		if section.Results, err = s.lookUp(r.Context(), rows); err != nil {
			s.fail(w, r, "reading the results", err)
			return
		}
		if len(section.Results) > 0 {
			sections = append(sections, section)
		}
	}
	slices.SortStableFunc(sections, func(a, b searchSection) int { return cmp.Compare(b.best, a.best) })
	writeJSON(w, http.StatusOK, H{"q": q, "sections": sections})
}

// apiOpened answers what is on the screens in ?at=, which the browser remembers as those that were opened last. It leaves out
// what is gone by now, or what the account may not see.
func (s *Server) apiOpened(w http.ResponseWriter, r *http.Request) {
	asked := r.URL.Query()["at"]
	var rows []searchResult
	for _, at := range asked[:min(openedMost, len(asked))] {
		row, err := s.onScreen(r, at)
		if err == nil {
			rows = append(rows, row)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.fail(w, r, "reading what was opened", err)
			return
		}
	}
	rows, err := s.lookUp(r.Context(), rows)
	if err != nil {
		s.fail(w, r, "reading what was opened", err)
		return
	}
	writeJSON(w, http.StatusOK, H{"results": rows})
}

func (s *Server) onScreen(r *http.Request, at string) (searchResult, error) {
	dir, last := path.Split(at)
	kind, table, _ := strings.Cut(strings.Trim(dir, "/"), "/")
	row := searchResult{URL: at, id: parseID(last)}
	switch {
	case kind == "pages" && s.can(r, rbac.PermPageView), kind == "media" && s.can(r, rbac.PermMediaView):
		return row, nil // and lookUp does the rest
	case kind == "documents" && s.can(r, rbac.PermMediaView):
		doc, err := s.Media.GetDocument(r.Context(), row.id)
		if err != nil {
			return row, err
		}
		row.Title, row.TypeLabel = doc.Title, "Document"
		return row, nil
	case kind == "snippets" && s.can(r, rbac.PermSnippetView):
		reg, ok := snippet.LookupSnippet(table)
		if !ok {
			break
		}
		inst, err := s.snippetInstance(r.Context(), reg, row.id)
		if err != nil {
			return row, err
		}
		row.Title, row.TypeLabel = cmp.Or(snippetTitle(reg, inst), reg.DisplayName), reg.DisplayName
		return row, nil
	}
	return row, gorm.ErrRecordNotFound
}

// nameSnippets is for snippets without a field for their name, which the index has under that of their type: they get the one from their list.
func (s *Server) nameSnippets(ctx context.Context, rows []searchResult) error {
	unnamed := map[string][]uint{}
	for _, row := range rows {
		if dir, table := path.Split(path.Dir(row.URL)); dir == "/snippets/" && row.Title == row.TypeLabel {
			unnamed[table] = append(unnamed[table], row.id)
		}
	}
	for table, ids := range unnamed {
		reg, ok := snippet.LookupSnippet(table)
		if !ok {
			continue
		}
		found := reflect.New(reflect.SliceOf(reflect.TypeOf(reg.New()).Elem()))
		if err := s.DB.WithContext(ctx).Where(ids).Find(found.Interface()).Error; err != nil {
			return err
		}
		for i := range found.Elem().Len() {
			inst := found.Elem().Index(i).Addr().Interface()
			at := slices.IndexFunc(rows, func(row searchResult) bool { return row.URL == fmt.Sprintf("/snippets/%s/%d", table, reg.ID(inst)) })
			rows[at].Title = cmp.Or(snippetTitle(reg, inst), rows[at].Title)
		}
	}
	return nil
}

// lookUp adds what a list says about a page or an image, and leaves out those that are gone by now.
func (s *Server) lookUp(ctx context.Context, rows []searchResult) ([]searchResult, error) {
	var pageIDs, imageIDs []uint
	for _, row := range rows {
		switch path.Dir(row.URL) {
		case "/pages":
			pageIDs = append(pageIDs, row.id)
		case "/media":
			imageIDs = append(imageIDs, row.id)
		}
	}
	sites, err := s.Pages.SiteTrees(ctx)
	if err != nil {
		return nil, err
	}
	pages, err := s.placedRows(ctx, pageIDs)
	if err == nil && len(pages) > 0 {
		err = errors.Join(s.addReviews(ctx, pages), s.addSchedules(ctx, pages))
	}
	var stored []media.Image
	if err == nil && len(imageIDs) > 0 {
		err = s.DB.WithContext(ctx).Model(media.NewImage()).Where("id IN ?", imageIDs).Find(&stored).Error
	}
	if err != nil {
		return nil, err
	}
	names, images, out := siteNames(sites), s.mediaRows(ctx, stored), []searchResult{}
	for _, row := range rows {
		switch path.Dir(row.URL) {
		case "/pages":
			i := slices.IndexFunc(pages, func(p pageRow) bool { return p.ID == row.id })
			if i < 0 {
				continue
			}
			row.Page, row.Title, row.TypeLabel = &pages[i], pages[i].Title, pages[i].TypeLabel
			if len(sites) > 1 {
				row.Site = names[pages[i].site]
			}
		case "/media":
			i := slices.IndexFunc(images, func(img mediaRow) bool { return img.ID == row.id })
			if i < 0 {
				continue
			}
			row.Image, row.Title, row.TypeLabel = &images[i], images[i].Title, "Image"
		}
		out = append(out, row)
	}
	return out, nil
}

// siteNames says what the sites are called, by ID. Sites that share a name go by their address.
func siteNames(sites []page.SiteTree) map[uint]string {
	used, names := map[string]int{}, make(map[uint]string, len(sites))
	for _, site := range sites {
		used[site.SiteName]++
	}
	for _, site := range sites {
		names[site.ID] = site.SiteName
		if site.SiteName == "" || used[site.SiteName] > 1 {
			names[site.ID] = site.Hostname
		}
	}
	return names
}

// searchable lists what the account may see and has a screen. Of several sections with equally good results the first comes
// first.
func (s *Server) searchable(r *http.Request) (sections []searchSection) {
	add := func(name string, types ...string) {
		if len(types) > 0 { // none would be all
			sections = append(sections, searchSection{Name: name, types: types})
		}
	}
	if s.can(r, rbac.PermPageView) {
		add("pages", page.PageTypesInRegistrationOrder()...)
	}
	if s.can(r, rbac.PermMediaView) {
		add("images", search.MediaImageKey)
		add("documents", search.MediaDocumentKey)
	}
	if s.can(r, rbac.PermSnippetView) {
		var types []string
		for _, reg := range snippet.AllSnippets() {
			types = append(types, search.SnippetKey(reg.Proto.TableName()))
		}
		add("snippets", types...)
	}
	if s.can(r, rbac.PermSettingsView) {
		var types []string
		for _, reg := range setting.AllSettings() {
			types = append(types, search.SettingKey(reg.Proto.TableName()))
		}
		add("settings", types...)
	}
	return sections
}

func resultRoute(hit search.SearchResult) string {
	id := fmt.Sprint(hit.ID)
	switch hit.ContentType {
	case search.MediaImageKey:
		return "/media/" + id
	case search.MediaDocumentKey:
		return "/documents/" + id
	}
	if table, ok := strings.CutPrefix(hit.ContentType, search.SnippetKey("")); ok {
		return "/snippets/" + table + "/" + id
	}
	if table, ok := strings.CutPrefix(hit.ContentType, search.SettingKey("")); ok {
		return "/settings/" + table
	}
	return "/pages/" + id
}
