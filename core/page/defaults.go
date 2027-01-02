package page

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"

	"gorm.io/gorm"

	"gotail.org/core/cache"
	"gotail.org/core/streamfield"
	"gotail.org/internal/plain"
	"gotail.org/internal/references"
	"gotail.org/internal/together"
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

// LiveAddress is where a page is and what it is called, for a link to it.
func (s *Store) LiveAddress(ctx context.Context, id uint) (url, title string, err error) {
	var base BasePage
	if err := together.First(s.db.WithContext(ctx), &base, id); err != nil || !base.Live {
		return "", "", fmt.Errorf("page %d is not live", id)
	}
	if url = base.URL(); url == "" {
		return "", "", fmt.Errorf("page %d has no address, because it belongs to no site", id)
	}
	return url, base.Title, nil
}

// usePlain gets a program without gotail.New ready for a statement about pages: GORM hands over its database.
func usePlain(db *gorm.DB) {
	own := defaultStore.Load()
	if own != nil && !own.isPlain {
		return
	}
	plain.Use(db)
	if own == nil || own.db.Statement.ConnPool != db.Config.ConnPool { // or there was another database before, as in tests
		s := NewStore(plain.DB())
		s.isPlain = true
		defaultStore.CompareAndSwap(own, s)
	}
}

// usePlainType is usePlain for a statement with pages of one type, which such a program has not registered.
func usePlainType(db *gorm.DB, contentType string, model reflect.Type) {
	usePlain(db)
	if _, isKnown := LookupPageType(contentType); !isKnown && defaultStore.Load().isPlain {
		RegisterPageType(reflect.New(model).Interface().(PageInterface))
	}
}

func init() {
	streamfield.WithoutApp(func(r *streamfield.Resolvers) {
		if s := defaultStore.Load(); s != nil {
			r.Page = s.LiveAddress
		}
	})
}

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

// askPlain lets such a program ask for a list of its pages. The site has a plugin for that.
func askPlain(db *gorm.DB) {
	references.Ask(db, func(stmt *gorm.Statement) (all []*references.Lists) {
		for contentType, own := range AllExtrasModels() {
			l, err := references.ListsOf(db, own, ExtrasTableName(contentType), stmt.Schema.Table)
			if _ = db.AddError(err); l != nil {
				all = append(all, l)
			}
		}
		return all
	})
}
