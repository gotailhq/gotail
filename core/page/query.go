package page

import (
	"context"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/internal/lookup"
)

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
	build := func() *gorm.DB {
		tx := s.db.WithContext(ctx).Model(&BasePage{})
		if q.ID != 0 {
			tx = tx.Where("id = ?", q.ID)
		}
		if q.ChildrenOf != "" {
			tx = childrenWhere(tx, q.ChildrenOf)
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
		return withoutSubtreesWhere(tx, excluded)
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	order := "path ASC"
	if q.ChildrenOf != "" {
		order = "sort_order ASC, id ASC"
	}
	tx := build().Order(order)
	if q.Limit > 0 {
		tx = tx.Limit(q.Limit).Offset(q.Offset)
	}
	var out []BasePage
	if err := tx.Find(&out).Error; err != nil {
		return nil, 0, err
	}
	s.stampURLs(ctx, out)
	return out, int(total), nil
}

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
		urls[p.ID] = p.GetURL()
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
	segs := page.Path.Segments()
	if len(segs) <= 1 {
		return nil, nil
	}
	paths := make([]string, 0, len(segs)-1)
	for i := 0; i < len(segs)-1; i++ {
		paths = append(paths, strings.Join(segs[:i+1], "."))
	}

	var rows []BasePage
	if err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("path IN ?", paths).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	// The query returns rows in no particular order.
	byPath := make(map[string]BasePage, len(rows))
	for _, r := range rows {
		byPath[string(r.Path)] = r
	}
	out := make([]BasePage, 0, len(paths))
	for _, p := range paths {
		if r, ok := byPath[p]; ok {
			out = append(out, r)
		}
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

// RelativeURL returns the public URL of a page under base ("/" for base
// itself), or "" when the page is not under base.
func RelativeURL(base, path Path) string {
	if !base.IsAncestorOf(path) {
		return ""
	}
	if base == path {
		return "/"
	}
	// base is a strict ancestor here, so path is base + "." + the rest.
	rest := string(path)[len(base)+1:]
	if !strings.Contains(rest, ".") {
		return "/" + rest
	}
	return "/" + strings.ReplaceAll(rest, ".", "/")
}

// GetPages returns the pages with the given ids, keyed by id. Unknown ids are left out.
func (s *Store) GetPages(ctx context.Context, ids []uint) (map[uint]BasePage, error) {
	out := make(map[uint]BasePage, len(ids))
	wanted := make([]uint, 0, len(ids))
	seen := make(map[uint]bool, len(ids))
	for _, id := range ids {
		if id != 0 && !seen[id] {
			seen[id] = true
			wanted = append(wanted, id)
		}
	}
	// A statement holds a limited number of values.
	for some := range slices.Chunk(wanted, 1000) {
		var rows []BasePage
		if err := s.db.WithContext(ctx).Where("id IN ?", some).Find(&rows).Error; err != nil {
			return nil, err
		}
		s.stampURLs(ctx, rows)
		for i := range rows {
			out[rows[i].ID] = rows[i]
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
