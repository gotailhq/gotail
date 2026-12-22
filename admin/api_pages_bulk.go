package admin

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/rbac"
)

// bulkPageIn is the body of a bulk action.
type bulkPageIn struct {
	Action string `json:"action"`
	IDs    []uint `json:"ids"`
	Parent uint   `json:"parent"`
}

// bulkPageResult is one page's outcome. A refusal does not stop the others.
type bulkPageResult struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

// bulkPageActions is what each action does. Each one needs an entry in bulkPagePerms.
var bulkPageActions = map[string]func(*Server, context.Context, page.PageInterface, *page.BasePage) (string, error){
	"publish":   publishPage,
	"unpublish": unpublishPage,
	"delete":    deletePage,
	"move":      movePage,
}

// bulkPagePerms is the permission each bulk action needs.
var bulkPagePerms = map[string]rbac.Perm{
	"publish":   rbac.PermPagePublish,
	"unpublish": rbac.PermPageUnpublish,
	"delete":    rbac.PermPageDelete,
	"move":      rbac.PermPageMove,
}

// apiPagesBulk applies one action to several pages.
func (s *Server) apiPagesBulk(w http.ResponseWriter, r *http.Request) {
	var in bulkPageIn
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	action, ok := bulkPageActions[in.Action]
	if !ok {
		apiError(w, http.StatusBadRequest, "unknown action "+in.Action)
		return
	}
	// Four actions share this route, so the permission is checked here. The superuser
	// flag comes first, because the enforcer does not know about it.
	sess := currentSession(r)
	if sess == nil || (!sess.Superuser && !s.enforcer.HasPerm(rbac.UserKey(sess.UserID), bulkPagePerms[in.Action])) {
		apiError(w, http.StatusForbidden, "permission denied")
		return
	}
	// Resolved once, before anything moves. No parent means the top level.
	var dest *page.BasePage
	if in.Action == "move" {
		if in.Parent == 0 {
			root, err := s.pages.EnsureAbstractRoot(r.Context())
			if err != nil {
				apiError(w, http.StatusInternalServerError, "resolving the top level: "+err.Error())
				return
			}
			dest = root
		} else {
			parent, _, err := s.findPage(r.Context(), in.Parent)
			if err != nil {
				apiError(w, http.StatusBadRequest, "destination page not found")
				return
			}
			dest = parent
		}
	}

	results := make([]bulkPageResult, 0, len(in.IDs))
	ids := dedupeIDs(in.IDs)
	if in.Action == "move" {
		writeJSON(w, http.StatusOK, H{"results": movePages(s, r.Context(), ids, dest)})
		return
	}
	for _, id := range ids {
		base, obj, err := s.findPage(r.Context(), id)
		if err != nil {
			results = append(results, bulkPageResult{ID: id, Error: "page not found"})
			continue
		}
		message, err := action(s, r.Context(), obj, dest)
		if err != nil {
			results = append(results, bulkPageResult{ID: id, Title: base.Title, Error: err.Error()})
			continue
		}
		results = append(results, bulkPageResult{ID: id, Title: base.Title, OK: true, Message: message})
	}
	writeJSON(w, http.StatusOK, H{"results": results})
}

// movePages moves the pages under one destination. Each is loaded when its turn comes,
// because moving a parent changes the paths below it.
func movePages(s *Server, ctx context.Context, ids []uint, dest *page.BasePage) []bulkPageResult {
	results := make([]bulkPageResult, 0, len(ids))
	for _, id := range ids {
		base, obj, err := s.findPage(ctx, id)
		if err != nil {
			results = append(results, bulkPageResult{ID: id, Error: "page not found"})
			continue
		}
		message, err := movePage(s, ctx, obj, dest)
		if err != nil {
			results = append(results, bulkPageResult{ID: id, Title: base.Title, Error: err.Error()})
			continue
		}
		results = append(results, bulkPageResult{ID: id, Title: base.Title, OK: true, Message: message})
	}
	return results
}

func publishPage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	if err := s.pages.Publish(ctx, obj); err != nil {
		return "", err
	}
	s.markLatestRevisionPublished(ctx, obj)
	return "published", nil
}

func unpublishPage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	if err := s.pages.Unpublish(ctx, obj); err != nil {
		return "", err
	}
	return "unpublished", nil
}

func deletePage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	base := obj.GetBasePage()
	if s.redirects != nil {
		for _, id := range append([]uint{base.ID}, s.subtreeIDs(ctx, obj)...) {
			if _, err := s.redirects.DeleteByPage(ctx, id); err != nil {
				s.logf("redirects: cleaning up after page %d: %v", id, err)
			}
		}
	}
	if err := s.pages.DeletePage(ctx, base, true); err != nil {
		return "", err
	}
	return "deleted", nil
}

func movePage(s *Server, ctx context.Context, obj page.PageInterface, dest *page.BasePage) (string, error) {
	if dest == nil {
		return "", fmt.Errorf("a destination is required")
	}
	if err := s.pages.MovePage(ctx, obj.GetBasePage(), dest); err != nil {
		return "", err
	}
	if page.IsRoot(dest) {
		return "moved to the top level", nil
	}
	return "moved under " + dest.Title, nil
}

// dedupeIDs keeps the first mention of each page.
func dedupeIDs(ids []uint) []uint {
	seen := make(map[uint]bool, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id != 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
