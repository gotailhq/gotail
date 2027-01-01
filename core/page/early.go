package page

import (
	"context"
	"reflect"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/internal/instead"
)

// What follows lets the project see the pages of a statement before anything is locked, see internal/instead/early.go.

// early is a store for what has to be read for that, or nil.
func (s *Store) early(stmt *gorm.Statement) *Store {
	db := instead.Reading(stmt)
	if db == nil {
		return nil
	}
	own := *s
	own.db = db
	return &own
}

// beforeSave runs the signal for a page that is going to be stored, unless the project has seen it already.
func (s *Store) beforeSave(ctx context.Context, p PageInterface) error {
	if _, isSeen := s.seen[p.GetBasePage().ID]; isSeen || s.isAsked {
		return nil
	}
	return hooks.Fire(ctx, hooks.HookBeforeSave, p)
}

func isWanted(p PageInterface) bool { return hooks.Wants(hooks.HookBeforeSave, p) }

// showAll is for pages that somebody has in hand as a whole: those of a Create, or of a Save. A new one knows its place by then.
func (s *Store) showAll(stmt *gorm.Statement, pages []PageInterface, isNew func(p *BasePage) bool) error {
	if !slices.ContainsFunc(pages, isWanted) {
		return nil
	}
	early := s.early(stmt)
	if early == nil {
		return nil
	}
	ctx, parents := s.hookContext(stmt.Context), map[uint]*BasePage{}
	for _, p := range pages {
		base := p.GetBasePage()
		if isNew(base) {
			parent, err := parents[base.ParentID], error(nil)
			if parent == nil {
				if parent, err = early.above(stmt.Context, base.ParentID); err != nil {
					return err
				}
				parents[base.ParentID] = parent
			}
			if !fits(p, parent.ContentType) {
				return refusePlace(p.ContentType(), parent)
			}
			if base.Slug == "" {
				base.Slug = slugFor(base.Title)
			}
			if base.Live && base.PublishedAt == nil && !s.inRevision {
				return errSetPublishedAt
			}
			base.ContentType, base.Path, base.Depth = p.ContentType(), parent.Path.ChildPath(base.Slug), parent.Depth+1
			base.Live, base.HasUnpublishedChanges, base.NumChild, base.LatestRevisionID = false, false, 0, nil // it may be a copy
		}
		if err := hooks.Fire(ctx, hooks.HookBeforeSave, p); err != nil {
			return err
		}
	}
	s.isAsked = true
	return nil
}

// showChanged is for an Update: it reads the pages that the statement is about, and gives them what it has for them.
func (s *Store) showChanged(stmt *gorm.Statement, about func(db *gorm.DB) *gorm.DB, change func(p PageInterface) error) error {
	if proto, isTyped := reflect.New(stmt.Schema.ModelType).Interface().(PageInterface); isTyped && !isWanted(proto) ||
		!isTyped && !slices.ContainsFunc(prototypes(), isWanted) || s.inRevision {
		return nil
	}
	early := s.early(stmt)
	if early == nil {
		return nil
	}
	seen, ctx := instead.Seen{}, s.hookContext(stmt.Context)
	_, err := early.read(stmt, about, "id", false, func([]uint) error { return nil }, func(pages []PageInterface) error {
		for _, p := range pages {
			if !isWanted(p) || p.GetBasePage().DeletedAt.Valid {
				continue
			}
			if err := change(p); err != nil {
				return err
			}
			model, err := schemaOf(early.db, p)
			if err == nil {
				_, err = seen.Look(ctx, model, reflect.ValueOf(p).Elem(), func() error { return hooks.Fire(ctx, hooks.HookBeforeSave, p) })
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	s.seen = seen
	return err
}

func prototypes() (all []PageInterface) {
	for _, contentType := range AllPageTypes() {
		if p, ok := LookupPageType(contentType); ok {
			all = append(all, p)
		}
	}
	return all
}

func schemaOf(db *gorm.DB, p PageInterface) (*schema.Schema, error) {
	stmt := &gorm.Statement{DB: db}
	err := stmt.Parse(p)
	return stmt.Schema, err
}
