package page

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gotailhq/gotail/core/cache"
	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/seo"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
	"github.com/gotailhq/gotail/internal/rowlock"
	"github.com/gotailhq/gotail/internal/txctx"
)

// ErrNotFound is returned when a page or site does not exist.
var ErrNotFound = errors.New("page: not found")

// ErrInvalidSlug is returned for slugs that a path or URL cannot hold.
var ErrInvalidSlug = refusal.On("slug", "A slug may have only lowercase letters, digits, hyphens and underscores.")

// ErrSlugTaken is returned when another page under the same parent has the slug.
var ErrSlugTaken = refusal.Taken("slug", "Another page here already uses this slug.")

// Store performs page tree operations against a GORM database.
type Store struct {
	db *gorm.DB
	// baseURL is the public base URL. Empty means URLs stay relative.
	baseURL string
	sites   atomic.Pointer[siteTable]
	// gens carries the counters of a shared cache, when one is set.
	gens *cache.Generations
}

// NewStore creates a page Store on db.
func NewStore(db *gorm.DB) *Store {
	s := &Store{db: db}
	if g := defaultGens.Load(); g != nil {
		s.gens = g
	}
	return s
}

// UseCache shares site changes with other instances through c.
func (s *Store) UseCache(c cache.Cache) *Store {
	s.gens = cache.NewGenerations(c)
	return s
}

// pathUpperBound is the exclusive end of a subtree's path range: "{" sorts after every
// character a slug may hold.
func pathUpperBound(path Path) string { return string(path) + ".{" }

// subtreeWhere narrows q to the pages below path, plus path itself when self is true.
func subtreeWhere(q *gorm.DB, path Path, self bool) *gorm.DB {
	if self {
		return q.Where("path = ? OR (path >= ? AND path < ?)", string(path), string(path)+".", pathUpperBound(path))
	}
	return q.Where("path >= ? AND path < ?", string(path)+".", pathUpperBound(path))
}

// childrenWhere narrows q to the pages exactly one segment below path.
func childrenWhere(q *gorm.DB, path Path) *gorm.DB {
	return subtreeWhere(q, path, false).Where("path NOT LIKE ?", string(path)+".%.%")
}

// withoutSubtreesWhere leaves out the given paths and everything below them.
func withoutSubtreesWhere(q *gorm.DB, paths []string) *gorm.DB {
	for _, p := range paths {
		q = q.Where("NOT (path = ? OR (path >= ? AND path < ?))", p, p+".", pathUpperBound(Path(p)))
	}
	return q
}

// SetBaseURL sets the public base URL, e.g. "https://example.com".
func (s *Store) SetBaseURL(baseURL string) {
	s.baseURL = strings.TrimRight(baseURL, "/")
	s.sites.Store(nil)
}

func (s *Store) BaseURL() string { return s.baseURL }

func (s *Store) stampURLBases(ctx context.Context, pages ...*BasePage) {
	if len(pages) == 0 {
		return
	}
	sites, err := s.siteTable(ctx)
	if err != nil {
		return
	}
	for _, p := range pages {
		if p != nil {
			p.urlBase = sites.urlBaseOf(p.Path)
		}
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

func (s *Store) DB() *gorm.DB { return s.db }

// hookContext lets the hooks see what a transaction of the project has written so far.
func (s *Store) hookContext(ctx context.Context) context.Context {
	if _, ok := s.db.Statement.ConnPool.(gorm.TxCommitter); ok {
		return txctx.With(ctx, s.db)
	}
	return ctx
}

const maxSlugLength = 255

// ValidateSlug checks that a slug has only a-z, 0-9, hyphens and underscores.
func ValidateSlug(slug string) error {
	if slug == "" {
		return fmt.Errorf("%w: slug must not be empty", ErrInvalidSlug)
	}
	if len(slug) > maxSlugLength {
		return fmt.Errorf("%w (%w)", refusal.On("slug", "The slug must be at most %d characters.", maxSlugLength), ErrInvalidSlug)
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
		}
	}
	return nil
}

// ownNames are what GoTail answers itself, right below the front page of a site.
var ownNames = []string{"admin", "media", "static"}

func checkPathFree(tx *gorm.DB, path Path) error {
	var n int64
	if slices.Contains(ownNames, path.Slug()) {
		front := tx.Model(&BasePage{}).Select("id").Where("path = ?", string(parentPathOf(path)))
		if err := tx.Model(&Site{}).Where("root_page_id IN (?)", front).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%w)", refusal.On("slug", "GoTail itself is at /%s. Please choose another slug.", path.Slug()), ErrSlugTaken)
		}
	}
	if err := tx.Model(&BasePage{}).Where("path = ?", string(path)).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: %q", ErrSlugTaken, path.Slug())
	}
	return nil
}

