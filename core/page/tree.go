package page

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gotailhq/gotail/core/cache"
	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/seo"
)

// ErrNotFound is returned when a page does not exist.
var ErrNotFound = errors.New("page: not found")

// ErrInvalidSlug is returned for slugs that would break the ltree path format.
var ErrInvalidSlug = errors.New("page: invalid slug")

// Store performs page tree operations against a GORM database. All path
// arithmetic is done in Go. A subtree read is one range on the path, which is
// what the unique index on `path` answers: on every database but PostgreSQL the
// path is text, and a prefix range is what a btree serves.
type Store struct {
	db *gorm.DB
	// baseURL is the configured public base URL, used by BasePage
	// .GetAbsoluteURL. Empty means URLs stay relative.
	baseURL string
	// postgres is true on PostgreSQL, whose path column is an ltree: a range
	// over it needs ltree containment, which is indexed only by a GiST index
	// this library does not create, so the prefix form is kept there.
	postgres bool
	// writes counts the sites this Store has written.
	writes atomic.Int64
	// gens carries the counters of a shared cache, when the project set one.
	gens *cache.Generations
}

// NewStore creates a page Store on db. A cache installed with UseDefaultCache
// carries its counters too, so a Store built outside gotail.New expires its
// caches with the app's.
func NewStore(db *gorm.DB) *Store {
	s := &Store{db: db, postgres: db.Dialector.Name() == "postgres"}
	if g := defaultGens.Load(); g != nil {
		s.gens = g
	}
	return s
}

// UseCache gives the Store the counters of the app cache, so a site written by
// another instance expires this one too. Without one, caches expire on this
// process's writes alone.
func (s *Store) UseCache(c cache.Cache) *Store {
	s.gens = cache.NewGenerations(c)
	return s
}

// pathUpperBound is the exclusive end of the range a subtree prefix covers:
// every character a slug may hold sorts below "{" (ValidateSlug), so "x.{" is
// above every path below "x" and above nothing else.
func pathUpperBound(path Ltree) string { return string(path) + ".{" }

// subtreeWhere narrows q to the pages below path; with self, path's own page is
// included.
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

// withoutSubtreesWhere narrows q to the pages that are none of the given paths
// and none of their descendants.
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

// SetBaseURL sets the public base URL (e.g. "https://example.com") that
// BasePage.GetAbsoluteURL prefixes. Relative URLs work without it.
func (s *Store) SetBaseURL(baseURL string) { s.baseURL = strings.TrimRight(baseURL, "/") }

// stampURLBases fills in each page's URL base, resolving the site root once
// for the whole batch rather than once per page. A page whose site cannot be
// resolved is returned unchanged; GetURL then falls back to the process-wide
// default (see defaults.go).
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

// ValidateSlug checks that a slug is safe to use as an ltree path segment:
// lowercase alphanumerics, hyphens and underscores only.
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

// parentAllowsChildType reports whether a parent of the given content type
// allows a child of childCT. Unknown parents allow
// everything.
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

// childAllowsParentType reports whether a page type allows the given parent
// content type.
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

// subtreeQuery returns the page at path plus all of its descendants.
func (s *Store) subtreeQuery(ctx context.Context, tx *gorm.DB, path Ltree) *gorm.DB {
	if tx == nil {
		tx = s.db.WithContext(ctx)
	} else {
		tx = tx.WithContext(ctx)
	}
	return s.subtreeWhere(tx.Model(&BasePage{}), path, true)
}

// GetPage loads a BasePage by ID. The returned page carries the site root it
// was loaded under, so GetURL works on it.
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
	// Find, not First: a URL that matches no page is a 404, which is the usual
	// answer for a mistyped address and for every asset a browser asks for. First
	// would write "record not found" to the query log for each of them.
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

// EnsureAbstractRoot creates the abstract root page if it does not already
// exist. It returns the (possibly existing) root page.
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

// MigrateToAbstractRoot converts a legacy tree whose root is a real page into
// the abstract-root layout: every path gets the "root." prefix (the old root
// becomes the first top-level page), and the abstract root is inserted. It is
// a no-op when the root is already abstract, and returns ErrNotFound when no
// root exists at all.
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

