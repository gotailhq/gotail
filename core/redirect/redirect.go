// Package redirect stores the redirects of a site: an old path, and where it goes now.
// They are made by hand: GoTail creates none when a slug changes.
package redirect

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/page"
)

// Redirect sends a path of a site to a page or to a URL, never both. A page destination
// follows the page when it moves.
type Redirect struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	SiteID uint `gorm:"uniqueIndex:idx_redirect_target;not null" json:"site_id"`
	// OldPath is the site-relative path that no longer resolves ("/about-us").
	OldPath string `gorm:"uniqueIndex:idx_redirect_target;size:500;not null" json:"old_path"`
	// PageID is the page to send visitors to, when the destination is a page.
	PageID *uint `gorm:"index" json:"page_id"`
	// URL is the address to send visitors to, when it is not a page.
	URL string `gorm:"size:1000" json:"url"`
	// Temporary marks a 302 instead of the usual 301.
	Temporary bool      `gorm:"not null;default:false" json:"temporary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName pins the table name.
func (Redirect) TableName() string { return "redirects" }

// ErrInvalid is returned for a redirect that must not be stored.
var ErrInvalid = errors.New("redirect: invalid")

// ErrExists is returned when the path already has a redirect on this site.
var ErrExists = errors.New("redirect: this path already has a redirect")

// ErrPathInUse is returned when a live page serves the path, since the page would win.
var ErrPathInUse = errors.New("redirect: a live page already serves this path")

// ErrSelf is returned when the destination page is served at the redirect's own path.
var ErrSelf = errors.New("redirect: a page cannot be redirected to its own URL")

// Store reads and writes redirects.
type Store struct {
	db *gorm.DB
}

// NewStore returns a store backed by db.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Migrate creates the redirects table.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&Redirect{}); err != nil {
		return fmt.Errorf("redirect: migrating: %w", err)
	}
	return nil
}

// List returns a site's redirects, oldest first.
func (s *Store) List(ctx context.Context, siteID uint) ([]Redirect, error) {
	var out []Redirect
	err := s.db.WithContext(ctx).Where("site_id = ?", siteID).Order("id ASC").Find(&out).Error
	if err != nil {
		return nil, fmt.Errorf("redirect: listing: %w", err)
	}
	return out, nil
}

// Get loads one redirect.
func (s *Store) Get(ctx context.Context, id uint) (*Redirect, error) {
	var out Redirect
	if err := s.db.WithContext(ctx).First(&out, id).Error; err != nil {
		return nil, fmt.Errorf("redirect: %w", err)
	}
	return &out, nil
}

// Create stores a redirect. The path must be free of live pages and other redirects, and
// a destination page must be published.
func (s *Store) Create(ctx context.Context, r *Redirect) error {
	r.OldPath = NormalizePath(r.OldPath)
	if err := validate(r); err != nil {
		return err
	}
	if err := s.checkPathFree(ctx, r); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Create(r).Error; err != nil {
		if isUniqueViolation(err) {
			return ErrExists
		}
		return fmt.Errorf("redirect: creating: %w", err)
	}
	return nil
}

// Update changes where a redirect goes. Its path and site never change.
func (s *Store) Update(ctx context.Context, r *Redirect) error {
	stored, err := s.Get(ctx, r.ID)
	if err != nil {
		return err
	}
	r.SiteID = stored.SiteID
	r.OldPath = stored.OldPath
	if err := validate(r); err != nil {
		return err
	}
	updates := map[string]any{
		"page_id":   r.PageID,
		"url":       r.URL,
		"temporary": r.Temporary,
	}
	if err := s.db.WithContext(ctx).Model(&Redirect{}).Where("id = ?", r.ID).Updates(updates).Error; err != nil {
		return fmt.Errorf("redirect: updating: %w", err)
	}
	return nil
}

// Delete removes one redirect. A missing one is not an error.
func (s *Store) Delete(ctx context.Context, id uint) error {
	if err := s.db.WithContext(ctx).Delete(&Redirect{}, id).Error; err != nil {
		return fmt.Errorf("redirect: deleting: %w", err)
	}
	return nil
}

// DeleteByPage deletes every redirect that points at a page.
func (s *Store) DeleteByPage(ctx context.Context, pageID uint) (int64, error) {
	res := s.db.WithContext(ctx).Where("page_id = ?", pageID).Delete(&Redirect{})
	if res.Error != nil {
		return 0, fmt.Errorf("redirect: deleting redirects to page %d: %w", pageID, res.Error)
	}
	return res.RowsAffected, nil
}

// CountByPage reports how many redirects point at a page.
func (s *Store) CountByPage(ctx context.Context, pageID uint) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Redirect{}).Where("page_id = ?", pageID).Count(&n).Error
	if err != nil {
		return 0, fmt.Errorf("redirect: counting redirects to page %d: %w", pageID, err)
	}
	return n, nil
}

// checkPathFree refuses a path that a live page serves, and a destination page that is
// not published or is served at that path.
func (s *Store) checkPathFree(ctx context.Context, r *Redirect) error {
	site, err := s.site(ctx, r.SiteID)
	if err != nil {
		return err
	}
	// OldPath is relative to the site's root page, not to the top of the tree.
	var root page.BasePage
	if err := s.db.WithContext(ctx).Select("path").First(&root, site.RootPageID).Error; err != nil {
		return fmt.Errorf("redirect: reading the site root: %w", err)
	}
	live, err := s.livePageAtURL(ctx, root.Path, r.OldPath)
	if err != nil {
		return err
	}
	if live {
		return ErrPathInUse
	}
	if r.PageID != nil && *r.PageID != 0 {
		target, err := s.livePage(ctx, *r.PageID)
		if err != nil {
			return err // a destination that is gone or unpublished
		}
		if s.urlPathOf(ctx, target.Path) == r.OldPath {
			return ErrSelf
		}
	}
	return nil
}

// livePageAtURL reports whether a live page is served at url, relative to rootPath.
func (s *Store) livePageAtURL(ctx context.Context, rootPath page.Ltree, url string) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&page.BasePage{}).
		Where("path = ? AND live = ?", string(rootPath.PathForURL(url)), true).
		Count(&n).Error; err != nil {
		return false, fmt.Errorf("redirect: looking up the page at %s: %w", url, err)
	}
	return n > 0, nil
}

// site loads the site a redirect belongs to.
func (s *Store) site(ctx context.Context, siteID uint) (*page.Site, error) {
	var out page.Site
	if err := s.db.WithContext(ctx).First(&out, siteID).Error; err != nil {
		return nil, fmt.Errorf("redirect: reading site %d: %w", siteID, err)
	}
	return &out, nil
}

func (s *Store) pagePath(ctx context.Context, pageID uint) (page.Ltree, error) {
	var p page.BasePage
	if err := s.db.WithContext(ctx).Select("path").First(&p, pageID).Error; err != nil {
		return "", fmt.Errorf("redirect: reading page %d: %w", pageID, err)
	}
	return p.Path, nil
}

// validate checks that a redirect has a usable path and exactly one destination.
func validate(r *Redirect) error {
	if r.SiteID == 0 {
		return fmt.Errorf("%w: no site", ErrInvalid)
	}
	if r.OldPath == "" || r.OldPath == "/" {
		return fmt.Errorf("%w: the path must be a path below the site root", ErrInvalid)
	}
	hasPage := r.PageID != nil && *r.PageID != 0
	hasURL := strings.TrimSpace(r.URL) != ""
	switch {
	case hasPage && hasURL:
		return fmt.Errorf("%w: a redirect goes to a page or to a URL, not both", ErrInvalid)
	case !hasPage && !hasURL:
		return fmt.Errorf("%w: a redirect needs a destination", ErrInvalid)
	}
	if hasURL {
		r.URL = strings.TrimSpace(r.URL)
		if err := ValidateURL(r.URL); err != nil {
			return err
		}
	}
	return nil
}

// ValidateURL checks a URL destination: an http or https URL, a protocol-relative one, a
// path from the site root, or "#".
func ValidateURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%w: empty URL", ErrInvalid)
	}
	if raw == "#" {
		return nil
	}
	if strings.HasPrefix(raw, "//") {
		return nil // protocol-relative, resolved by the client
	}
	if strings.HasPrefix(raw, "/") {
		return nil // site-relative path
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return fmt.Errorf("%w: %q is not an absolute URL or a path", ErrInvalid, raw)
	}
	switch u.Scheme {
	case "http", "https":
		return nil
	default:
		return fmt.Errorf("%w: %q is not an http or https URL", ErrInvalid, raw)
	}
}

// NormalizePath puts a path in the form that is stored: a leading slash, no trailing or
// doubled slashes, no query or fragment.
func NormalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	// A full URL is reduced to its path. "//about-us" is a path here, not a host.
	if strings.Contains(p, "://") {
		if u, err := url.Parse(p); err == nil && u.Host != "" {
			p = u.Path
		}
	}
	parts := make([]string, 0, 4)
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			parts = append(parts, seg)
		}
	}
	if len(parts) == 0 {
		return "/"
	}
	return "/" + strings.Join(parts, "/")
}

// isUniqueViolation recognizes a duplicate key by its message, which SQLite and
// PostgreSQL word differently.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