func checkFront(tx *gorm.DB, id uint) error {
	var front Path
	if err := tx.Model(&BasePage{}).Select("path").Where("id = ?", id).Scan(&front).Error; err != nil {
		return err
	}
	var below []Path
	for _, name := range ownNames {
		below = append(below, front.ChildPath(name))
	}
	var hidden []BasePage
	if err := tx.Where("path IN ?", below).Limit(1).Find(&hidden).Error; err != nil || len(hidden) == 0 {
		return err
	}
	return refusal.On("root_page", "The page %s would be at /%s, where GoTail itself is. Please give it another slug first.", hidden[0].Title, hidden[0].Slug)
}

// parentAllowsChildType reports whether parentCT accepts childCT. Unknown parents do.
func parentAllowsChildType(parentCT, childCT string) bool {
	proto, ok := LookupPageType(parentCT)
	if !ok {
		return true
	}
	allowed := proto.AllowedChildTypes()
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == childCT {
			return true
		}
	}
	return false
}

func childAllowsParentType(p PageInterface, parentCT string) bool {
	allowed := p.AllowedParentTypes()
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == parentCT {
			return true
		}
	}
	return false
}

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

// GetPage loads a BasePage by ID.
func (s *Store) GetPage(ctx context.Context, id uint) (*BasePage, error) {
	p, err := readPage(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, err
	}
	s.stampURLBases(ctx, p)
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

// GetPageByPath loads a BasePage by its materialized path.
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
	s.stampURLBases(ctx, &p)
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

// EnsureAbstractRoot returns the abstract root page, creating it if needed.
func (s *Store) EnsureAbstractRoot(ctx context.Context) (*BasePage, error) {
	var p BasePage
	err := lookup.First(s.db.WithContext(ctx).Where("path = ?", RootPath), &p)
	if err == nil {
		return &p, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	p = BasePage{
		Path:        RootPath,
		Depth:       0,
		Title:       "Root",
		Slug:        "root",
		ContentType: RootPageContentType,
		SortOrder:   0,
		Live:        true, // the root is always published
	}
	if err := s.db.WithContext(ctx).Create(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

func refusePlace(contentType string, parent *BasePage) error {
	if IsRoot(parent) {
		return refusal.New("A page of the type “%s” cannot be at the top level.", TypeLabel(contentType))
	}
	return refusal.New("A page of the type “%s” cannot be placed under “%s”.", TypeLabel(contentType), parent.Title)
}

func validateBase(base *BasePage) error {
	if strings.TrimSpace(base.Title) == "" {
		return refusal.On("title", "A title is required.")
	}
	return ValidateSlug(base.Slug)
}

// CreatePage inserts p under parent, as its last child.
func (s *Store) CreatePage(ctx context.Context, parent *BasePage, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if !parentAllowsChildType(parent.ContentType, p.ContentType()) {
		return refusePlace(p.ContentType(), parent)
	}
	if !childAllowsParentType(p, parent.ContentType) {
		return refusePlace(p.ContentType(), parent)
	}

	base.Path = parent.Path.ChildPath(base.Slug)
	base.Depth = parent.Depth + 1
	base.ContentType = p.ContentType()

	// The hook may fill in the title or the slug, so both are checked after it.
	if err := RunBeforeSave(ctx, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}
	err := s.change(ctx, func(tx *gorm.DB) error {
		above, err := readPage(tx, parent.ID)
		if err != nil {
			return err
		}
		base.Path, base.Depth = above.Path.ChildPath(base.Slug), above.Depth+1
		if err := checkPathFree(tx, base.Path); err != nil {
			return err
		}
		if base.SortOrder, err = nextSortOrder(tx, above.Path); err != nil {
			return err
		}
		if err := tx.Create(base).Error; err != nil {
			return err
		}
		if err := saveExtras(ctx, tx, p); err != nil {
			return err
		}
		return countChild(tx, above.Path, 1)
	})
	if err != nil {
		return err
	}

	s.stampURLBases(ctx, base)
	RunAfterSave(s.hookContext(ctx), p)
	return nil
}

func nextSortOrder(tx *gorm.DB, parent Path) (int, error) {
	var last int
	err := childrenWhere(tx.Model(&BasePage{}), parent).Select("COALESCE(MAX(sort_order), -1)").Scan(&last).Error
	return last + 1, err
}

func countChild(tx *gorm.DB, parent Path, change int) error {
	return tx.Model(&BasePage{}).Where("path = ?", string(parent)).
		UpdateColumn("numchild", gorm.Expr("numchild + ?", change)).Error
}

// takePlace gives p the place in the tree that is stored now. It may have moved since p
// was read.
func (p *BasePage) takePlace(stored *BasePage) {
	p.Path, p.Depth, p.NumChild, p.SortOrder, p.Live = stored.Path, stored.Depth, stored.NumChild, stored.SortOrder, stored.Live
}

// SavePage stores p. The changes to a live page are kept as a draft, which GetDraft reads
// and Publish puts on the site.
func (s *Store) SavePage(ctx context.Context, p PageInterface, when ...Condition) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if err := RunBeforeSave(ctx, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}

	oldURL := s.urlOf(ctx, base.ID)
	renamed := false
	err := s.changePage(ctx, base.ID, when, func(tx *gorm.DB, existing *BasePage) (err error) {
		base.takePlace(existing)
		if existing.Live && !IsRoot(existing) {
			return saveDraft(ctx, tx, existing, p)
		}
		base.HasUnpublishedChanges = false
		renamed, err = s.writePage(ctx, tx, existing, p, map[string]any{"has_unpublished_changes": false})
		return err
	})
	if err != nil {
		return err
	}

	if renamed {
		s.siteChanged(ctx)
	}
	s.stampURLBases(ctx, base)
	RunAfterSave(s.hookContext(ctx), p)
	if renamed {
		s.reportMove(ctx, p, oldURL)
	}
	return nil
}

// writePage writes p's content over the stored page existing, with the columns in updates,
// and drops its draft. A changed slug rewrites the paths of the whole subtree, except on
// the root, whose path is fixed.
func (s *Store) writePage(ctx context.Context, tx *gorm.DB, existing *BasePage, p PageInterface, updates map[string]any) (renamed bool, err error) {
	base := p.GetBasePage()
	if !IsRoot(existing) && existing.Slug != base.Slug {
		if err := checkPathFree(tx, parentPathOf(existing.Path).ChildPath(base.Slug)); err != nil {
			return false, err
		}
		if err := s.renameSubtreePaths(tx, existing, base.Slug); err != nil {
			return false, err
		}
		base.Path = existing.Path
		renamed = true
	}
	// A map, because Updates skips the zero values of a struct.
	updates["title"] = base.Title
	updates["slug"] = base.Slug
	for column, value := range seoColumns(base.SEOFields) {
		updates[column] = value
	}
	if err := tx.Model(&BasePage{}).Where("id = ?", base.ID).Updates(updates).Error; err != nil {
		return false, err
	}
	if err := deleteDrafts(tx, base.ID); err != nil {
		return false, err
	}
	return renamed, saveExtras(ctx, tx, p)
}

func (s *Store) urlOf(ctx context.Context, id uint) string {
	p, err := s.GetPage(ctx, id)
	if err != nil {
		return ""
	}
	return p.URL()
}

// reportMove runs the after_move hooks when p's URL is no longer oldURL.
func (s *Store) reportMove(ctx context.Context, p PageInterface, oldURL string) {
	if newURL := p.GetBasePage().URL(); newURL != oldURL {
		RunAfterMove(s.hookContext(ctx), p, oldURL, newURL)
	}
}

// seoColumns must list every SEO field: writePage writes only these.
func seoColumns(s seo.SEOFields) map[string]any {
	return map[string]any{
		"meta_title":       s.MetaTitle,
		"meta_description": s.MetaDescription,
		"og_title":         s.OGTitle,
		"og_description":   s.OGDescription,
		"og_image_id":      s.OGImageID,
		"canonical_url":    s.CanonicalURL,
		"no_index":         s.NoIndex,
	}
}

// renameSubtreePaths renames page's own path segment to newSlug in its whole subtree.
func (s *Store) renameSubtreePaths(tx *gorm.DB, page *BasePage, newSlug string) error {
	oldPath := string(page.Path)
	newPath := string(parentPathOf(Path(oldPath)).ChildPath(newSlug))

	if err := s.rewriteSubtreePaths(tx, oldPath, newPath, 0); err != nil {
		return err
	}
	page.Path = Path(newPath)
	return nil
}

// rewriteSubtreePaths replaces oldPrefix with newPrefix in the whole subtree and shifts
// the depths by depthDelta.
func (s *Store) rewriteSubtreePaths(tx *gorm.DB, oldPrefix, newPrefix string, depthDelta int) error {
	from := len(oldPrefix) + 1 // substr counts from 1, so this is just past the prefix
	updates := map[string]any{"path": gorm.Expr("? || substr(path, ?)", newPrefix, from)}
	if depthDelta != 0 {
		updates["depth"] = gorm.Expr("depth + ?", depthDelta)
	}
	return subtreeWhere(tx.Model(&BasePage{}), Path(oldPrefix), true).Updates(updates).Error
}

// Publish makes p's content the live version of the page. It replaces any draft.
func (s *Store) Publish(ctx context.Context, p PageInterface) error { return s.PublishBy(ctx, p, 0) }

func (s *Store) publish(ctx context.Context, p PageInterface, when []Condition, also func(tx *gorm.DB) error) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if err := validateBase(base); err != nil {
		return err
	}

	oldURL := s.urlOf(ctx, base.ID)
	renamed := false
	now := time.Now()
	err := s.changePage(ctx, base.ID, when, func(tx *gorm.DB, existing *BasePage) (err error) {
		base.takePlace(existing)
		updates := map[string]any{
			"live":                    true,
			"has_unpublished_changes": false,
			"last_published_at":       now,
		}
		if existing.FirstPublishedAt == nil {
			updates["first_published_at"] = now
		}
		if renamed, err = s.writePage(ctx, tx, existing, p, updates); err != nil {
			return err
		}
		return also(tx)
	})
	if err != nil {
		return err
	}

	base.Live = true
	base.HasUnpublishedChanges = false
	base.LastPublishedAt = &now
	s.siteChanged(ctx)
	s.stampURLBases(ctx, base)
	RunAfterPublish(s.hookContext(ctx), p)
	if renamed {
		s.reportMove(ctx, p, oldURL)
	}
	return nil
}

// Unpublish takes the page offline. A draft is kept for GetDraft.
func (s *Store) Unpublish(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	err := s.changePage(ctx, base.ID, nil, func(tx *gorm.DB, existing *BasePage) error {
		base.takePlace(existing)
		return tx.Model(existing).UpdateColumns(map[string]any{"live": false, "has_unpublished_changes": false}).Error
	})
	if err != nil {
		return err
	}
	base.Live = false
	base.HasUnpublishedChanges = false
	s.siteChanged(ctx)
	s.stampURLBases(ctx, base)
	RunAfterUnpublish(s.hookContext(ctx), p)
	return nil
}

// MovePage moves p and its descendants under newParent, as its last child.
func (s *Store) MovePage(ctx context.Context, p *BasePage, newParent *BasePage) error {
	if IsRoot(p) {
		return refusal.New("The root page cannot be moved.")
	}
	if p.ID == newParent.ID {
		return refusal.New("A page cannot be moved under itself.")
	}
	destCT := newParent.ContentType
	if IsRoot(newParent) {
		destCT = RootPageContentType
	}
	if !parentAllowsChildType(destCT, p.ContentType) {
		return refusePlace(p.ContentType, newParent)
	}
	moved, err := MaterializePage(ctx, s.db, p)
	if err == nil && !childAllowsParentType(moved, destCT) {
		return refusePlace(p.ContentType, newParent)
	}

	oldURL := s.urlOf(ctx, p.ID)

	err = s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		dest, err := readPage(tx, newParent.ID)
		if err != nil {
			return err
		}
		if stored.Path.IsAncestorOf(dest.Path) {
			return refusal.New("“%s” cannot be moved under “%s”, which is one of its own pages.", stored.Title, dest.Title)
		}
		path := dest.Path.ChildPath(stored.Path.Slug()) // p.Slug may be a draft's
		if path != stored.Path {
			if err := checkPathFree(tx, path); err != nil {
				return err
			}
		}
		last, err := nextSortOrder(tx, dest.Path)
		if err != nil {
			return err
		}
		if err := tx.Model(stored).UpdateColumn("sort_order", last).Error; err != nil {
			return err
		}
		if err := countChild(tx, parentPathOf(stored.Path), -1); err != nil {
			return err
		}
		if err := countChild(tx, dest.Path, 1); err != nil {
			return err
		}
		// Descendants keep their parents, so their types need no check.
		return s.rewriteSubtreePaths(tx, string(stored.Path), string(path), dest.Depth+1-stored.Depth)
	})
	if err != nil {
		return err
	}

	s.siteChanged(ctx)
	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		return err
	}
	p.Path, p.Depth, p.SortOrder = stored.Path, stored.Depth, stored.SortOrder
	if moved != nil {
		*moved.GetBasePage() = *stored
		s.reportMove(ctx, moved, oldURL)
	}
	return nil
}

