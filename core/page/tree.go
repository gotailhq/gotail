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
	"github.com/gotailhq/gotail/internal/refusal"
)

// ErrNotFound is returned when a page or site does not exist.
var ErrNotFound = errors.New("page: not found")

// ErrInvalidSlug is returned for slugs that would break the ltree path format.
var ErrInvalidSlug = refusal.New("A slug may have only lowercase letters, digits, hyphens and underscores.")

// ErrSlugTaken is returned when another page under the same parent has the slug.
var ErrSlugTaken = refusal.New("Another page here already uses this slug.")

// Store performs page tree operations against a GORM database.
type Store struct {
	db *gorm.DB
	// baseURL is the public base URL. Empty means URLs stay relative.
	baseURL string
	// postgres is true on PostgreSQL, whose path column is an ltree rather than text.
	postgres bool
	sites    atomic.Pointer[siteTable]
	// gens carries the counters of a shared cache, when one is set.
	gens *cache.Generations
}

// NewStore creates a page Store on db.
func NewStore(db *gorm.DB) *Store {
	s := &Store{db: db, postgres: db.Dialector.Name() == "postgres"}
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
func pathUpperBound(path Ltree) string { return string(path) + ".{" }

// subtreeWhere narrows q to the pages below path, plus path itself when self is true.
func (s *Store) subtreeWhere(q *gorm.DB, path Ltree, self bool) *gorm.DB {
	if s.postgres {
		if self {
			return q.Where("path = ? OR path LIKE ?", string(path), string(path)+".%")
		}
		return q.Where("path LIKE ?", string(path)+".%")
	}
	if self {
		return q.Where("path = ? OR (path >= ? AND path < ?)", string(path), string(path)+".", pathUpperBound(path))
	}
	return q.Where("path >= ? AND path < ?", string(path)+".", pathUpperBound(path))
}

// childrenWhere narrows q to the pages exactly one segment below path.
func (s *Store) childrenWhere(q *gorm.DB, path Ltree) *gorm.DB {
	if s.postgres {
		prefix := string(path.ChildPath("%"))
		return q.Where("path LIKE ? AND path NOT LIKE ?", prefix, prefix+".%")
	}
	return q.Where("path >= ? AND path < ? AND path NOT LIKE ?", string(path)+".", pathUpperBound(path), string(path)+".%.%")
}

// withoutSubtreesWhere leaves out the given paths and everything below them.
func (s *Store) withoutSubtreesWhere(q *gorm.DB, paths []string) *gorm.DB {
	if len(paths) == 0 {
		return q
	}
	conds := make([]string, 0, len(paths))
	args := make([]any, 0, len(paths)*3)
	for _, p := range paths {
		if s.postgres {
			conds = append(conds, "(path = ? OR path LIKE ?)")
			args = append(args, p, p+".%")
			continue
		}
		conds = append(conds, "(path = ? OR (path >= ? AND path < ?))")
		args = append(args, p, p+".", pathUpperBound(Ltree(p)))
	}
	return q.Where("NOT ("+strings.Join(conds, " OR ")+")", args...)
}

// SetBaseURL sets the public base URL, e.g. "https://example.com".
func (s *Store) SetBaseURL(baseURL string) { s.baseURL = strings.TrimRight(baseURL, "/") }

// stampURLBases fills in each page's URL base.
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
			p.urlBase = sites.urlBaseOf(p.Path, s.baseURL)
		}
	}
}

// stampURLs is stampURLBases for a slice of pages.
func (s *Store) stampURLs(ctx context.Context, pages []BasePage) {
	if len(pages) == 0 {
		return
	}
	sites, err := s.siteTable(ctx)
	if err != nil {
		return
	}
	for i := range pages {
		pages[i].urlBase = sites.urlBaseOf(pages[i].Path, s.baseURL)
	}
}

// DB exposes the underlying GORM handle.
func (s *Store) DB() *gorm.DB { return s.db }

