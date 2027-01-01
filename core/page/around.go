package page

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"gorm.io/gorm"

	"gotail.org/core/streamfield"
	"gotail.org/internal/inside"
	"gotail.org/internal/logs"
	"gotail.org/internal/together"
)

// Children are the live pages right below p, as editors ordered them: {{range .Children}}.
func (p BasePage) Children() ([]PageInterface, error) {
	found, err := livePages(func(q *gorm.DB) *gorm.DB { return childrenWhere(q, p.Path).Order("sort_order, id") })
	showOn(p.ctx, found)
	return found, err
}

// Below is a scope for the pages below p, at any depth, whether they are online or not: db.Scopes(news.Below).Find(&stories).
func (p BasePage) Below(db *gorm.DB) *gorm.DB { return subtreeWhere(db, p.Path, false) }

// Ancestors are the live pages above p, from the one at "/" down.
func (p BasePage) Ancestors() ([]PageInterface, error) {
	return p.livePagesAt(func(root, path Path) (above []Path) {
		for path = parentPathOf(path); path != "" && root.IsAncestorOf(path); path = parentPathOf(path) { // root may be "", too
			above = append(above, path)
		}
		slices.Reverse(above)
		return above
	})
}

// Parent is the page right above p. It is nil for the page at "/", and when it is not live.
func (p BasePage) Parent() (PageInterface, error) {
	return firstOf(p.livePagesAt(func(root, path Path) []Path {
		if above := parentPathOf(path); root.IsAncestorOf(above) {
			return []Path{above}
		}
		return nil
	}))
}

// Home is the page at "/" of the site. {{range .Home.Children}} makes a menu.
func (p BasePage) Home() (PageInterface, error) {
	return firstOf(p.livePagesAt(func(root, _ Path) []Path { return []Path{root} }))
}

// livePagesAt returns the live ones of the pages that around names for p. What it names for all the
// pages that were listed with p is read at once.
func (p BasePage) livePagesAt(around func(root, path Path) []Path) ([]PageInterface, error) {
	wanted := around(p.Site().RootPath, p.Path)
	others := func() []Path {
		all := slices.Clone(wanted)
		for _, path := range together.Listed(defaultStore.Load().db, p.TableName(), p.Path) {
			all = append(all, around(defaultURLBase(path).site.RootPath, path)...)
		}
		return all
	}
	var pages []PageInterface
	for _, path := range wanted {
		if page := previewAt(p.ctx, path); page != nil {
			pages = append(pages, page)
			continue
		}
		page, err := shownPage(p.ctx, path, others, func(paths []Path) (map[Path]PageInterface, error) {
			found, err := livePages(func(q *gorm.DB) *gorm.DB { return q.Where("path IN ?", paths) })
			at := make(map[Path]PageInterface, len(found))
			for _, p := range found {
				at[p.GetBasePage().Path] = p
			}
			return at, err
		})
		if err != nil {
			return nil, err
		}
		if page != nil {
			pages = append(pages, page)
		}
	}
	return pages, nil
}

func firstOf(pages []PageInterface, err error) (PageInterface, error) {
	if len(pages) == 0 {
		return nil, err
	}
	return pages[0], nil
}

// Site is the site that p belongs to: {{if eq .Site.Hostname "blog.example.com"}}.
func (p BasePage) Site() SiteTree { return p.urlSource().site }

// FindLive is the page with an ID, of its own type, or nil when it is not online.
func FindLive(ctx context.Context, id uint) (PageInterface, error) {
	others := func() []uint { return together.Listed(defaultStore.Load().db, BasePage{}.TableName(), id) }
	return shownPage(ctx, id, others, func(ids []uint) (map[uint]PageInterface, error) {
		found, err := livePages(func(q *gorm.DB) *gorm.DB { return q.Where("id IN ?", ids) })
		byID := make(map[uint]PageInterface, len(found))
		for _, p := range found {
			byID[p.GetBasePage().ID] = p
		}
		return byID, err
	})
}

// shownPage returns what read finds for a key, or nil. Other visitors may get the same page, so
// each one has a copy, with blocks that know what ctx does.
func shownPage[Key comparable](ctx context.Context, key Key, others func() []Key, read func(keys []Key) (map[Key]PageInterface, error)) (PageInterface, error) {
	store, table := defaultStore.Load(), BasePage{}.TableName()
	if store == nil {
		return nil, nil
	}
	shared, ok, err := together.Find(store.db, table, key, others, table, "page", read)
	if !ok {
		return nil, err
	}
	own := reflect.New(reflect.TypeOf(shared).Elem())
	if !together.CanCopy(own.Type().Elem()) {
		alone, err := read([]Key{key})
		if alone[key] == nil {
			return nil, err
		}
		own = reflect.ValueOf(alone[key])
	} else {
		together.Copy(own.Elem(), reflect.ValueOf(shared).Elem())
	}
	p := own.Interface().(PageInterface)
	showOn(ctx, []PageInterface{p})
	return p, nil
}

// Showing is ctx for the blocks on a page.
func Showing(ctx context.Context, id uint) context.Context {
	return inside.Page(logs.About(ctx, "page", id), id)
}

func showOn(ctx context.Context, pages []PageInterface) {
	for _, p := range pages {
		if ctx != nil {
			streamfield.Bind(Showing(ctx, p.GetBasePage().ID), p)
		}
	}
}

func livePages(which func(q *gorm.DB) *gorm.DB) ([]PageInterface, error) {
	store := defaultStore.Load()
	if store == nil {
		return nil, nil
	}
	var bases []BasePage
	if err := which(store.db.Model(&BasePage{}).Where("live = ?", true)).Find(&bases).Error; err != nil {
		return nil, err
	}
	for _, p := range bases {
		if _, isKnown := LookupPageType(p.ContentType); !isKnown && store.isPlain { // the app itself leaves them out
			return nil, fmt.Errorf("page: %q is a %s, which this program does not know: call page.RegisterPageType with it", p.Title, p.ContentType)
		}
	}
	store.stampURLs(context.Background(), bases)
	return MaterializePages(context.Background(), store.db, bases)
}
