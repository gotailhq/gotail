package admin

import (
	"net/http"

	"gorm.io/gorm"

	"gotail.org/core/page"
)

// apiPageDiscard takes a page back to what visitors see. The draft stays in the history.
func (s *Server) apiPageDiscard(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	ctx, draft := r.Context(), contentSnapshot(pageFormFields(obj))
	pages := s.Pages.Also(func(tx *gorm.DB, p page.PageInterface) error {
		base := p.GetBasePage()
		known, err := latestWith(ctx, tx, base.ContentType, base.ID, p, draft)
		if err == nil && known == nil { // it is by code, which writes no history
			_, err = s.recordRevision(ctx, tx, base.ContentType, base.ID, p, draft, "Draft saved", "published + draft")
		}
		if err != nil {
			return err
		}
		return s.recordPageRevision(ctx, tx, p, "Draft discarded")
	})
	if err := pages.DiscardDraft(ctx, obj, accountID(ctx), s.asSeen(r, obj)); err != nil {
		s.saveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, withUnscheduled(ctx, H{"message": "Draft discarded"}, unscheduledAt(obj)))
}
