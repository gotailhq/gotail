package admin

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gotailhq/gotail/core/audit"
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
	if !readJSON(w, r, &in) {
		return
	}
	action, ok := bulkPageActions[in.Action]
	if !ok {
		apiError(w, http.StatusBadRequest, "unknown action "+in.Action)
		return
	}
	// Four actions share this route, so the permission is checked here.
	if perm := bulkPagePerms[in.Action]; !s.can(r, perm) {
		s.refusePerm(w, r, perm)
		return
	}
	// Resolved once, before anything moves. No parent means the top level.
	var dest *page.BasePage
	if in.Action == "move" {
		if in.Parent == 0 {
			root, err := s.pages.EnsureAbstractRoot(r.Context())
			if err != nil {
				s.fail(w, r, "resolving the top level", err)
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
	// Each page is loaded when its turn comes: moving a parent changes the paths below it.
	for _, id := range dedupeIDs(in.IDs) {
		result := bulkPageResult{ID: id, Error: "page not found"}
		if base, obj, err := s.findPage(r.Context(), id); err == nil {
			result.Title = base.Title
			result.Message, err = action(s, r.Context(), obj, dest)
			result.OK, result.Error = err == nil, ""
			if err != nil {
				_, result.Error, _ = s.explain(r, in.Action+" page", err)
			}
		}
		s.recordBulk(r, "page."+in.Action, result)
		results = append(results, result)
	}
	writeJSON(w, http.StatusOK, H{"results": results})
}

// recordBulk writes the audit entry of one page of a bulk action.
func (s *Server) recordBulk(r *http.Request, action string, result bulkPageResult) {
	entry := audit.Entry{UserID: sessionUserID(r), Action: action, ObjectType: "page", ObjectID: &result.ID, Status: http.StatusOK}
	if result.OK {
		entry.Details = audit.Details(auditSummary(action, "page", result.Title, false), map[string]any{"result": result.Message})
	} else {
		entry.Status = http.StatusUnprocessableEntity
		entry.Details = audit.Details(auditSummary(action, "page", result.Title, true), map[string]any{"error": result.Error})
	}
	s.record(r, entry)
}

func publishPage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	if err := s.publish(ctx, obj); err != nil {
		return "", err
	}
	return "published", nil
}

func unpublishPage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	if err := s.unpublish(ctx, obj); err != nil {
		return "", err
	}
	return "unpublished", nil
}

func deletePage(s *Server, ctx context.Context, obj page.PageInterface, _ *page.BasePage) (string, error) {
	base := obj.GetBasePage()
	ids := append([]uint{base.ID}, s.subtreeIDs(ctx, obj)...)
	if err := s.pages.DeletePage(ctx, base, true); err != nil {
		return "", err
	}
	if s.redirects != nil {
		for _, id := range ids {
			if _, err := s.redirects.DeleteByPage(ctx, id); err != nil {
				s.logf("redirects: cleaning up after page %d: %v", id, err)
			}
		}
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
