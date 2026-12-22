package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gotailhq/gotail/core/rbac"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

// searchLimit caps an answer: the box is for finding something, not for browsing.
const (
	searchLimit    = 20
	searchMaxLimit = 50
	// searchOverfetch reads extra candidates, because the permission filter drops some.
	searchOverfetch = 4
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

// apiSearch answers the search box. Every account may search, but results are filtered by
// view permission here, because a link is not a permission check.
func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request) {
	if s.search == nil {
		apiError(w, http.StatusNotFound, "search is not available")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, H{"q": "", "count": 0, "results": []searchResult{}})
		return
	}
	limit := searchLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, searchMaxLimit)
		}
	}

	hits, err := s.search.Backend().Search(r.Context(), q, search.SearchOptions{
		Limit: limit * searchOverfetch,
		Fuzzy: true,
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, "search failed: "+err.Error())
		return
	}

	perms := s.searchPermissions(r)
	out := make([]searchResult, 0, min(limit, len(hits)))
	for _, hit := range hits {
		if len(out) == limit {
			break
		}
		perm, ok := s.resultPermission(hit)
		if !ok || !perms[perm] {
			continue
		}
		url, ok := s.resultRoute(hit)
		if !ok {
			continue
		}
		live := true
		if perm == rbac.PermPageView {
			live = hit.Live
		}
		out = append(out, searchResult{
			Type:      hit.ContentType,
			TypeLabel: s.resultTypeLabel(hit),
			ID:        hit.ID,
			Title:     hit.Title,
			URL:       url,
			Live:      live,
			Snippet:   hit.Snippet,
		})
	}
	writeJSON(w, http.StatusOK, H{"q": q, "count": len(out), "results": out})
}

// searchPermissions returns which of the sections' view permissions the account holds.
func (s *Server) searchPermissions(r *http.Request) map[rbac.Perm]bool {
	sess := currentSession(r)
	out := map[rbac.Perm]bool{
		rbac.PermPageView:     false,
		rbac.PermSnippetView:  false,
		rbac.PermMediaView:    false,
		rbac.PermSettingsView: false,
	}
	if sess == nil {
		return out
	}
	if sess.Superuser {
		for k := range out {
			out[k] = true
		}
		return out
	}
	key := rbac.UserKey(sess.UserID)
	for k := range out {
		out[k] = s.enforcer.HasPerm(key, k)
	}
	return out
}

// resultPermission is the permission the section a result belongs to requires.
func (s *Server) resultPermission(hit search.SearchResult) (rbac.Perm, bool) {
	switch {
	case isPageType(hit.ContentType):
		return rbac.PermPageView, true
	case hit.ContentType == search.MediaImageKey, hit.ContentType == search.MediaDocumentKey:
		return rbac.PermMediaView, true
	}
	if _, ok := strings.CutPrefix(hit.ContentType, "snippet:"); ok {
		return rbac.PermSnippetView, true
	}
	if _, ok := strings.CutPrefix(hit.ContentType, "setting:"); ok {
		return rbac.PermSettingsView, true
	}
	return "", false
}

// resultRoute is the SPA path that opens a result, or false when it has no screen. The
// index may still hold rows of a type that is no longer registered.
func (s *Server) resultRoute(hit search.SearchResult) (string, bool) {
	id := strconv.FormatUint(uint64(hit.ID), 10)
	switch {
	case isPageType(hit.ContentType):
		return "/pages/" + id, true
	case hit.ContentType == search.MediaImageKey:
		return "/media/" + id, true
	case hit.ContentType == search.MediaDocumentKey:
		return "/documents/" + id, true
	}
	if table, ok := strings.CutPrefix(hit.ContentType, "snippet:"); ok {
		if _, ok := snippet.LookupSnippet(table); !ok {
			return "", false
		}
		return "/snippets/" + table + "/" + id, true
	}
	if table, ok := strings.CutPrefix(hit.ContentType, "setting:"); ok {
		if _, ok := setting.LookupSetting(table); !ok {
			return "", false
		}
		return "/settings/" + table, true
	}
	return "", false
}

// resultTypeLabel is the type's name for a reader.
func (s *Server) resultTypeLabel(hit search.SearchResult) string {
	if hit.TypeLabel != "" {
		return hit.TypeLabel
	}
	// Content that a project indexed itself may have no label.
	switch {
	case isPageType(hit.ContentType):
		return "Page"
	case hit.ContentType == search.MediaImageKey:
		return "Image"
	case hit.ContentType == search.MediaDocumentKey:
		return "Document"
	}
	if table, ok := strings.CutPrefix(hit.ContentType, "snippet:"); ok {
		return "Snippet: " + table
	}
	if table, ok := strings.CutPrefix(hit.ContentType, "setting:"); ok {
		return "Setting: " + table
	}
	return hit.ContentType
}

// isPageType reports whether an indexed content type is a page's: it has a dot, and none
// of the prefixes of the other kinds.
func isPageType(contentType string) bool {
	if contentType == "" || !strings.Contains(contentType, ".") {
		return false
	}
	return !strings.HasPrefix(contentType, "snippet:") &&
		!strings.HasPrefix(contentType, "setting:") &&
		!strings.HasPrefix(contentType, "media:")
}
