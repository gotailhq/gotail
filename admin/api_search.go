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

// The admin's search box: one query over everything content-ish.
//
// It searches the index rather than each section in turn, which is what lets one
// box find a page, a snippet, an image and a setting at once — those live in
// different tables with different columns, and a page's body is JSON besides.
// core/search owns the index and the words in it; this file owns the parts that
// are the admin's: what a result links to, and who may be shown it.

// searchLimit caps an answer. A search box is for finding something you already
// have in mind rather than for browsing, so the best twenty matches beat a paged
// list — and a bound keeps one keystroke from scanning everything.
const (
	searchLimit    = 20
	searchMaxLimit = 50
	// searchOverfetch reads more candidates than results are wanted, because
	// the permission filter below drops some: asking for exactly the limit
	// would under-fill a list that has matches further down.
	searchOverfetch = 4
)

// searchResult is one row of the answer.
type searchResult struct {
	Type string `json:"type"`
	// TypeLabel names the type for a reader ("Page", "Snippet: Authors"), so
	// the SPA never has to map content types to words.
	TypeLabel string `json:"type_label"`
	ID        uint   `json:"id"`
	Title     string `json:"title"`
	// URL is the SPA-relative path of the object's edit screen.
	URL string `json:"url"`
	// Live is a page's publish state. Every other type reports true, so a
	// result list can show a draft marker for `live: false` without knowing
	// which types have the concept.
	Live    bool   `json:"live"`
	Snippet string `json:"snippet,omitempty"`
}

// apiSearch answers the search box.
//
// Every signed-in account may search; what it may find is decided per object, by
// the same permissions that decide which sidebar sections it sees. An account
// without media:view gets no images back — not a result that refuses to open
// when clicked. Since the link is not a permission check, the filtering has to
// happen here.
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
			continue // a registered type with no screen to open it on
		}
		live := true
		if perm == rbac.PermPageView {
			// Only a page has a publish state; every other result is what it is.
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

// searchPermissions returns the permissions the signed-in account holds, keyed
// so a result's section can be looked up once per request rather than per hit.
// A superuser holds everything, which is what lets one map serve every section.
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

// resultRoute is the SPA path that opens a result, or false when the type has no
// screen. The index stores the public URL; a result list needs the admin one,
// which is why this mapping exists rather than a second URL being indexed.
//
// The registries are consulted rather than the string being trusted: a row left
// behind by a snippet type the project has since unregistered must not offer a
// link to a screen that no longer exists.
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

// resultTypeLabel is the type's name for a reader: what the result row says the
// thing is.
func (s *Server) resultTypeLabel(hit search.SearchResult) string {
	if hit.TypeLabel != "" {
		return hit.TypeLabel
	}
	// A row without one: written before the label existed, or by a project that
	// indexed its own content. Say something honest rather than nothing.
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

// isPageType reports whether a indexed content type is a page's. A page is filed
// under its own content type, and every one of the framework's synthetic types
// carries a dot; snippets, media and settings are filed under a prefixed key, so
// what is left is a page.
func isPageType(contentType string) bool {
	if contentType == "" || !strings.Contains(contentType, ".") {
		return false
	}
	return !strings.HasPrefix(contentType, "snippet:") &&
		!strings.HasPrefix(contentType, "setting:") &&
		!strings.HasPrefix(contentType, "media:")
}
