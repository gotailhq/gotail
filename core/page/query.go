package page

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// GetDescendants returns all descendants of page, excluding the page itself,
// ordered by path (`WHERE path <@ 'root.blog'`; the
// portable prefix form is used here).
func (s *Store) GetDescendants(ctx context.Context, page *BasePage) ([]BasePage, error) {
	var out []BasePage
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("path LIKE ?", string(page.Path)+".%").
		Order("path ASC").
		Find(&out).Error
	return out, err
}

// GetLiveDescendants returns the live descendants of page (excluding it),
// ordered by path — for sitemaps and navigation.
func (s *Store) GetLiveDescendants(ctx context.Context, page *BasePage) ([]BasePage, error) {
	var out []BasePage
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("path LIKE ? AND live = ?", string(page.Path)+".%", true).
		Order("path ASC").
		Find(&out).Error
	return out, err
}

// GetAncestors returns the ancestors of page from root down to its parent
// (parse path, query by IDs).
func (s *Store) GetAncestors(ctx context.Context, page *BasePage) ([]BasePage, error) {
	segs := page.Path.Segments()
	if len(segs) <= 1 {
		return nil, nil
	}
	var out []BasePage
	for i := 0; i < len(segs)-1; i++ {
		prefix := strings.Join(segs[:i+1], ".")
		var p BasePage
		if err := s.db.WithContext(ctx).Where("path = ?", prefix).First(&p).Error; err != nil {
			return nil, ErrNotFound
		}
		out = append(out, p)
	}
	return out, nil
}

// GetSiblings returns all siblings of page (including itself), ordered by
// sort_order.
func (s *Store) GetSiblings(ctx context.Context, page *BasePage) ([]BasePage, error) {
	parentPath := parentPathOf(page.Path)
	return directChildrenQuery(s.db.WithContext(ctx), parentPath)
}

// GetChildren returns the direct children of page, ordered by sort_order.
func (s *Store) GetChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(s.db.WithContext(ctx), page.Path)
}

// directChildrenQuery matches paths exactly one segment below parentPath:
// `path LIKE 'p.%' AND path NOT LIKE 'p.%.%'` (portable across SQLite and
// PostgreSQL; on PostgreSQL the equivalent indexed operator is `path <@ p`).
func directChildrenQuery(q *gorm.DB, parentPath Ltree) ([]BasePage, error) {
	prefix := string(parentPath.ChildPath("%"))
	var out []BasePage
	err := q.Model(&BasePage{}).
		Where("path LIKE ? AND path NOT LIKE ?", prefix, prefix+".%").
		Order("sort_order ASC, id ASC").
		Find(&out).Error
	return out, err
}

// RelativeURL returns the public URL of a page under base ("/" for base
// itself), or "" when the page is not under base.
func RelativeURL(base, path Ltree) string {
	if !base.IsAncestorOf(path) {
		return ""
	}
	segs := path.Segments()
	rootSegs := base.Segments()
	if len(segs) == len(rootSegs) {
		return "/"
	}
	out := ""
	for _, s := range segs[len(rootSegs):] {
		out += "/" + s
	}
	return out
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
func (s *Store) ListPages(ctx context.Context, contentType string) ([]BasePage, error) {
	q := s.db.WithContext(ctx).Model(&BasePage{}).Order("path ASC")
	if contentType != "" {
		q = q.Where("content_type = ?", contentType)
	}
	var out []BasePage
	return out, q.Find(&out).Error
}
