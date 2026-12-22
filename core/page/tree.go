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
)

// ErrNotFound is returned when a page or site does not exist.
var ErrNotFound = errors.New("page: not found")

// ErrInvalidSlug is returned for slugs that would break the ltree path format.
var ErrInvalidSlug = errors.New("page: invalid slug")

// ErrSlugTaken is returned when another page under the same parent has the slug.
var ErrSlugTaken = errors.New("page: another page here already uses this slug")

// Store performs page tree operations against a GORM database.
type Store struct {
	db *gorm.DB
	// baseURL is the public base URL. Empty means URLs stay relative.
	baseURL string
	// postgres is true on PostgreSQL, whose path column is an ltree rather than text.
	postgres bool
	// writes counts the sites this Store has written.
	writes atomic.Int64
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

// stampURLBases fills in each page's URL base, resolving the site root once for all.
func (s *Store) stampURLBases(ctx context.Context, pages ...*BasePage) {
	if len(pages) == 0 {
		return
	}
	root, err := defaultRootPath(ctx, s.db)
	if err != nil {
		return
	}
	for _, p := range pages {
		if p != nil {
			*p = p.WithURLBase(root, s.baseURL)
		}
	}
}

// stampURLs is stampURLBases for a slice of pages.
func (s *Store) stampURLs(ctx context.Context, pages []BasePage) {
	if len(pages) == 0 {
		return
	}
	root, err := defaultRootPath(ctx, s.db)
	if err != nil {
		return
	}
	for i := range pages {
		pages[i] = pages[i].WithURLBase(root, s.baseURL)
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

// subtreeQuery selects the page at path and all of its descendants.
func (s *Store) subtreeQuery(ctx context.Context, tx *gorm.DB, path Ltree) *gorm.DB {
	if tx == nil {
		tx = s.db.WithContext(ctx)
	} else {
		tx = tx.WithContext(ctx)
	}
	return s.subtreeWhere(tx.Model(&BasePage{}), path, true)
}

// GetPage loads a BasePage by ID.
func (s *Store) GetPage(ctx context.Context, id uint) (*BasePage, error) {
	var p BasePage
	if err := s.db.WithContext(ctx).First(&p, id).Error; err != nil {
		return nil, ErrNotFound
	}
	s.stampURLBases(ctx, &p)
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
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

func validateBase(base *BasePage) error {
	if strings.TrimSpace(base.Title) == "" {
		return errors.New("page: title must not be empty")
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
		return fmt.Errorf("page: %s does not allow child type %q", parent.ContentType, p.ContentType())
	}
	if !childAllowsParentType(p, parent.ContentType) {
		return fmt.Errorf("page: %s does not allow parent type %q", p.ContentType(), parent.ContentType)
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

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

// SavePage stores the page's fields. A changed slug rewrites the paths of the whole
// subtree, except on the root, whose path is fixed.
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
	pathChanged := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing BasePage
		if err := tx.First(&existing, base.ID).Error; err != nil {
			return ErrNotFound
		}

		slugChanged := !IsRoot(base) && existing.Slug != base.Slug
		if slugChanged {
			if err := checkPathFree(tx, parentPathOf(existing.Path).ChildPath(base.Slug)); err != nil {
				return err
			}
			if err := s.renameSubtreePaths(tx, &existing, base.Slug); err != nil {
				return err
			}
			base.Path = existing.Path
			base.URLPath = existing.URLPath
			pathChanged = true
		}

		extrasChg, err := extrasChanged(ctx, tx, &existing, p)
		if err != nil {
			return err
		}
		changed := extrasChg ||
			existing.Title != base.Title ||
			slugChanged ||
			existing.SortOrder != base.SortOrder ||
			seoChanged(existing.SEOFields, base.SEOFields)
		hasUnpublishedChanges := false
		if existing.Live && changed {
			hasUnpublishedChanges = true
		}

		// A map, because Updates skips the zero values of a struct.
		updates := map[string]any{
			"title":                   base.Title,
			"slug":                    base.Slug,
			"has_unpublished_changes": hasUnpublishedChanges,
		}
		for column, value := range seoColumns(base.SEOFields) {
			updates[column] = value
		}
		if err := tx.Model(&BasePage{}).Where("id = ?", base.ID).Updates(updates).Error; err != nil {
			return err
		}
		return saveExtras(ctx, tx, p)
	})
	if err != nil {
		return err
	}

	RunAfterSave(ctx, p)
	if pathChanged {
		s.afterPathChange(ctx, p, oldURL)
	}
	return nil
}

// urlOf returns the stored page's URL, or "" when it has none.
func (s *Store) urlOf(ctx context.Context, id uint) string {
	p, err := s.GetPage(ctx, id)
	if err != nil {
		return ""
	}
	return p.GetURL()
}

// afterPathChange expires the cached site roots, one of which may have moved, and then
// reports the page's new URL.
func (s *Store) afterPathChange(ctx context.Context, p PageInterface, oldURL string) {
	s.siteChanged(ctx)
	base := p.GetBasePage()
	s.stampURLBases(ctx, base)
	if newURL := base.GetURL(); newURL != oldURL {
		RunAfterMove(ctx, p, oldURL, newURL)
	}
}

// seoColumns must list every SEO field: SavePage and Publish write only these.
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

// seoChanged compares image IDs by value, because every read allocates a new pointer.
func seoChanged(stored, edited seo.SEOFields) bool {
	if stored.MetaTitle != edited.MetaTitle ||
		stored.MetaDescription != edited.MetaDescription ||
		stored.OGTitle != edited.OGTitle ||
		stored.OGDescription != edited.OGDescription ||
		stored.CanonicalURL != edited.CanonicalURL ||
		stored.NoIndex != edited.NoIndex {
		return true
	}
	switch {
	case stored.OGImageID == nil || edited.OGImageID == nil:
		return stored.OGImageID != edited.OGImageID
	default:
		return *stored.OGImageID != *edited.OGImageID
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

// Publish stores the page's fields and makes the page live.
func (s *Store) Publish(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}

	now := time.Now().UTC()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing BasePage
		if err := tx.First(&existing, base.ID).Error; err != nil {
			return ErrNotFound
		}
		updates := map[string]any{
			"live":                    true,
			"has_unpublished_changes": false,
			"title":                   base.Title,
			"slug":                    base.Slug,
			"url_path":                string(base.URLPath),
			"last_published_at":       now,
		}
		for column, value := range seoColumns(base.SEOFields) {
			updates[column] = value
		}
		if existing.FirstPublishedAt == nil {
			updates["first_published_at"] = now
		}
		if err := tx.Model(&BasePage{}).Where("id = ?", base.ID).Updates(updates).Error; err != nil {
			return err
		}
		return saveExtras(ctx, tx, p)
	})
	if err != nil {
		return err
	}

	base.Live = true
	base.HasUnpublishedChanges = false
	base.LastPublishedAt = &now
	RunAfterPublish(ctx, p)
	return nil
}

// Unpublish takes the page offline.
func (s *Store) Unpublish(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if err := s.db.WithContext(ctx).Model(&BasePage{}).Where("id = ?", base.ID).
		UpdateColumn("live", false).Error; err != nil {
		return err
	}
	base.Live = false
	RunAfterUnpublish(ctx, p)
	return nil
}

// MovePage moves p and its descendants under newParent, as its last child. It updates p.
func (s *Store) MovePage(ctx context.Context, p *BasePage, newParent *BasePage) error {
	if IsRoot(p) {
		return errors.New("page: cannot move the root page")
	}
	if p.ID == newParent.ID {
		return errors.New("page: cannot move a page under itself")
	}
	if p.Path.IsAncestorOf(newParent.Path) {
		return fmt.Errorf("page: cannot move %q under its own descendant %q", p.Title, newParent.Title)
	}
	destCT := newParent.ContentType
	if IsRoot(newParent) {
		destCT = RootPageContentType
	}
	if !parentAllowsChildType(destCT, p.ContentType) {
		return fmt.Errorf("page: %s does not allow child type %q", destCT, p.ContentType)
	}
	moved, err := MaterializePage(ctx, s.db, p)
	if err == nil && !childAllowsParentType(moved, destCT) {
		return fmt.Errorf("page: %s does not allow parent type %q", p.ContentType, destCT)
	}

	oldPrefix := string(p.Path)
	newPrefix := string(newParent.Path.ChildPath(p.Slug))
	newDepthBase := newParent.Depth + 1
	oldURL := s.urlOf(ctx, p.ID)

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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

	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		return err
	}
	*p = *stored
	if moved == nil {
		s.siteChanged(ctx)
		return nil
	}
	*moved.GetBasePage() = *stored
	s.afterPathChange(ctx, moved, oldURL)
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
		return errors.New("page: cannot delete the root page")
	}
	descendants, err := s.GetDescendants(ctx, stored)
	if err != nil {
		return err
	}
	if len(descendants) > 0 && !cascade {
		return fmt.Errorf("page: cannot delete %q while it has pages below it", stored.Title)
	}
	// Loaded before the delete, for the after_delete hooks.
	var deleted []PageInterface
	for _, base := range append([]BasePage{*stored}, descendants...) {
		if full, err := MaterializePage(ctx, s.db, &base); err == nil {
			deleted = append(deleted, full)
		}
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := s.subtreeWhere(tx.Model(&BasePage{}), stored.Path, true).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteExtras(ctx, tx, ids); err != nil {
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

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
