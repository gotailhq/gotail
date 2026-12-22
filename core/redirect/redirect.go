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
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
)

// Redirect sends a path of a site to a page or to a URL, never both. A page destination
// follows the page when it moves.
type Redirect struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	SiteID uint `gorm:"uniqueIndex:idx_redirect_target;not null" json:"site_id"`
	// OldPath is the site-relative path that no longer resolves ("/about-us").
	OldPath string `gorm:"uniqueIndex:idx_redirect_target;not null" json:"old_path"`
	// PageID is the page to send visitors to, when the destination is a page.
	PageID *uint `gorm:"index" json:"page_id"`
	// URL is the address to send visitors to, when it is not a page.
	URL string `json:"url"`
	// Temporary marks a 302 instead of the usual 301.
	Temporary bool      `gorm:"not null;default:false" json:"temporary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Redirect) TableName() string { return "redirects" }

// ErrInvalid is returned for a redirect that must not be stored.
var ErrInvalid = errors.New("redirect: invalid")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %w", ErrInvalid, refusal.New(format, args...))
}

// ErrExists is returned when the path already has a redirect on this site.
var ErrExists = refusal.New("This path already has a redirect.")

// ErrPathInUse is returned when a live page serves the path, since the page would win.
var ErrPathInUse = refusal.New("A live page is at this path, so visitors would never see the redirect.")

// ErrSelf is returned when the destination page is served at the redirect's own path.
var ErrSelf = refusal.New("A page cannot be redirected to its own address.")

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
	if err := lookup.First(s.db.WithContext(ctx), &out, id); err != nil {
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
	if err := s.checkDestination(ctx, r); err != nil {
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
	if err := s.checkDestination(ctx, r); err != nil {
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

// checkPathFree refuses a path that a live page serves.
func (s *Store) checkPathFree(ctx context.Context, r *Redirect) error {
	// OldPath is relative to the site's root page, not to the top of the tree.
	root, err := s.rootPath(ctx, r.SiteID)
	if err != nil {
		return err
	}
	live, err := s.livePageAtURL(ctx, root, r.OldPath)
	if err != nil {
		return err
	}
	if live {
		return ErrPathInUse
	}
	return nil
}

// checkDestination refuses a page that is not published or is served at the old path.
func (s *Store) checkDestination(ctx context.Context, r *Redirect) error {
	if r.PageID == nil || *r.PageID == 0 {
		return nil
	}
	target, err := s.livePage(ctx, *r.PageID)
	if err != nil {
		return err
	}
	root, err := s.rootPath(ctx, r.SiteID)
	if err != nil {
		return err
	}
	if page.RelativeURL(root, target.Path) == r.OldPath {
		return ErrSelf
	}
	return nil
}

// livePageAtURL reports whether a live page is served at url, relative to rootPath.
func (s *Store) livePageAtURL(ctx context.Context, rootPath page.Path, url string) (bool, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&page.BasePage{}).
		Where("path = ? AND live = ?", string(rootPath.PathForURL(url)), true).
		Count(&n).Error; err != nil {
		return false, fmt.Errorf("redirect: looking up the page at %s: %w", url, err)
	}
	return n > 0, nil
}

// rootPath is the path of the page that serves "/" on a site.
func (s *Store) rootPath(ctx context.Context, siteID uint) (page.Path, error) {
	var site page.Site
	if err := lookup.First(s.db.WithContext(ctx), &site, siteID); err != nil {
		return "", fmt.Errorf("redirect: reading site %d: %w", siteID, err)
	}
	var root page.BasePage
	if err := lookup.First(s.db.WithContext(ctx).Select("path"), &root, site.RootPageID); err != nil {
		return "", fmt.Errorf("redirect: reading the site root: %w", err)
	}
	return root.Path, nil
}

// validate checks that a redirect has a usable path and exactly one destination.
func validate(r *Redirect) error {
	if r.SiteID == 0 {
		return invalid("A site is required.")
	}
	if r.OldPath == "" || r.OldPath == "/" {
		return invalid("The old path has to be below the front page, such as /about-us.")
	}
	if len(r.OldPath) > 2000 { // PostgreSQL cannot index much more
		return invalid("The old path is too long.")
	}
	hasPage := r.PageID != nil && *r.PageID != 0
	hasURL := strings.TrimSpace(r.URL) != ""
	switch {
	case hasPage && hasURL:
		return invalid("Choose a page or enter a URL, not both.")
	case !hasPage && !hasURL:
		return invalid("Choose the page or enter the URL to send visitors to.")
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
		return invalid("A URL is required.")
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
		return invalid("“%s” is not a URL such as https://example.com/news or a path such as /news.", raw)
	}
	switch u.Scheme {
	case "http", "https":
		return nil
	default:
		return invalid("“%s” does not start with http:// or https://.", raw)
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
