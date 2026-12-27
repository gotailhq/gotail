package admin

import "net/http"

// apiPagePosition gives a page another place among those with the same parent, where 0 is the first.
// It goes behind the page after, if that is still among them: the places are different when
// somebody else has added or moved a page meanwhile.
func (s *Server) apiPagePosition(w http.ResponseWriter, r *http.Request) {
	base, _, ok := s.loadPage(w, r)
	if !ok {
		return
	}
	var in struct {
		Index *int `json:"index"`
		After uint `json:"after"`
	}
	if !s.readJSON(w, r, &in) {
		return
	}
	if in.Index == nil {
		apiError(w, http.StatusBadRequest, "The index is missing: the place that the page gets, from 0.")
		return
	}
	if err := s.Pages.ReorderPage(r.Context(), base, *in.Index, in.After); err != nil {
		s.saveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
