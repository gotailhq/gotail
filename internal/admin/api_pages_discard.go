package admin

import "net/http"

// apiPageDiscard takes a page back to what visitors see. The draft stays in the history.
func (s *Server) apiPageDiscard(w http.ResponseWriter, r *http.Request) {
	_, obj, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	ctx, base := r.Context(), obj.GetBasePage()
	if base.HasUnpublishedChanges && !s.revisionMatchesLatest(ctx, base.ContentType, base.ID, contentSnapshot(pageFormFields(obj))) {
		s.recordPageRevision(ctx, base.ID, "Draft saved") // by code, which writes no history
	}
	if err := s.Pages.DiscardDraft(ctx, obj, accountID(ctx), asSeen(r, obj)); err != nil {
		s.saveError(w, r, err)
		return
	}
	s.recordPageRevision(ctx, base.ID, "Draft discarded")
	writeJSON(w, http.StatusOK, withUnscheduled(ctx, H{"message": "Draft discarded"}, unscheduledAt(obj)))
}
