package admin

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/redirect"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/usage"
)

// useRow is one thing that shows a record, with its screen in the admin.
type useRow struct {
	Title string `json:"title"`
	Type  string `json:"type"` // "Story", "Authors", "Image"
	URL   string `json:"url"`
	// The others are for pages. IsDraft is set when visitors do not see it there yet.
	IsPage  bool `json:"is_page,omitempty"`
	Live    bool `json:"live,omitempty"`
	IsDraft bool `json:"is_draft,omitempty"`
}

// order puts first what visitors see.
func (u useRow) order() int {
	switch {
	case u.Live && !u.IsDraft:
		return 0
	case u.IsPage:
		return 1
	}
	return 2
}

// mostUses is how many uses are named, and the admin turns their pages. The others are only counted.
const mostUses = 1000

// apiUses tells where the record :id is used. An empty kind is the snippet :table.
func (s *Server) apiUses(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind := kind
		if kind == "" {
			reg, ok := s.snippetReg(w, r)
			if !ok {
				return
			}
			kind = reg.Proto.TableName()
		}
		if id, ok := routeID(w, r, "record"); ok {
			s.writeUses(w, r, kind, id)
		}
	}
}

// apiPageUses tells what links to the pages ?ids=, for the question before all of them are deleted.
func (s *Server) apiPageUses(w http.ResponseWriter, r *http.Request) {
	ids := idsOf(r, "ids")
	if len(ids) > 200 {
		apiError(w, http.StatusBadRequest, "At most 200 pages can be asked about at once.")
		return
	}
	s.writeUses(w, r, "page", ids...)
}

func (s *Server) writeUses(w http.ResponseWriter, r *http.Request, kind string, ids ...uint) {
	uses, err := usage.Of(r.Context(), s.DB, kind, ids...)
	if err != nil {
		s.fail(w, r, "looking for uses", err)
		return
	}
	rows, hidden := []useRow{}, 0
	for _, use := range uses {
		if row, perm := useRowOf(use); s.can(r, perm) {
			rows = append(rows, row)
		} else {
			hidden++
		}
	}
	slices.SortFunc(rows, func(a, b useRow) int {
		return cmp.Or(cmp.Compare(a.order(), b.order()), cmp.Compare(a.Title, b.Title), cmp.Compare(a.URL, b.URL))
	})
	writeJSON(w, http.StatusOK, H{"uses": rows[:min(len(rows), mostUses)], "total": len(rows), "hidden": hidden})
}

// useRowOf returns the permission that one needs to see it, too.
func useRowOf(use usage.Use) (useRow, rbac.Perm) {
	switch row := use.Row.(type) {
	case *page.BasePage:
		return useRow{Title: row.Title, Type: page.TypeLabel(row.ContentType), URL: fmt.Sprintf("/pages/%d", use.ID), IsPage: true, Live: row.Live, IsDraft: use.IsDraft}, rbac.PermPageView
	case media.ImageModel:
		return useRow{Title: row.Base().Title, Type: "Image", URL: fmt.Sprintf("/media/%d", use.ID)}, rbac.PermMediaView
	case media.DocumentModel:
		return useRow{Title: row.Base().Title, Type: "Document", URL: fmt.Sprintf("/documents/%d", use.ID)}, rbac.PermMediaView
	case auth.UserModel:
		return useRow{Title: cmp.Or(displayName(row.Base()), row.Base().Email), Type: "Account", URL: fmt.Sprintf("/users/%d", use.ID)}, rbac.PermUserView
	case *redirect.Redirect:
		return useRow{Title: row.OldPath, Type: "Redirect", URL: fmt.Sprintf("/settings/redirects/%d", use.ID)}, rbac.PermSettingsView
	case setting.SettingInterface:
		if _, isSnippet := snippet.LookupSnippet(use.Kind); !isSnippet {
			return useRow{Title: row.DisplayName(), Type: "Setting", URL: "/settings/" + use.Kind}, rbac.PermSettingsView
		}
	}
	reg, _ := snippet.LookupSnippet(use.Kind)
	return useRow{Title: snippetTitle(reg, use.Row), Type: reg.DisplayName, URL: fmt.Sprintf("/snippets/%s/%d", use.Kind, use.ID)}, rbac.PermSnippetView
}
