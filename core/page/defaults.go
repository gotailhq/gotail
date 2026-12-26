package page

import (
	"context"
	"sync/atomic"

	"gotail.org/core/cache"
)

var (
	defaultStore atomic.Pointer[Store]
	defaultGens  atomic.Pointer[cache.Generations]
)

// UseDefaultStore sets the store that gives a URL to pages that no Store has read, such as
// those from plain GORM. nil is for tests.
func UseDefaultStore(s *Store) { defaultStore.Store(s) }

// UseDefaultCache sets the cache that tells new Stores about site changes.
func UseDefaultCache(c cache.Cache) { defaultGens.Store(cache.NewGenerations(c)) }

// defaultURLBase is the URL base of a page that no Store stamped.
func defaultURLBase(path Path) urlBase {
	s := defaultStore.Load()
	if s == nil {
		return urlBase{}
	}
	sites, err := s.siteTable(context.Background())
	if err != nil {
		return urlBase{}
	}
	return sites.urlBaseOf(path)
}
