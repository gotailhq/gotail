package page

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"gotail.org/internal/lookup"
)

// URLs returns the public URLs of the pages with these IDs, by ID.
func (s *Store) URLs(ctx context.Context, ids ...uint) (map[uint]string, error) {
	urls := make(map[uint]string, len(ids))
	if len(ids) == 0 {
		return urls, nil
	}
	var pages []BasePage
	if err := s.db.WithContext(ctx).Select("id", "path").Where("id IN ?", ids).Find(&pages).Error; err != nil {
		return nil, err
	}
	s.stampURLs(ctx, pages)
	for _, p := range pages {
		urls[p.ID] = p.URL()
	}
	return urls, nil
}

// GetDescendants returns the pages below page, ordered by path.
func (s *Store) GetDescendants(ctx context.Context, page *BasePage) ([]BasePage, error) {
	var out []BasePage
	q := subtreeWhere(s.db.WithContext(ctx).Model(&BasePage{}), page.Path, false)
	err := q.Order("path ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	s.stampURLs(ctx, out)
	return out, nil
}

// GetAncestors returns the ancestors of page, from the root down to its parent.
func (s *Store) GetAncestors(ctx context.Context, page *BasePage) ([]BasePage, error) {
	var paths []Path
	for path := parentPathOf(page.Path); path != ""; path = parentPathOf(path) {
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	var out []BasePage
	if err := s.db.WithContext(ctx).Where("path IN ?", paths).Order("depth").Find(&out).Error; err != nil {
		return nil, err
	}
	s.stampURLs(ctx, out)
	return out, nil
}

// GetSiblings returns page and its siblings, ordered by sort_order.
func (s *Store) GetSiblings(ctx context.Context, page *BasePage) ([]BasePage, error) {
	parentPath := parentPathOf(page.Path)
	return directChildrenQuery(ctx, s.db.WithContext(ctx), parentPath, false, s)
}

// GetChildren returns the direct children of page, ordered by sort_order.
func (s *Store) GetChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, false, s)
}

// GetLiveChildren returns the live direct children of page, ordered by sort_order.
func (s *Store) GetLiveChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, true, s)
}

// directChildrenQuery returns the pages exactly one segment below parentPath.
func directChildrenQuery(ctx context.Context, q *gorm.DB, parentPath Path, liveOnly bool, s *Store) ([]BasePage, error) {
	q = childrenWhere(q.Model(&BasePage{}), parentPath)
	if liveOnly {
		q = q.Where("live = ?", true)
	}
	var out []BasePage
	if err := q.Order("sort_order ASC, id ASC").Find(&out).Error; err != nil {
		return nil, err
	}
	s.stampURLs(ctx, out)
	return out, nil
}

// GetPages returns the pages with the given ids, keyed by id. Unknown ids are left out.
func (s *Store) GetPages(ctx context.Context, ids []uint) (map[uint]BasePage, error) {
	out := make(map[uint]BasePage, len(ids))
	// A statement holds a limited number of values.
	for some := range slices.Chunk(ids, 1000) {
		var rows []BasePage
		if err := s.db.WithContext(ctx).Where("id IN ?", some).Find(&rows).Error; err != nil {
			return nil, err
		}
		s.stampURLs(ctx, rows)
		for _, p := range rows {
			out[p.ID] = p
		}
	}
	return out, nil
}

// AllLivePages returns every live page ordered by path.
func (s *Store) AllLivePages(ctx context.Context) ([]BasePage, error) {
	var out []BasePage
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("live = ?", true).
		Order("path ASC").
		Find(&out).Error
	return out, err
}

func (s *Store) GetPage(ctx context.Context, id uint) (*BasePage, error) {
	p, err := readPage(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, err
	}
	s.stampURL(ctx, p)
	return p, nil
}

func readPage(tx *gorm.DB, id uint) (*BasePage, error) {
	var p BasePage
	err := lookup.First(tx, &p, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("page: reading page %d: %w", id, err)
	}
	return &p, nil
}

func (s *Store) GetPageByPath(ctx context.Context, path Path) (*BasePage, error) {
	if path == "" {
		return nil, ErrNotFound
	}
	var p BasePage
	err := lookup.First(s.db.WithContext(ctx).Where("path = ?", string(path)), &p)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.stampURL(ctx, &p)
	return &p, nil
}

// GetMaterialized loads a page by ID and materializes its concrete type.
func (s *Store) GetMaterialized(ctx context.Context, id uint) (PageInterface, error) {
	base, err := s.GetPage(ctx, id)
	if err != nil {
		return nil, err
	}
	return MaterializePage(ctx, s.db, base)
}

// PageQuery filters and pages PageList. The zero value lists the whole tree.
type PageQuery struct {
	ID uint
	// ChildrenOf keeps the pages right below this path, in the order that editors gave them.
	ChildrenOf Path
	// Types keeps pages of these content types; nil keeps every one.
	Types []string
	// Live keeps published pages only.
	Live bool
	// Search keeps pages whose title contains it.
	Search string
	// NotIn leaves out these page IDs, but not the pages below them.
	NotIn []uint
	// NoSubtree leaves out these page IDs and everything below them.
	NoSubtree []uint
	// Limit and Offset page the result; Limit 0 means every row.
	Limit  int
	Offset int
}

// PageList returns the pages matching q, by path or as children, and the total before paging.
func (s *Store) PageList(ctx context.Context, q PageQuery) ([]BasePage, int, error) {
	var excluded []string
	if len(q.NoSubtree) > 0 {
		if err := s.db.WithContext(ctx).Model(&BasePage{}).
			Where("id IN ?", q.NoSubtree).Pluck("path", &excluded).Error; err != nil {
			return nil, 0, err
		}
	}
	tx := withoutSubtreesWhere(s.db.WithContext(ctx).Model(&BasePage{}), excluded)
	order := "path"
	if q.ID != 0 {
		tx = tx.Where("id = ?", q.ID)
	}
	if q.ChildrenOf != "" {
		tx = childrenWhere(tx, q.ChildrenOf)
		order = "sort_order, id"
	}
	if q.Types != nil {
		tx = tx.Where("content_type IN ?", q.Types)
	}
	if q.Live {
		tx = tx.Where("live = ?", true)
	}
	if q.Search != "" {
		tx = tx.Where(lookup.Contains(q.Search, "title"))
	}
	if len(q.NotIn) > 0 {
		tx = tx.Where("id NOT IN ?", q.NotIn)
	}

	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if q.Limit > 0 {
		tx = tx.Limit(q.Limit).Offset(q.Offset)
	}
	var out []BasePage
	if err := tx.Order(order).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	s.stampURLs(ctx, out)
	return out, int(total), nil
}

// HasLivePages reports whether the page or one below it is online.
func (s *Store) HasLivePages(ctx context.Context, p *BasePage) (bool, error) {
	var found []uint
	err := subtreeWhere(s.db.WithContext(ctx).Model(&BasePage{}), p.Path, true).Where("live = ?", true).Limit(1).Pluck("id", &found).Error
	return len(found) > 0, err
}
