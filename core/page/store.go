package page

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"gorm.io/gorm"

	"gotail.org/core/cache"
	"gotail.org/core/hooks"
	"gotail.org/internal/changes"
	"gotail.org/internal/instead"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
	"gotail.org/internal/txctx"
)

// ErrNotFound is returned when a page or site does not exist.
var ErrNotFound = errors.New("page: not found")

// Store is what GoTail and its admin work with. Your own code uses GORM: db.Create(&story), db.Save, db.Delete.
type Store struct {
	db *gorm.DB
	// baseURL is the public base URL. Empty means URLs stay relative.
	baseURL string
	sites   *atomic.Pointer[siteTable]
	// gens carries the counters of a shared cache, when one is set.
	gens       *cache.Generations
	lastStamp  *atomic.Pointer[string]
	hasTrash   bool
	also       func(tx *gorm.DB, p PageInterface) error
	end        *instead.End // of a statement of GORM, see after
	hasTurn    bool         // db is the transaction of change already
	inRevision bool         // see Revision
	isPlain    bool         // of a program without gotail.New, see usePlain
	isBack     bool         // the page that is saved was in the trash bin until now, see bringBack
	isAsked    bool         // the project has seen the pages, see beforeSave
	seen       instead.Seen // those of an Update
}

func NewStore(db *gorm.DB) *Store {
	s := &Store{db: db, sites: new(atomic.Pointer[siteTable]), lastStamp: new(atomic.Pointer[string]), gens: defaultGens.Load(), hasTrash: trash.On()}
	if own := defaultStore.Load(); own != nil {
		s.baseURL = own.baseURL // this one may be for a transaction of the project
	}
	return s
}

// Also returns a store that calls fn at the end of the transaction of every change, with the page as its
// editors see it then. What fn writes with tx is stored together with the change, or not at all. Moving
// and deleting a page does not call it, and RestorePage calls it only for what it takes offline.
func (s *Store) Also(fn func(tx *gorm.DB, p PageInterface) error) *Store {
	own := *s
	own.also = fn
	return &own
}

// UseCache shares site changes with other instances through c.
func (s *Store) UseCache(c cache.Cache) *Store {
	s.gens = cache.NewGenerations(c)
	return s
}

// SetBaseURL sets the public base URL, e.g. "https://example.com".
func (s *Store) SetBaseURL(baseURL string) {
	s.baseURL = strings.TrimRight(baseURL, "/")
	s.sites.Store(nil)
}

func (s *Store) BaseURL() string { return s.baseURL }
func (s *Store) DB() *gorm.DB    { return s.db }

// rowsOfPages is for the statements of GoTail itself, which store the columns of pages as they are.
func rowsOfPages(tx *gorm.DB) *gorm.DB { return instead.Own(tx).Model(&BasePage{}) }

// change runs fn in a transaction that is the only one changing the pages.
func (s *Store) change(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if s.hasTurn {
		return fn(s.db.WithContext(ctx))
	}
	root := func(tx *gorm.DB) *gorm.DB { return tx.Model(&BasePage{}).Where("path = ?", RootPath) }
	return rowlock.Transaction(s.db.WithContext(ctx), root, "sort_order", func(tx *gorm.DB) error {
		if err := fn(tx); err != nil {
			return err
		}
		return changes.Add(tx, changes.Pages)
	})
}

// visitorsSee ends a change that visitors notice, unless it has failed.
func visitorsSee(tx *gorm.DB, err error) error {
	if err != nil {
		return err
	}
	return changes.Add(tx, changes.Site)
}

// Condition looks at a page as its editors see it at the moment of a change, which it can refuse.
type Condition func(stored PageInterface) error

func (s *Store) changePage(ctx context.Context, id uint, when []Condition, fn func(tx *gorm.DB, stored *BasePage) error) error {
	return s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readDrafted(tx, id)
		if err != nil {
			return err
		}
		if len(when) > 0 {
			draft, err := stored.inEditor(ctx, tx)
			for _, met := range when {
				if err == nil {
					err = met(draft)
				}
			}
			if err != nil {
				return err
			}
		}
		if err := fn(tx, &stored.BasePage); err != nil {
			return err
		}
		return s.callAlso(ctx, tx, id)
	})
}

// callAlso is the end of a transaction that has changed these pages.
func (s *Store) callAlso(ctx context.Context, tx *gorm.DB, ids ...uint) error {
	if s.also == nil {
		return nil
	}
	for _, id := range ids {
		stored, err := readDrafted(tx, id)
		if err != nil {
			return err
		}
		p, err := stored.inEditor(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.also(tx, p); err != nil {
			return err
		}
	}
	return nil
}

// hookContext lets the hooks see what a transaction of the project has written so far.
func (s *Store) hookContext(ctx context.Context) context.Context {
	switch _, inTx := s.db.Statement.ConnPool.(gorm.TxCommitter); {
	case s.end == nil && inTx:
		ctx = txctx.With(ctx, s.db)
	case s.end != nil && s.end.In != nil:
		ctx = txctx.With(ctx, s.end.In)
	}
	return sectionctx.With(ctx, nil) // ctx may come from a hook that changes another page
}

func (s *Store) fire(ctx context.Context, hook hooks.HookType, p any, more ...any) {
	s.after(func() { hooks.Fire(ctx, hook, p, more...) })
}

// stampURL tells p where its URL starts. If the sites cannot be read now, p.URL() tries again.
func (s *Store) stampURL(ctx context.Context, p *BasePage) {
	if sites, err := s.siteTable(ctx); err == nil {
		p.urlBase = sites.urlBaseOf(p.Path)
	}
}

func (s *Store) stampURLs(ctx context.Context, pages []BasePage) {
	if len(pages) == 0 {
		return
	}
	sites, err := s.siteTable(ctx)
	if err != nil {
		return
	}
	for i := range pages {
		pages[i].urlBase = sites.urlBaseOf(pages[i].Path)
	}
}
