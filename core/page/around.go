package page

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// Children are the live pages right below p, as editors ordered them: {{range .Children}}.
func (p BasePage) Children() ([]PageInterface, error) {
	return livePages(func(q *gorm.DB) *gorm.DB { return childrenWhere(q, p.Path).Order("sort_order, id") })
}

// Ancestors are the live pages above p, from the one at "/" down.
func (p BasePage) Ancestors() ([]PageInterface, error) {
	root, segments := p.urlSource().root, p.Path.Segments()
	var above []string
	for i := 1; i < len(segments); i++ {
		if path := Path(strings.Join(segments[:i], ".")); root.IsAncestorOf(path) {
			above = append(above, string(path))
		}
	}
	return livePages(func(q *gorm.DB) *gorm.DB { return q.Where("path IN ?", above).Order("depth") })
}

// Parent is the page right above p. It is nil for the page at "/", and when it is not live.
func (p BasePage) Parent() (PageInterface, error) {
	above := parentPathOf(p.Path)
	if !p.urlSource().root.IsAncestorOf(above) {
		return nil, nil
	}
	return livePage(func(q *gorm.DB) *gorm.DB { return q.Where("path = ?", above) })
}

// Home is the page at "/" of the site. {{range .Home.Children}} makes a menu.
func (p BasePage) Home() (PageInterface, error) {
	return livePage(func(q *gorm.DB) *gorm.DB { return q.Where("path = ?", p.urlSource().root) })
}

// FindLive is the page with an ID, of its own type, or nil when it is not online.
func FindLive(id uint) (PageInterface, error) {
	return livePage(func(q *gorm.DB) *gorm.DB { return q.Where("id = ?", id) })
}

type showing struct{} // the key of the pages that are being shown, one inside the other

// Showing is ctx for the blocks on a page. It is done already when that page would be shown
// inside itself.
func Showing(ctx context.Context, id uint) context.Context {
	outer, _ := ctx.Value(showing{}).([]uint)
	if slices.Contains(outer, id) {
		ctx, stop := context.WithCancelCause(ctx)
		stop(fmt.Errorf("page %d would be shown inside itself", id))
		return ctx
	}
	return context.WithValue(ctx, showing{}, append(slices.Clone(outer), id))
}

func livePage(which func(q *gorm.DB) *gorm.DB) (PageInterface, error) {
	found, err := livePages(which)
	if len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

func livePages(which func(q *gorm.DB) *gorm.DB) ([]PageInterface, error) {
	db := defaultDB.Load()
	if db == nil {
		return nil, nil
	}
	var bases []BasePage
	if err := which((*db).Model(&BasePage{}).Where("live = ?", true)).Find(&bases).Error; err != nil {
		return nil, err
	}
	if sites := defaultSiteTable(); sites != nil {
		for i, p := range bases {
			bases[i].urlBase = sites.urlBaseOf(p.Path)
		}
	}
	return MaterializePages(context.Background(), *db, bases)
}
