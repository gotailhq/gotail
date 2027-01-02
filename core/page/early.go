package page

import (
	"context"
	"reflect"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/internal/instead"
)

// early is what a statement has found out before it has its turn, see cleancommit.Early.
type early struct {
	along   map[uint]reflect.Value // the rows of a Create that only came along, see Store.along
	isAsked bool                   // the project has seen every page,
	seen    instead.Seen           // or those of an Update
}

// Early lets the project see the pages of a statement before anything is locked.
func (of part) Early(stmt *gorm.Statement) (found any, undo func(), err error) {
	if contentType, ok := pageTypeOf(stmt.Schema); ok {
		if _, isKnown := LookupPageType(contentType); !isKnown {
			return nil, nil, nil // ModifyStatement says so
		}
		usePlainType(stmt.DB, contentType, stmt.Schema.ModelType)
	} else if of == updates && stmt.Schema.ModelType == reflect.TypeFor[BasePage]() && !instead.IsOwn(stmt.DB) {
		usePlain(stmt.DB)
	} else {
		return nil, nil, nil
	}
	if state, isOther := stateOf(stmt.DB); of != creates && of != updates || stmt.Table != stmt.Schema.Table || isOther && !state.isNewest {
		return nil, nil, nil
	}
	instead.Plain(stmt)
	s, e := storeFor(stmt, instead.Handle(stmt), instead.EndOf(stmt)), &early{}
	var before []BasePage
	var pages []PageInterface
	undo = func() {
		for i, p := range pages { // or the next try would look like a page that is there
			*p.GetBasePage() = before[i]
		}
	}
	isNew := func(*BasePage) bool { return false }
	if of == creates {
		conflict, isUpsert := stmt.Clauses["ON CONFLICT"].Expression.(clause.OnConflict)
		if conflict.DoNothing && allStored(stmt) {
			return nil, nil, nil
		}
		if e.along, err = s.along(stmt, conflict); err != nil {
			return nil, nil, err
		}
		for row := range instead.RowsOf(stmt) {
			if row.Kind() != reflect.Struct || !row.CanAddr() {
				return nil, nil, nil
			}
			p := row.Addr().Interface().(PageInterface)
			if _, isThere := e.along[p.GetBasePage().ID]; !isThere {
				pages = append(pages, p)
			}
		}
		isNew = func(p *BasePage) bool { return p.ID == 0 || !isUpsert || conflict.DoNothing }
	} else if p, isSave := savedPage(stmt); isSave {
		pages = []PageInterface{p}
	} else {
		e.seen, err = s.showChanged(stmt)
		return e, undo, err
	}
	for _, p := range pages {
		before = append(before, *p.GetBasePage())
	}
	if e.isAsked, err = s.showAll(stmt, pages, isNew); err != nil {
		undo()
		return nil, nil, err
	}
	return e, undo, nil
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
func (s *Store) showAll(stmt *gorm.Statement, pages []PageInterface, isNew func(p *BasePage) bool) (isAsked bool, err error) {
	if !slices.ContainsFunc(pages, isWanted) {
		return false, nil
	}
	ctx, parents := s.hookContext(stmt.Context), map[uint]*BasePage{}
	for _, p := range pages {
		base := p.GetBasePage()
		if isNew(base) {
			parent, err := parents[base.ParentID], error(nil)
			if parent == nil {
				if parent, err = s.above(stmt.Context, base.ParentID); err != nil {
					return false, err
				}
				parents[base.ParentID] = parent
			}
			if !fits(p, parent.ContentType) {
				return false, refusePlace(p.ContentType(), parent)
			}
			if base.Slug == "" {
				base.Slug = slugFor(base.Title)
			}
			if base.Live && base.PublishedAt == nil && !s.inRevision {
				return false, errSetPublishedAt
			}
			base.ContentType, base.Path, base.Depth = p.ContentType(), parent.Path.ChildPath(base.Slug), parent.Depth+1
			base.Live, base.HasUnpublishedChanges, base.NumChild, base.LatestRevisionID = false, false, 0, nil // it may be a copy
		}
		if err := hooks.Fire(ctx, hooks.HookBeforeSave, p); err != nil {
			return false, err
		}
	}
	return true, nil
}

// showChanged is for an Update: it reads the pages that the statement is about, and gives them what it has for them.
func (s *Store) showChanged(stmt *gorm.Statement) (instead.Seen, error) {
	if proto, isTyped := reflect.New(stmt.Schema.ModelType).Interface().(PageInterface); isTyped && !isWanted(proto) ||
		!isTyped && !slices.ContainsFunc(prototypes(), isWanted) || s.inRevision {
		return nil, nil
	}
	values, change, err := s.changeOf(stmt)
	if err != nil {
		return nil, err
	}
	about, err := instead.AboutEarly(stmt)
	if _, isBack := values[stmt.Schema.LookUpField(deletedAt)]; err != nil || isBack || len(values) == 0 {
		return nil, nil // updateRows says what is wrong
	}
	seen, ctx := instead.Seen{}, s.hookContext(stmt.Context)
	_, err = s.read(stmt, about, "id", false, func([]uint) error { return nil }, func(pages []PageInterface) error {
		for _, p := range pages {
			if !isWanted(p) || p.GetBasePage().DeletedAt.Valid {
				continue
			}
			if err := change(p); err != nil {
				return err
			}
			model, err := instead.SchemaOf(s.db, p)
			if err == nil {
				_, err = seen.Look(ctx, model, reflect.ValueOf(p).Elem(), func() error { return hooks.Fire(ctx, hooks.HookBeforeSave, p) })
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return seen, err
}

func prototypes() (all []PageInterface) {
	for _, contentType := range AllPageTypes() {
		if p, ok := LookupPageType(contentType); ok {
			all = append(all, p)
		}
	}
	return all
}
