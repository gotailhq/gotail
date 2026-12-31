package page

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"gotail.org/internal/changes"
	"gotail.org/internal/lookup"
)

// Places returns the pages with these IDs, by ID. They only know where they are, URL and Site, and whether they are Live.
func (s *Store) Places(ctx context.Context, ids ...uint) (map[uint]BasePage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var pages []BasePage
	if err := s.db.WithContext(ctx).Select("id", "path", "live").Where("id IN ?", ids).Find(&pages).Error; err != nil {
		return nil, err
	}
	s.stampURLs(ctx, pages)
	byID := make(map[uint]BasePage, len(pages))
	for _, p := range pages {
		byID[p.ID] = p
	}
	return byID, nil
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

// GetChildren returns the direct children of page, ordered by sort_order.
func (s *Store) GetChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, false, s)
}

// GetLiveChildren returns the live direct children of page, ordered by sort_order.
func (s *Store) GetLiveChildren(ctx context.Context, page *BasePage) ([]BasePage, error) {
	return directChildrenQuery(ctx, s.db.WithContext(ctx), page.Path, true, s)
}

// UsualTypes returns the types of the pages directly below path, or of all pages when path is empty and the top level does not
// count. The most frequent one comes first.
func (s *Store) UsualTypes(ctx context.Context, path Path) (types []string, err error) {
	q := s.db.WithContext(ctx).Model(&BasePage{})
	if path == "" {
		q = q.Where("depth > 1")
	} else {
		q = childrenWhere(q, path)
	}
	err = q.Group("content_type").Order("COUNT(*) DESC, content_type").Pluck("content_type", &types).Error
	return types, err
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

// Visited is GetPageByPath with the number of changes that visitors could see so far, from the same question.
func (s *Store) Visited(ctx context.Context, path Path) (*BasePage, int64, error) {
	var found struct {
		BasePage
		Changes int64
	}
	if path == "" {
		return nil, 0, ErrNotFound
	}
	q, err := selectWith(s.db.WithContext(ctx), &BasePage{}, "("+changes.SiteCount+") AS changes")
	if err != nil {
		return nil, 0, err
	}
	err = lookup.First(q.Where("path = ?", string(path)), &found)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	s.stampURL(ctx, &found.BasePage)
	return &found.BasePage, found.Changes, nil
}

// selectWith selects the columns of a table and something else along with them. By name: PostgreSQL refuses a prepared SELECT * once a
// newer server has added a column.
func selectWith(db *gorm.DB, model any, also string) (*gorm.DB, error) {
	stmt := &gorm.Statement{DB: db}
	err := stmt.Parse(model)
	if err != nil {
		return nil, err
	}
	return db.Model(model).Select(append(slices.Clone(stmt.Schema.DBNames), also)), nil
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
	// IDs keeps these pages; nil keeps every one.
	IDs []uint
	// ChildrenOf keeps the pages right below this path, in the order that editors gave them.
	ChildrenOf Path
	// Below keeps every page below this path, whatever its level.
	Below Path
	// Show keeps some pages, and gives them another order.
	Show Show
	// Types keeps pages of these content types; nil keeps every one.
	Types []string
	// Live keeps published pages only.
	Live bool
	// Search keeps pages whose title contains it.
	Search string
	// NoSubtree leaves out these page IDs and everything below them.
	NoSubtree []uint
	// Limit and Offset page the result; Limit 0 means every row.
	Limit  int
	Offset int
}

// Show says which pages somebody looks for.
type Show string

const (
	ShowChanged Show = "changed" // all, and those first that were saved last
	ShowDrafts  Show = "drafts"  // that are not online, or have changes that are not
	ShowWaiting Show = "waiting" // for a review, and not for a set time
	ShowPlanned Show = "planned" // for a set time, the next one first, with those that could not go online
)

// narrow returns q with the pages of s only, and their order.
func (s Show) narrow(q *gorm.DB) (*gorm.DB, string) {
	last := "latest_revision_id DESC NULLS LAST, id DESC"
	about := func(model any) *gorm.DB { return q.Session(&gorm.Session{NewDB: true}).Model(model).Select("page_id") }
	switch s {
	case ShowDrafts:
		return q.Where("live = ? OR has_unpublished_changes = ?", false, true), last
	case ShowWaiting:
		return q.Where("id IN (?)", about(&Review{}).Where("status = ? AND page_id NOT IN (?)", ReviewWaiting, about(&Schedule{}).Where("failure = ''"))), last
	case ShowPlanned:
		return q.Where("id IN (?)", about(&Schedule{})), "(SELECT at FROM gotail_page_schedules WHERE page_id = gotail_pages.id), id"
	}
	return q, last
}

// PageList returns the pages matching q, by path or as children, and the total before paging. The hidden root is only there for who asks for
// its ID alone.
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
	if len(q.IDs) > 0 {
		tx = tx.Where("id IN ?", q.IDs)
	}
	if len(q.IDs) != 1 {
		tx = tx.Where("depth > 0")
	}
	if q.ChildrenOf != "" {
		tx = childrenWhere(tx, q.ChildrenOf)
		order = "sort_order, id"
	}
	if q.Below != "" {
		tx = subtreeWhere(tx, q.Below, false)
	}
	if q.Show != "" {
		tx, order = q.Show.narrow(tx)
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

	var out []BasePage
	total, err := lookup.Page(tx.Order(order), q.Limit, q.Offset, &out)
	s.stampURLs(ctx, out)
	return out, total, err
}

// HasLivePages reports whether the page or one below it is online.
func (s *Store) HasLivePages(ctx context.Context, p *BasePage) (bool, error) {
	var found []uint
	err := subtreeWhere(s.db.WithContext(ctx).Model(&BasePage{}), p.Path, true).Where("live = ?", true).Limit(1).Pluck("id", &found).Error
	return len(found) > 0, err
}