// CreatePage inserts a new page under parent with a computed path, depth and
// sort order.
func (s *Store) CreatePage(ctx context.Context, parent *BasePage, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if err := ValidateSlug(base.Slug); err != nil {
		return err
	}
	if base.Title == "" {
		return errors.New("page: title must not be empty")
	}

	// Tree constraints (allowed parent/child content types).
	if !parentAllowsChildType(parent.ContentType, p.ContentType()) {
		return fmt.Errorf("page: %s does not allow child type %q", parent.ContentType, p.ContentType())
	}
	if !childAllowsParentType(p, parent.ContentType) {
		return fmt.Errorf("page: %s does not allow parent type %q", p.ContentType(), parent.ContentType)
	}

	// Slug must be unique among siblings.
	var dup BasePage
	err := s.db.WithContext(ctx).
		Where("path = ? AND slug = ?", string(parent.Path.ChildPath(base.Slug)), base.Slug).
		First(&dup).Error
	if err == nil {
		return fmt.Errorf("page: sibling with slug %q already exists under %q", base.Slug, parent.Title)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	base.Path = parent.Path.ChildPath(base.Slug)
	base.Depth = parent.Depth + 1
	base.URLPath = base.Path
	base.ContentType = p.ContentType()

	if err := RunBeforeSave(ctx, p); err != nil {
		return err
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Sort order among direct children (computed before insert so the new
		// row is not counted).
		var maxSort int
		if err := tx.Model(&BasePage{}).
			Where("path LIKE ? AND path NOT LIKE ?", string(parent.Path.ChildPath("%")), string(parent.Path.ChildPath("%"))+".%").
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

// SavePage persists the current state of p (draft save). If the page is live
// and its content changed, HasUnpublishedChanges is set
// (draft/live separation is mandatory). All editable columns are written via an
// explicit map so zero values (e.g. cleared SEO fields) persist too, and a
// slug change rewrites the materialized path of the page and all of its
// descendants — except for the root, whose ltree path is the fixed constant
// "root": its slug is an identifier only and never affects serving (a site
// root serves / regardless of its slug).
func (s *Store) SavePage(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if base == nil {
		return errors.New("page: GetBasePage returned nil")
	}
	if strings.TrimSpace(base.Title) == "" {
		return errors.New("page: title must not be empty")
	}
	if err := ValidateSlug(base.Slug); err != nil {
		return err
	}
	if err := RunBeforeSave(ctx, p); err != nil {
		return err
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing BasePage
		if err := tx.First(&existing, base.ID).Error; err != nil {
			return ErrNotFound
		}

		slugChanged := !IsRoot(base) && existing.Slug != base.Slug
		if slugChanged {
			childPath := string(existing.Path.ChildPath(base.Slug))
			var dup BasePage
			err := tx.Where("path = ? AND slug = ?", childPath, base.Slug).First(&dup).Error
			if err == nil {
				return fmt.Errorf("page: a sibling with slug %q already exists", base.Slug)
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err := s.renameSubtreePaths(tx, &existing, base.Slug); err != nil {
				return err
			}
			base.Path = existing.Path
			base.URLPath = existing.URLPath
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

		// path/url_path are already rewritten by renameSubtreePaths.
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
	return nil
}

// seoColumns are the page's SEO columns, written as one group by the draft save
// and by the publish. Every field an editor can change has to be in here: a
// column missing from this list is a field that saves nowhere, which is what the
// five that had no form until now were.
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

// seoChanged reports whether a page's SEO fields differ from the stored ones.
// It compares the values behind the image id rather than the pointers: every read
// allocates a fresh one, so a pointer comparison would call an unchanged page
// edited — and mark a live page as having unpublished changes every time it was
// saved.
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

// renameSubtreePaths rewrites the materialized paths of page and all of its
// descendants so that the page's last segment becomes newSlug. The page is
// updated in place with its new path.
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

// rewriteSubtreePaths replaces the prefix of every path below oldPrefix with
// newPrefix, and shifts the depth of each row by depthDelta. Every moved path
// keeps its segments, so the whole subtree is one statement rather than one per
// row: `substr` from just past the old prefix is exactly the old tail.
//
// PostgreSQL keeps the per-row form. Its path column is an ltree, where the
// substring arithmetic this rewrite needs is not something a SQLite test can
// vouch for, and there is no ltree database here to check it against.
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

// rewriteSubtreePathsPerRow is rewriteSubtreePaths for a database whose path
// column is an ltree: it reads the subtree and writes each row by id.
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

// Publish makes the page live (preview before publish). It
// clears HasUnpublishedChanges and records first/last publish times.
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

// Unpublish takes the page offline while keeping its draft content.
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

// MovePage moves page under newParent, rewriting the materialized path of the
// page and ALL descendants. Descendant relative structure
// is preserved; the moved page becomes the last child of newParent.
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
	// The destination's content type is what the tree rules know it by. The
	// abstract root is a real destination — the top level — but its type is the
	// root type rather than whatever the row carries.
	destCT := newParent.ContentType
	if IsRoot(newParent) {
		destCT = RootPageContentType
	}
	if !parentAllowsChildType(destCT, p.ContentType) {
		return fmt.Errorf("page: %s does not allow child type %q", destCT, p.ContentType)
	}
	// The page carries its own view of who may be its parent, and a move changes
	// its parent — so the destination has to satisfy that side too.
	moved, err := MaterializePage(ctx, s.db, p)
	if err == nil && !childAllowsParentType(moved, destCT) {
		return fmt.Errorf("page: %s does not allow parent type %q", p.ContentType, destCT)
	}

	oldPrefix := string(p.Path)
	newPrefix := string(newParent.Path.ChildPath(p.Slug))
	newDepthBase := newParent.Depth + 1

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The moved page and everything below it change prefix and nothing else,
		// so depth shifts by the same amount for all of them. Descendants need no
		// type check either: a move never changes a parent's type, so every
		// descendant relationship is already the one it was created with.
		if err := s.rewriteSubtreePaths(tx, oldPrefix, newPrefix, newDepthBase-p.Depth); err != nil {
			return err
		}

		// Re-number the moved page as the last child of newParent.
		var maxSort int
		if err := tx.Model(&BasePage{}).
			Where("path LIKE ? AND path NOT LIKE ?", string(newParent.Path.ChildPath("%")), string(newParent.Path.ChildPath("%"))+".%").
			Select("COALESCE(MAX(sort_order), -1)").Scan(&maxSort).Error; err != nil {
			return err
		}
		if err := tx.Model(&BasePage{}).Where("id = ?", p.ID).
			UpdateColumn("sort_order", maxSort+1).Error; err != nil {
			return err
		}

		// Maintain denormalized child counts.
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
}

// DeletePage soft-deletes the page. With cascade=true all descendants are
// soft-deleted as well.
func (s *Store) DeletePage(ctx context.Context, p *BasePage, cascade bool) error {
	// Signals report the page itself rather than the row: materialized before the
	// delete, because afterwards there is nothing left to read. A page whose type
	// is no longer registered has nothing to report and is passed over.
	full, err := s.GetMaterialized(ctx, p.ID)
	if err != nil {
		full = nil
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Collect the subtree IDs first so their extras rows can be removed.
		var ids []uint
		q := tx.Model(&BasePage{}).Where("id = ?", p.ID)
		if cascade {
			q = tx.Model(&BasePage{}).Where("id = ? OR path LIKE ?", p.ID, string(p.Path)+".%")
		}
		if err := q.Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteExtras(ctx, tx, ids); err != nil {
			return err
		}

		if err := tx.Delete(&BasePage{}, p.ID).Error; err != nil {
			return err
		}
		if cascade {
			// Delete(nil) keeps the WHERE clause as the only condition; passing
			// a struct would add its (zero) primary key and match nothing.
			if res := tx.Model(&BasePage{}).Where("path LIKE ?", string(p.Path)+".%").Delete(nil); res.Error != nil {
				return res.Error
			}
		}
		oldParentPath := parentPathOf(p.Path)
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

	if full != nil {
		RunAfterDelete(ctx, full)
	}
	return nil
}

// ReorderPage sets the position of page among its siblings.
// newIndex is clamped to [0, len(siblings)-1].
func (s *Store) ReorderPage(ctx context.Context, p *BasePage, newIndex int) error {
	var siblings []BasePage
	parentPath := parentPathOf(p.Path)
	err := s.db.WithContext(ctx).
		Model(&BasePage{}).
		Where("path LIKE ?", string(parentPath.ChildPath("%"))).
		Order("sort_order ASC, id ASC").
		Find(&siblings).Error
	if err != nil {
		return err
	}
	if len(siblings) == 0 {
		return ErrNotFound
	}
	if newIndex < 0 {
		newIndex = 0
	}
	if newIndex >= len(siblings) {
		newIndex = len(siblings) - 1
	}

	// Desired order: siblings with p spliced at position newIndex.
	ordered := make([]BasePage, 0, len(siblings))
	for i, s := range siblings {
		if i == newIndex {
			ordered = append(ordered, *p)
		}
		if s.ID != p.ID {
			ordered = append(ordered, s)
		}
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// One statement for the whole run of siblings: a CASE that reads the row's
		// own id, rather than an update per position.
		cases := make([]string, 0, len(ordered))
		ids := make([]uint, 0, len(ordered))
		args := make([]any, 0, len(ordered)*2)
		for i := range ordered {
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, ordered[i].ID, i)
			ids = append(ids, ordered[i].ID)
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

// decrementNumChild is a portable SQL expression for "numchild - 1, floored
// at zero" (works on both SQLite and PostgreSQL).
var decrementNumChild = gorm.Expr("CASE WHEN numchild > 0 THEN numchild - 1 ELSE 0 END")

// parentPathOf returns the path of the parent of the page at path.
func parentPathOf(path Ltree) Ltree {
	segs := path.Segments()
	if len(segs) <= 1 {
		return ""
	}
	return Ltree(strings.Join(segs[:len(segs)-1], "."))
}
