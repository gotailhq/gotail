package admin

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
)

// searchLimit caps an answer: the box is for finding something, not for browsing.
const (
	searchLimit    = 20
	searchMaxLimit = 50
)

// searchResult is one row of the answer.
type searchResult struct {
	Type string `json:"type"`
	// TypeLabel names the type for a reader: "Page", "Snippet: Authors".
	TypeLabel string `json:"type_label"`
	ID        uint   `json:"id"`
	Title     string `json:"title"`
	// URL is the SPA-relative path of the object's edit screen.
	URL string `json:"url"`
	// Live is a page's publish state, and always true for other types.
	Live    bool   `json:"live"`
	Snippet string `json:"snippet,omitempty"`
	// Site is the name of a page's site, if there are several.
	Site string `json:"site,omitempty"`
}

// apiSearch answers the search box. Every account may search, but only what it may see. ?site=
// leaves out the pages of other sites.
func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) {
	q, types := strings.TrimSpace(r.URL.Query().Get("q")), s.searchableTypes(r)
	if runes := []rune(q); len(runes) > 512 {
		q = string(runes[:512])
	}
	if q == "" || len(types) == 0 {
		writeJSON(w, http.StatusOK, H{"q": q, "count": 0, "results": []searchResult{}})
		return
	}
	limit := searchLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, searchMaxLimit)
		}
	}
	sites, err := s.Pages.SiteTrees(r.Context())
	if err != nil {
		s.fail(w, r, "reading the sites", err)
		return
	}
	opts := search.SearchOptions{ContentTypes: types, Limit: limit, Fuzzy: true}
	if i := slices.IndexFunc(sites, func(site page.SiteTree) bool { return site.ID == parseID(r.URL.Query().Get("site")) }); i >= 0 {
		opts.Site = sites[i]
	}
	hits, err := s.Search.Search(r.Context(), q, opts)
	if err != nil {
		s.fail(w, r, "search failed", err)
		return
	}
	names, out := siteNames(sites), make([]searchResult, 0, len(hits))
	for _, hit := range hits {
		row := searchResult{
			Type:      hit.ContentType,
			TypeLabel: hit.TypeLabel,
			ID:        hit.ID,
			Title:     hit.Title,
			URL:       resultRoute(hit),
			Live:      hit.Live || !hit.Page,
			Snippet:   hit.Snippet,
		}
		if len(sites) > 1 {
			row.Site = names[hit.Site.ID]
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, H{"q": q, "count": len(out), "results": out})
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

// searchableTypes lists the kinds of content that the account may see and that have a screen.
func (s *Server) searchableTypes(r *http.Request) []string {
	var types []string
	if s.can(r, rbac.PermPageView) {
		types = append(types, page.PageTypesInRegistrationOrder()...)
	}
	if s.can(r, rbac.PermMediaView) {
		types = append(types, search.MediaImageKey, search.MediaDocumentKey)
	}
	if s.can(r, rbac.PermSnippetView) {
		for _, reg := range snippet.AllSnippets() {
			types = append(types, search.SnippetKey(reg.Proto.TableName()))
		}
	}
	if s.can(r, rbac.PermSettingsView) {
		for _, reg := range setting.AllSettings() {
			types = append(types, search.SettingKey(reg.Proto.TableName()))
		}
	}
	return types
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
