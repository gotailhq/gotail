package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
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
}

// apiSearch answers the search box. Every account may search, but only what it may see.
func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) {
	if s.search == nil {
		apiError(w, http.StatusNotFound, "search is not available")
		return
	}
	q, types := strings.TrimSpace(r.URL.Query().Get("q")), s.searchableTypes(r)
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
	hits, err := s.search.Search(r.Context(), q, search.SearchOptions{ContentTypes: types, Limit: limit, Fuzzy: true})
	if err != nil {
		s.fail(w, r, "search failed", err)
		return
	}
	out := make([]searchResult, 0, len(hits))
	for _, hit := range hits {
		out = append(out, searchResult{
			Type:      hit.ContentType,
			TypeLabel: hit.TypeLabel,
			ID:        hit.ID,
			Title:     hit.Title,
			URL:       resultRoute(hit),
			Live:      hit.Live || !hit.Page,
			Snippet:   hit.Snippet,
		})
	}
	writeJSON(w, http.StatusOK, H{"q": q, "count": len(out), "results": out})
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
	id := strconv.FormatUint(uint64(hit.ID), 10)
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
