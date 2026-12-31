package admin

import (
	"fmt"
	"net/http"

	"gotail.org/core/audit"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/trash"
)

// bulkPageIn is the body of a bulk action.
type bulkPageIn struct {
	Action string `json:"action"`
	IDs    []uint `json:"ids"`
	Parent uint   `json:"parent"`
}

// maxBulkPages keeps one request's loop, audit writes and database lookups bounded.
const maxBulkPages = 200

// bulkPageResult is one page's outcome. A refusal does not stop the others.
type bulkPageResult struct {
	ID      uint   `json:"id"`
	Title   string `json:"title"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
	Trashed uint   `json:"trashed,omitempty"` // the entry in the trash
	// Unscheduled is when the page was going to go live before this.
	Unscheduled string `json:"unscheduled,omitempty"`
}

// bulkPageActions is what can be done to several pages at once: the permission it takes, the
// word for a page that it was done to, and the function that does it.
var bulkPageActions = map[string]struct {
	perm rbac.Perm
	done string
	do   func(s *Server, r *http.Request, p page.PageInterface, dest *page.BasePage) error
}{
	"publish": {rbac.PermPagePublish, "published", func(s *Server, r *http.Request, p page.PageInterface, _ *page.BasePage) error {
		return s.publish(r, p)
	}},
	"unpublish": {rbac.PermPageUnpublish, "unpublished", func(s *Server, r *http.Request, p page.PageInterface, _ *page.BasePage) error {
		return s.unpublish(r.Context(), p)
	}},
	"delete": {rbac.PermPageDelete, "deleted", func(s *Server, r *http.Request, p page.PageInterface, _ *page.BasePage) error {
		return s.Pages.DeletePage(r.Context(), p.GetBasePage(), true)
	}},
	"duplicate": {rbac.PermPageCreate, "duplicated", func(s *Server, r *http.Request, p page.PageInterface, _ *page.BasePage) error {
		_, err := s.duplicate(r.Context(), p)
		return err
	}},
	"move": {rbac.PermPageMove, "moved", func(s *Server, r *http.Request, p page.PageInterface, dest *page.BasePage) error {
		return s.Pages.MovePage(r.Context(), p.GetBasePage(), dest)
	}},
}

// apiPagesBulk applies one action to several pages.
func (s *Server) apiPagesBulk(w http.ResponseWriter, r *http.Request) {
	var in bulkPageIn
	if !s.readJSON(w, r, &in) {
		return
	}
	if len(in.IDs) > maxBulkPages {
		apiError(w, http.StatusBadRequest, fmt.Sprintf("A bulk action can touch at most %d pages.", maxBulkPages))
		return
	}
	action, ok := bulkPageActions[in.Action]
	if !ok {
		apiError(w, http.StatusBadRequest, "unknown action "+in.Action)
		return
	}
	// These actions share a route, so the permission is checked here.
	if !s.can(r, action.perm) {
		s.refusePerm(w, r, action.perm)
		return
	}
	// Resolved once, before anything moves. No parent means the top level.
	var dest *page.BasePage
	done := action.done
	if in.Action == "move" {
		var err error
		if in.Parent == 0 {
			done = "moved to the top level"
			dest, err = s.Pages.EnsureAbstractRoot(r.Context())
		} else if dest, _, err = s.findPage(r.Context(), in.Parent); err == nil {
			done = "moved under " + dest.Title
		}
		if err != nil {
			s.loadError(w, r, err, "destination page")
			return
		}
	}

	var before map[uint]page.BasePage
	if in.Action == "delete" {
		var err error
		if before, err = s.Pages.GetPages(r.Context(), in.IDs); err != nil {
			s.fail(w, r, "reading the pages", err)
			return
		}
	}
	results := make([]bulkPageResult, 0, len(in.IDs))
	seen := make(map[uint]bool, len(in.IDs))
	// Each page is loaded when its turn comes: moving a parent changes the paths below it.
	for _, id := range in.IDs {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		result := bulkPageResult{ID: id}
		base, obj, err := s.findPage(r.Context(), id)
		if p, was := before[id]; was && notFound(err) {
			result.Title, err = p.Title, nil // deleted with a page above it
		} else if err == nil {
			result.Title = base.Title
			if in.Action == "publish" && base.Live && !base.HasUnpublishedChanges {
				results = append(results, bulkPageResult{ID: id, Title: base.Title, OK: true, Message: "published already"})
				continue // it would get another date
			}
			if err = s.mayTouchLive(r, in.Action, base); err == nil {
				err = action.do(s, r, obj, dest)
			}
			if err == nil {
				result.Unscheduled = unscheduledAt(obj)
			}
			if err == nil && in.Action == "delete" {
				result.Trashed = s.trashed(r.Context(), trash.Page, id)
			}
		}
		if err == nil {
			result.OK, result.Message = true, done
		} else {
			_, result.Error, _ = s.explain(r, in.Action+" page", err)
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
		summary := auditSummary(action, "page", result.Title, false)
		if result.Unscheduled != "" {
			summary += noLongerLive + result.Unscheduled
		}
		entry.Details = audit.Details(summary, map[string]any{"result": result.Message})
	} else {
		entry.Status = http.StatusUnprocessableEntity
		entry.Details = audit.Details(auditSummary(action, "page", result.Title, true), map[string]any{"error": result.Error})
	}
	s.record(r, entry)
}
