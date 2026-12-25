package admin

import (
	"net/http"
	"slices"

	"gotail.org/core/page"
)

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
	if !readJSON(w, r, &in) {
		return
	}
	if in.Index == nil {
		apiError(w, http.StatusBadRequest, "The index is missing: the place that the page gets, from 0.")
		return
	}
	if in.After != 0 {
		others, err := s.Pages.GetSiblings(r.Context(), base)
		if err != nil {
			s.fail(w, r, "reading the pages beside it", err)
			return
		}
		others = slices.DeleteFunc(others, func(p page.BasePage) bool { return p.ID == base.ID })
		if at := slices.IndexFunc(others, func(p page.BasePage) bool { return p.ID == in.After }); at >= 0 {
			*in.Index = at + 1
		}
	}
	if err := s.Pages.ReorderPage(r.Context(), base, *in.Index); err != nil {
		s.saveError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