// DeletePage soft-deletes the page and everything below it. Without cascade it refuses a
// page that has children. The page types' own fields are deleted permanently.
func (s *Store) DeletePage(ctx context.Context, p *BasePage, cascade bool) error {
	var deleted []PageInterface // for the after_delete hooks
	err := s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		if IsRoot(stored) {
			return refusal.New("The root page cannot be deleted.")
		}
		var pages []BasePage
		if err := subtreeWhere(tx, stored.Path, true).Order("path").Find(&pages).Error; err != nil {
			return err
		}
		if len(pages) > 1 && !cascade {
			return refusal.New("“%s” has pages below it.", stored.Title)
		}
		if deleted, err = MaterializePages(ctx, tx, pages); err != nil {
			return err
		}
		section := subtreeWhere(tx.Model(&BasePage{}).Select("id"), stored.Path, true)
		var sites []Site
		if err := tx.Where("root_page_id IN (?)", section).Limit(1).Find(&sites).Error; err != nil {
			return err
		}
		if len(sites) > 0 {
			return refusal.New("The site %s starts at this page or at one below it. Give the site another root page first.", sites[0].Hostname)
		}
		if err := deleteExtras(ctx, tx, section); err != nil {
			return err
		}
		if err := deleteDrafts(tx, section); err != nil {
			return err
		}
		if err := tx.Where("page_id IN (?)", section).Delete(&Review{}).Error; err != nil {
			return err
		}
		if err := subtreeWhere(tx, stored.Path, true).Delete(&BasePage{}).Error; err != nil {
			return err
		}
		return countChild(tx, parentPathOf(stored.Path), -1)
	})
	if err != nil {
		return err
	}

	s.siteChanged(ctx)
	for _, full := range deleted {
		s.stampURLBases(ctx, full.GetBasePage())
		RunAfterDelete(s.hookContext(ctx), full)
	}
	return nil
}

