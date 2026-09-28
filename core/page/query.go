package page

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// PageQuery narrows and pages the flat listing of the page tree. Every field is
// optional; the zero value lists the whole tree.
type PageQuery struct {
	// ID keeps one page, by id.
	ID uint
	// Type keeps one content type.
	Type string
	// Live keeps published pages only.
	Live bool
	// Search keeps pages whose title contains it, ignoring case.
	Search string
	// NotIn leaves pages out by id, on their own: the abstract root is not a
	// page anyone can open, and it is the prefix of the whole tree.
	NotIn []uint
	// NoSubtree leaves pages out by id together with everything below them, which
	// is what a move picker needs of the pages being moved.
	NoSubtree []uint
	// Limit and Offset page the result; Limit 0 means every row.
	Limit  int
	Offset int
}

// PageList returns the pages matching q, ordered by path, and how many match in
// total — the count is what a pager needs, the rows are the page being shown.
// The narrowing and the paging happen in the database: a tree with thousands of
// pages answers a listing without reading past the rows it returns.
func (s *Store) PageList(ctx context.Context, q PageQuery) ([]BasePage, int, error) {
	// The subtrees to leave out are read once, not once per statement the listing
	// makes (the count and the page).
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
		if q.Type != "" {
			tx = tx.Where("LOWER(content_type) = ?", strings.ToLower(q.Type))
		}
		if q.Live {
			tx = tx.Where("live = ?", true)
		}
		if q.Search != "" {
			like := "%" + strings.ToLower(likeEscape(q.Search)) + "%"
			tx = tx.Where(`LOWER(title) LIKE ? ESCAPE '\'`, like)
		}
		if len(q.NotIn) > 0 {
			tx = tx.Where("id NOT IN ?", q.NotIn)
		}
		return s.withoutSubtreesWhere(tx, excluded)
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	tx := build().Order("path ASC")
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

// likeEscape escapes the wildcards of a LIKE pattern.
func likeEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// GetDescendants returns all descendants of page, excluding the page itself,
// ordered by path.
func (s *Store) GetDescendants(ctx context.Context, page *BasePage) ([]BasePage, error) {
	var out []BasePage
	q := s.subtreeWhere(s.db.WithContext(ctx).Model(&BasePage{}), page.Path, false)
	err := q.Order("path ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	s.stampURLs(ctx, out)
	return out, nil
}

// GetAncestors returns the ancestors of page from root down to its parent, in
// one query: the path segments are already the ancestors' paths, so there is
// nothing to walk.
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

	// ...WHERE path IN (...) returns rows in no particular order, so order them
	// by depth to keep the root-first guarantee this function has always had.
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

// GetSiblings returns all siblings of page (including itself), ordered by
// sort_order.
func (s *Store) GetSiblings(ctx context.Context, page *BasePage) ([]BasePage, error) {
	parentPath := parentPathOf(page.Path)
	return directChildrenQuery(ctx, s.db.WithContext(ctx), parentPath, false, s)
}

// GetChildren returns the direct children of page, ordered by sort_order.
func (s *Store) GetChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, false, s)
}

// GetLiveChildren returns the live direct children of page, ordered by
// sort_order. The filter is applied in SQL: walking the tree for public
// serving would otherwise fetch every draft and discard it in Go.
func (s *Store) GetLiveChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, true, s)
}

// directChildrenQuery matches paths exactly one segment below parentPath, in one
// range read rather than a walk of the tree.
func directChildrenQuery(ctx context.Context, q *gorm.DB, parentPath Ltree, liveOnly bool, s *Store) ([]BasePage, error) {
	q = s.childrenWhere(q.Model(&BasePage{}), parentPath)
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
//
// It is a prefix strip on two strings converted to slashes — nothing is split
// into segments, which matters because this runs once per row of a listing. The
// earlier segment-based version cost 1.2 µs and 115 allocations per URL.
func RelativeURL(base, path Ltree) string {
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

// GetPages returns the pages with the given ids, keyed by id, in one query. An
// id that names no page is absent from the map.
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
	if len(wanted) == 0 {
		return out, nil
	}
	var rows []BasePage
	if err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("id IN ?", wanted).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].ID] = rows[i]
	}
	return out, nil
}

// GetPageByURLPath resolves a public URL path to its live page (for public
// serving). The URL is converted to an ltree path by
// replacing "/" with "." and prefixing "root".
func (s *Store) GetPageByURLPath(ctx context.Context, url string) (*BasePage, error) {
	path := Ltree("root")
	for _, seg := range strings.Split(strings.Trim(url, "/"), "/") {
		if seg == "" {
			continue
		}
		path = path.ChildPath(seg)
	}
	var p BasePage
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("url_path = ? AND live = ?", string(path), true).
		First(&p).Error
	if err != nil {
		return nil, ErrNotFound
	}
	s.stampURLBases(ctx, &p)
	return &p, nil
}

// GetPageByURLPathAny returns the page at a public URL path regardless of its
// live state (used by the admin "view draft" flow).
func (s *Store) GetPageByURLPathAny(ctx context.Context, url string) (*BasePage, error) {
	path := Ltree("root")
	for _, seg := range strings.Split(strings.Trim(url, "/"), "/") {
		if seg == "" {
			continue
		}
		path = path.ChildPath(seg)
	}
	var p BasePage
	err := s.db.WithContext(ctx).Where("url_path = ?", string(path)).First(&p).Error
	if err != nil {
		return nil, ErrNotFound
	}
	return &p, nil
}

// CountByType returns the number of live pages per content type.
func (s *Store) CountByType(ctx context.Context) (map[string]int64, error) {
	type row struct {
		ContentType string
		N           int64
	}
	var rows []row
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Select("content_type, COUNT(*) as n").
		Where("live = ?", true).
		Group("content_type").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.ContentType] = r.N
	}
	return out, nil
}

// AllLivePages returns every live page ordered by URL path.
func (s *Store) AllLivePages(ctx context.Context) ([]BasePage, error) {
	var out []BasePage
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("live = ?", true).
		Order("url_path ASC").
		Find(&out).Error
	return out, err
}

// ListPages returns pages ordered by path with optional content-type filter.
// The tree fits in a dropdown only while it is small: a caller that offers one
// should prefer PageList with a limit.
func (s *Store) ListPages(ctx context.Context, contentType string) ([]BasePage, error) {
	q := s.db.WithContext(ctx).Model(&BasePage{}).Order("path ASC")
	if contentType != "" {
		q = q.Where("content_type = ?", contentType)
	}
	var out []BasePage
	return out, q.Find(&out).Error
}
