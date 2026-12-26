package page

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"gorm.io/gorm"

	"gotail.org/core/cache"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/sectionctx"
	"gotail.org/internal/trash"
	"gotail.org/internal/txctx"
)

// ErrNotFound is returned when a page or site does not exist.
var ErrNotFound = errors.New("page: not found")

// Store performs page tree operations against a GORM database.
type Store struct {
	db *gorm.DB
	// baseURL is the public base URL. Empty means URLs stay relative.
	baseURL string
	sites   atomic.Pointer[siteTable]
	// gens carries the counters of a shared cache, when one is set.
	gens      *cache.Generations
	lastStamp atomic.Pointer[string]
	hasTrash  bool
}

func NewStore(db *gorm.DB) *Store {
	return &Store{db: db, gens: defaultGens.Load(), hasTrash: trash.On()}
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

// change runs fn in a transaction that is the only one changing the pages.
func (s *Store) change(ctx context.Context, fn func(tx *gorm.DB) error) error {
	root := func(tx *gorm.DB) *gorm.DB { return tx.Model(&BasePage{}).Where("path = ?", RootPath) }
	return rowlock.Transaction(s.db.WithContext(ctx), root, "sort_order", fn)
}

// Condition looks at a page as its editors see it at the moment of a change, which it can refuse.
type Condition func(stored PageInterface) error

func (s *Store) changePage(ctx context.Context, id uint, when []Condition, fn func(tx *gorm.DB, stored *BasePage) error) error {
	return s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, id)
		if err != nil {
			return err
		}
		if len(when) > 0 {
			draft, err := draftOf(ctx, tx, stored)
			if errors.Is(err, ErrUnknownType) {
				draft, err = &OrphanPage{BasePage: *stored}, nil
			}
			for _, met := range when {
				if err == nil {
					err = met(draft)
				}
			}
			if err != nil {
				return err
			}
		}
		return fn(tx, stored)
	})
}

// hookContext lets the hooks see what a transaction of the project has written so far.
func (s *Store) hookContext(ctx context.Context) context.Context {
	if _, ok := s.db.Statement.ConnPool.(gorm.TxCommitter); ok {
		ctx = txctx.With(ctx, s.db)
	}
	return sectionctx.With(ctx, nil) // ctx may come from a hook that changes another page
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
