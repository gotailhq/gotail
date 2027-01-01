package admin

import (
	"context"

	"gotail.org/core/page"
)

// searchPages is for after a change that may have given pages another address. The search hears of everything else by itself, see Indexer.Watch
// and the package registered.
func (s *Server) searchPages(ctx context.Context) {
	s.Pages.ReloadSites(ctx) // visitors see it at once
	if s.Search == nil {
		return
	}
	if err := s.Search.AddressesChanged(ctx, &page.BasePage{Path: page.RootPath}); err != nil { // the content is already saved
		s.logf("search: %v", err)
	}
}