// ValidateSlug checks that a slug has only a-z, 0-9, hyphens and underscores.
func ValidateSlug(slug string) error {
	if slug == "" {
		return fmt.Errorf("%w: slug must not be empty", ErrInvalidSlug)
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

// checkPathFree returns ErrSlugTaken when a page already sits at path.
func checkPathFree(tx *gorm.DB, path Ltree) error {
	var n int64
	if err := tx.Model(&BasePage{}).Where("path = ?", string(path)).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: %q", ErrSlugTaken, path.Slug())
	}
	return nil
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

// change runs fn in a transaction that is the only one changing the pages. It starts with a
// write: SQLite refuses one that reads first, when another has saved since.
func (s *Store) change(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		root := tx.Model(&BasePage{}).Where("path = ?", RootPath)
		if err := root.UpdateColumn("sort_order", gorm.Expr("sort_order")).Error; err != nil {
			return err
		}
		return fn(tx)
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
	err := tx.First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("page: reading page %d: %w", id, err)
	}
	return &p, nil
}

// GetPageByPath loads a BasePage by its materialized path.
func (s *Store) GetPageByPath(ctx context.Context, path Ltree) (*BasePage, error) {
	// Find, not First, which would log "record not found" for every 404.
	var found []BasePage
	if err := s.db.WithContext(ctx).Where("path = ?", string(path)).Limit(1).Find(&found).Error; err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	p := found[0]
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
	err := s.db.WithContext(ctx).Where("path = ?", RootPath).First(&p).Error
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
		URLPath:     RootPath,
		SortOrder:   0,
		Live:        true, // the root is always published
	}
	if err := s.db.WithContext(ctx).Create(&p).Error; err != nil {
		return nil, err
	}
	return &p, nil
}

// MigrateToAbstractRoot adds the abstract root above a legacy tree whose root is a real
// page. It returns ErrNotFound when there is no root.
func (s *Store) MigrateToAbstractRoot(ctx context.Context) error {
	var p BasePage
	err := s.db.WithContext(ctx).Where("path = ?", RootPath).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if p.ContentType == RootPageContentType {
		return nil
	}
	return s.change(ctx, func(tx *gorm.DB) error {
		res := tx.Exec("UPDATE pages SET path = 'root.' || path, url_path = 'root.' || url_path, depth = depth + 1")
		if res.Error != nil {
			return res.Error
		}
		abstract := BasePage{
			Path:        RootPath,
			Depth:       0,
			Title:       "Root",
			Slug:        "root",
			ContentType: RootPageContentType,
			URLPath:     RootPath,
			SortOrder:   0,
			Live:        true,
		}
		return tx.Create(&abstract).Error
	})
}

func refusePlace(contentType string, parent *BasePage) error {
	if IsRoot(parent) {
		return refusal.New("A page of the type %s cannot be at the top level.", contentType)
	}
	return refusal.New("A page of the type %s cannot be placed under “%s”.", contentType, parent.Title)
}