// ReorderPage sets the position of p among its siblings.
func (s *Store) ReorderPage(ctx context.Context, p *BasePage, newIndex int) error {
	defer s.siteChanged(ctx)
	return s.change(ctx, func(tx *gorm.DB) error {
		stored, err := readPage(tx, p.ID)
		if err != nil {
			return err
		}
		var ids []uint
		if err := childrenWhere(tx.Model(&BasePage{}), parentPathOf(stored.Path)).Where("id <> ?", p.ID).
			Order("sort_order, id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		newIndex = min(max(newIndex, 0), len(ids))
		ids = slices.Insert(ids, newIndex, p.ID)
		cases := make([]string, 0, len(ids))
		args := make([]any, 0, len(ids)*2)
		for i, id := range ids {
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, id, i)
		}
		err = tx.Model(&BasePage{}).Where("id IN ?", ids).
			UpdateColumn("sort_order", gorm.Expr("CASE id "+strings.Join(cases, " ")+" ELSE sort_order END", args...)).Error
		if err != nil {
			return err
		}
		p.SortOrder = newIndex
		return nil
	})
}

func parentPathOf(path Path) Path {
	segs := path.Segments()
	if len(segs) <= 1 {
		return ""
	}
	return Path(strings.Join(segs[:len(segs)-1], "."))
}