func validateBase(base *BasePage) error {
	if strings.TrimSpace(base.Title) == "" {
		return refusal.New("A title is required.")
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
	base.URLPath = base.Path
	base.ContentType = p.ContentType()

	// The hook may fill in the title or the slug, so both are checked after it.
	if err := RunBeforeSave(ctx, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}
	base.Path = parent.Path.ChildPath(base.Slug)
	base.URLPath = base.Path

	err := s.change(ctx, func(tx *gorm.DB) error {
		if err := checkPathFree(tx, base.Path); err != nil {
			return err
		}
		// Read before the insert, so the new row is not counted.
		var maxSort int
		if err := s.childrenWhere(tx.Model(&BasePage{}), parent.Path).
			Select("COALESCE(MAX(sort_order), -1)").Scan(&maxSort).Error; err != nil {
			return err
		}
		base.SortOrder = maxSort + 1
		if err := tx.Create(base).Error; err != nil {
			return err
		}
		if err := saveExtras(ctx, tx, p); err != nil {
			return err
		}
		return tx.Model(&BasePage{}).Where("id = ?", parent.ID).
			UpdateColumn("numchild", gorm.Expr("numchild + 1")).Error
	})
	if err != nil {
		return err
	}

	RunAfterSave(ctx, p)
	return nil
}

// SavePage stores p. The changes to a live page are kept as a draft, which GetDraft reads
// and Publish puts on the site.
func (s *Store) SavePage(ctx context.Context, p PageInterface) error {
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
	err := s.change(ctx, func(tx *gorm.DB) error {
		existing, err := readPage(tx, base.ID)
		if err != nil {
			return err
		}
		base.Live = existing.Live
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
	RunAfterSave(ctx, p)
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
		base.URLPath = existing.URLPath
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

// urlOf returns the stored page's URL, or "" when it has none.
func (s *Store) urlOf(ctx context.Context, id uint) string {
	p, err := s.GetPage(ctx, id)
	if err != nil {
		return ""
	}
	return p.GetURL()
}

// reportMove runs the after_move hooks when p's URL is no longer oldURL.
func (s *Store) reportMove(ctx context.Context, p PageInterface, oldURL string) {
	base := p.GetBasePage()
	s.stampURLBases(ctx, base)
	if newURL := base.GetURL(); newURL != oldURL {
		RunAfterMove(ctx, p, oldURL, newURL)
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
	newPath := string(parentPathOf(Ltree(oldPath)).ChildPath(newSlug))

	if err := s.rewriteSubtreePaths(tx, oldPath, newPath, 0); err != nil {
		return err
	}
	page.Path = Ltree(newPath)
	page.URLPath = page.Path
	return nil
}

// rewriteSubtreePaths replaces oldPrefix with newPrefix in the whole subtree and shifts
// the depths by depthDelta. On PostgreSQL the path is an ltree, so it goes row by row.
func (s *Store) rewriteSubtreePaths(tx *gorm.DB, oldPrefix, newPrefix string, depthDelta int) error {
	q := s.subtreeWhere(tx.Model(&BasePage{}), Ltree(oldPrefix), true)
	if s.postgres {
		return s.rewriteSubtreePathsPerRow(tx, oldPrefix, newPrefix, depthDelta)
	}
	from := len(oldPrefix) + 1 // substr counts from 1, so this is just past the prefix
	updates := map[string]any{
		"path":     gorm.Expr("? || substr(path, ?)", newPrefix, from),
		"url_path": gorm.Expr("? || substr(url_path, ?)", newPrefix, from),
	}
	if depthDelta != 0 {
		updates["depth"] = gorm.Expr("depth + ?", depthDelta)
	}
	return q.Updates(updates).Error
}

// rewriteSubtreePathsPerRow is rewriteSubtreePaths for an ltree path column.
func (s *Store) rewriteSubtreePathsPerRow(tx *gorm.DB, oldPrefix, newPrefix string, depthDelta int) error {
	var nodes []BasePage
	if err := s.subtreeWhere(tx.Model(&BasePage{}), Ltree(oldPrefix), true).
		Order("path ASC").
		Find(&nodes).Error; err != nil {
		return err
	}
	for i := range nodes {
		n := &nodes[i]
		np := Ltree(newPrefix + strings.TrimPrefix(string(n.Path), oldPrefix))
		updates := map[string]any{"path": string(np), "url_path": string(np)}
		if depthDelta != 0 {
			updates["depth"] = n.Depth + depthDelta
		}
		if err := tx.Model(&BasePage{}).Where("id = ?", n.ID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// Publish makes p's content the live version of the page. It replaces any draft.
func (s *Store) Publish(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if err := validateBase(base); err != nil {
		return err
	}

	oldURL := s.urlOf(ctx, base.ID)
	renamed := false
	now := time.Now().UTC()
	err := s.change(ctx, func(tx *gorm.DB) error {
		existing, err := readPage(tx, base.ID)
		if err != nil {
			return err
		}
		updates := map[string]any{
			"live":                    true,
			"has_unpublished_changes": false,
			"last_published_at":       now,
		}
		if existing.FirstPublishedAt == nil {
			updates["first_published_at"] = now
		}
		renamed, err = s.writePage(ctx, tx, existing, p, updates)
		return err
	})
	if err != nil {
		return err
	}

	base.Live = true
	base.HasUnpublishedChanges = false
	base.LastPublishedAt = &now
	if renamed {
		s.siteChanged(ctx)
	}
	RunAfterPublish(ctx, p)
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
	if err := s.db.WithContext(ctx).Model(&BasePage{}).Where("id = ?", base.ID).
		UpdateColumns(map[string]any{"live": false, "has_unpublished_changes": false}).Error; err != nil {
		return err
	}
	base.Live = false
	base.HasUnpublishedChanges = false
	RunAfterUnpublish(ctx, p)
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
	if p.Path.IsAncestorOf(newParent.Path) {
		return refusal.New("“%s” cannot be moved under “%s”, which is one of its own pages.", p.Title, newParent.Title)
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

	oldPrefix := string(p.Path)
	newPrefix := string(newParent.Path.ChildPath(p.Path.Slug())) // p.Slug may be a draft's
	newDepthBase := newParent.Depth + 1
	oldURL := s.urlOf(ctx, p.ID)

	err = s.change(ctx, func(tx *gorm.DB) error {
		if newPrefix != oldPrefix {
			if err := checkPathFree(tx, Ltree(newPrefix)); err != nil {
				return err
			}
		}
		// Descendants keep their parents, so their types need no check.
		if err := s.rewriteSubtreePaths(tx, oldPrefix, newPrefix, newDepthBase-p.Depth); err != nil {
			return err
		}

		var maxSort int
		if err := s.childrenWhere(tx.Model(&BasePage{}), newParent.Path).
			Select("COALESCE(MAX(sort_order), -1)").Scan(&maxSort).Error; err != nil {
			return err
		}
		if err := tx.Model(&BasePage{}).Where("id = ?", p.ID).
			UpdateColumn("sort_order", maxSort+1).Error; err != nil {
			return err
		}

		oldParentPath := parentPathOf(p.Path)
		if oldParentPath != "" {
			var oldParent BasePage
			if err := tx.Where("path = ?", string(oldParentPath)).First(&oldParent).Error; err == nil {
				if err := tx.Model(&BasePage{}).Where("id = ?", oldParent.ID).
					UpdateColumn("numchild", decrementNumChild).Error; err != nil {
					return err
				}
			}
		}
		return tx.Model(&BasePage{}).Where("id = ?", newParent.ID).
			UpdateColumn("numchild", gorm.Expr("numchild + 1")).Error
	})
	if err != nil {
		return err
	}

	s.siteChanged(ctx)
	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		return err
	}
	p.Path, p.URLPath, p.Depth, p.SortOrder = stored.Path, stored.URLPath, stored.Depth, stored.SortOrder
	if moved != nil {
		*moved.GetBasePage() = *stored
		s.reportMove(ctx, moved, oldURL)
	}
	return nil
}

// DeletePage soft-deletes the page and everything below it. Without cascade it refuses a
// page that has children. The page types' own fields are deleted permanently.
func (s *Store) DeletePage(ctx context.Context, p *BasePage, cascade bool) error {
	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		return err
	}
	if IsRoot(stored) {
		return refusal.New("The root page cannot be deleted.")
	}
	descendants, err := s.GetDescendants(ctx, stored)
	if err != nil {
		return err
	}
	if len(descendants) > 0 && !cascade {
		return refusal.New("“%s” has pages below it.", stored.Title)
	}
	// Loaded before the delete, for the after_delete hooks.
	var deleted []PageInterface
	for _, base := range append([]BasePage{*stored}, descendants...) {
		if full, err := MaterializePage(ctx, s.db, &base); err == nil {
			deleted = append(deleted, full)
		}
	}

	err = s.change(ctx, func(tx *gorm.DB) error {
		var ids []uint
		if err := s.subtreeWhere(tx.Model(&BasePage{}), stored.Path, true).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteExtras(ctx, tx, ids); err != nil {
			return err
		}
		if err := deleteDrafts(tx, ids...); err != nil {
			return err
		}
		if err := s.subtreeWhere(tx.Model(&BasePage{}), stored.Path, true).Delete(nil).Error; err != nil {
			return err
		}
		oldParentPath := parentPathOf(stored.Path)
		if oldParentPath != "" {
			var oldParent BasePage
			if err := tx.Where("path = ?", string(oldParentPath)).First(&oldParent).Error; err == nil {
				return tx.Model(&BasePage{}).Where("id = ?", oldParent.ID).
					UpdateColumn("numchild", decrementNumChild).Error
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, full := range deleted {
		RunAfterDelete(ctx, full)
	}
	return nil
}

// ReorderPage sets the position of p among its siblings.
func (s *Store) ReorderPage(ctx context.Context, p *BasePage, newIndex int) error {
	var siblings []BasePage
	parentPath := parentPathOf(p.Path)
	err := s.childrenWhere(s.db.WithContext(ctx).Model(&BasePage{}), parentPath).
		Order("sort_order ASC, id ASC").
		Find(&siblings).Error
	if err != nil {
		return err
	}
	ids := make([]uint, 0, len(siblings))
	for i := range siblings {
		if siblings[i].ID != p.ID {
			ids = append(ids, siblings[i].ID)
		}
	}
	if len(ids) == len(siblings) {
		return ErrNotFound
	}
	newIndex = min(max(newIndex, 0), len(ids))
	ids = slices.Insert(ids, newIndex, p.ID)

	return s.change(ctx, func(tx *gorm.DB) error {
		cases := make([]string, 0, len(ids))
		args := make([]any, 0, len(ids)*2)
		for i, id := range ids {
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, id, i)
		}
		err := tx.Model(&BasePage{}).Where("id IN ?", ids).
			UpdateColumn("sort_order", gorm.Expr("CASE id "+strings.Join(cases, " ")+" ELSE sort_order END", args...)).Error
		if err != nil {
			return err
		}
		p.SortOrder = newIndex
		return nil
	})
}

// decrementNumChild is numchild - 1, never below zero.
var decrementNumChild = gorm.Expr("CASE WHEN numchild > 0 THEN numchild - 1 ELSE 0 END")

func parentPathOf(path Ltree) Ltree {
	segs := path.Segments()
	if len(segs) <= 1 {
		return ""
	}
	return Ltree(strings.Join(segs[:len(segs)-1], "."))
}
