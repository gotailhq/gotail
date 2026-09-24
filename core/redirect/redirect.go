// Package redirect implements the redirects table: a path that used to mean
// something, and where it should go now.
//
// A redirect is a row rather than a flag on a page, because it has to outlive
// the thing it points at: a page's path is unique, so the old path cannot stay
// on the page row, and the whole point of the feature is a URL that no longer
// resolves. Nothing creates a redirect automatically — a slug change is someone
// deciding to change a URL, and an editor who wants the old one to keep working
// says so — so every row here is something a person meant.
//
// Redirects are per site: the same path means different things on different
// hosts, and each site has its own root page to resolve against.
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

// Redirect is one mapping: a path on a site, and where it should send a visitor.
//
// Exactly one destination is set. A page destination follows the page, so it
// keeps working when the page is moved again; a URL destination is a literal
// address, for the things a page cannot express — a file, another site, a path
// that never was a page here.
type Redirect struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	SiteID uint `gorm:"uniqueIndex:idx_redirect_target;not null" json:"site_id"`
	// OldPath is the site-relative path that no longer resolves ("/about-us").
	OldPath string `gorm:"uniqueIndex:idx_redirect_target;size:500;not null" json:"old_path"`
	// PageID is the page to send visitors to, when the destination is a page.
	PageID *uint `gorm:"index" json:"page_id"`
	// URL is the address to send visitors to, when it is not a page.
	URL string `gorm:"size:1000" json:"url"`
	// Temporary marks a 302 rather than the usual 301. It stores the exception
	// on purpose: the zero value is a permanent redirect, which is what a
	// redirect almost always is (somebody fixing an old URL), so a row created
	// by hand, by SQL or by the screen all mean the same thing by default.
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

// ErrPathInUse is returned when the path belongs to a live page, which would
// make the redirect unreachable: a page that resolves wins over a redirect.
var ErrPathInUse = errors.New("redirect: a live page already serves this path")

// ErrSelf is returned when a redirect's destination is the path it answers
// for: a page sent to its own URL, which can only ever be a loop.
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

// Create stores a redirect after checking that it can work: one destination, a
// path nothing live is already serving, and no redirect on that path yet.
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

// Update changes an existing redirect's destination and permanence. The path it
// answers for is fixed at creation — a redirect that changes its own path is a
// different redirect — and the site never changes.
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

// Delete removes one redirect. Deleting a redirect that is not there is not an
// error: the intent ("this path should stop redirecting") is satisfied either
// way, which matters when the caller is cascade-deleting.
func (s *Store) Delete(ctx context.Context, id uint) error {
	if err := s.db.WithContext(ctx).Delete(&Redirect{}, id).Error; err != nil {
		return fmt.Errorf("redirect: deleting: %w", err)
	}
	return nil
}

// DeleteByPage drops every redirect that points at a page — what happens when
// the page itself goes away. A redirect to a page that no longer exists is worse
// than no redirect: it promises a destination it cannot deliver.
func (s *Store) DeleteByPage(ctx context.Context, pageID uint) (int64, error) {
	res := s.db.WithContext(ctx).Where("page_id = ?", pageID).Delete(&Redirect{})
	if res.Error != nil {
		return 0, fmt.Errorf("redirect: deleting redirects to page %d: %w", pageID, res.Error)
	}
	return res.RowsAffected, nil
}

// CountByPage reports how many redirects point at a page, so a delete
// confirmation can say what else goes with it.
func (s *Store) CountByPage(ctx context.Context, pageID uint) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&Redirect{}).Where("page_id = ?", pageID).Count(&n).Error
	if err != nil {
		return 0, fmt.Errorf("redirect: counting redirects to page %d: %w", pageID, err)
	}
	return n, nil
}

// checkPathFree refuses a path a live page already serves. A redirect from a
// path that resolves is dead weight a reader can never reach, because the page
// is found first. A path served by a draft is fine: a draft serves nothing, and
// the redirect is what a visitor gets until the page is published.
func (s *Store) checkPathFree(ctx context.Context, r *Redirect) error {
	site, err := s.site(ctx, r.SiteID)
	if err != nil {
		return err
	}
	// The path is compared as the public URL it is, not as a tree path: the two
	// differ whenever the site's root is not the top of the tree, and the URL is
	// what the redirect is keyed by.
	var root page.BasePage
	if err := s.db.WithContext(ctx).Select("path").First(&root, site.RootPageID).Error; err != nil {
		return fmt.Errorf("redirect: reading the site root: %w", err)
	}
	live, err := s.livePageAtURL(ctx, &root, r.OldPath)
	if err != nil {
		return err
	}
	if live {
		return ErrPathInUse
	}
	// A page destination that is served at the path this redirect answers for
	// is a page sent to itself. Nothing creates that on purpose — it is what an
	// editor picks by mistake, choosing the page they are looking at — and it
	// could never serve: the page is found first, and following it would only
	// arrive back where it started.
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

// livePageAtURL reports whether a published page in root's subtree is served at
// the site-relative url.
func (s *Store) livePageAtURL(ctx context.Context, root *page.BasePage, url string) (bool, error) {
	var pages []page.BasePage
	if err := s.db.WithContext(ctx).
		Where("path = ? OR path LIKE ?", root.Path, string(root.Path.ChildPath("%"))+"%").
		Find(&pages).Error; err != nil {
		return false, fmt.Errorf("redirect: listing the site's pages: %w", err)
	}
	for i := range pages {
		if pages[i].Live && page.RelativeURL(root.Path, pages[i].Path) == url {
			return true, nil
		}
	}
	return false, nil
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

// validate enforces the shape of a redirect: one destination, and a path that
// can actually be asked for.
func validate(r *Redirect) error {
	if r.SiteID == 0 {
		return fmt.Errorf("%w: no site", ErrInvalid)
	}
	if r.OldPath == "" || r.OldPath == "/" {
		// "/" is the site root, which always resolves to the root page: there
		// is nothing to redirect, and storing it would shadow the whole site.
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

// ValidateURL checks a URL destination: an absolute URL with a host, a
// protocol-relative address, or a site-relative path. Anything else — a bare
// word, a mail address — would be stored and then sent as a Location header that
// means nothing.
func ValidateURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%w: empty URL", ErrInvalid)
	}
	if raw == "#" {
		// A hash keeps visitors on the page they are on, which a redirect to a
		// path cannot express; it is legal in a Location header all the same.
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

// NormalizePath puts a path in the one shape the table stores: leading slash,
// no trailing slash, no neighbouring slashes. "/About-Us/" and "about-us" are
// the same request, so they have to be the same row.
func NormalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// A path pasted from a browser arrives with a query string or a fragment;
	// only the path takes part in matching.
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	// A full URL is reduced to its path. Only a scheme is stripped this way: a
	// path starting with "//" is not a host, and treating it as one would turn
	// "//about-us//team" into just "/team".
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

// isUniqueViolation reports whether the error is a duplicate key, which is how
// the unique index on (site, path) reports that a path already has a redirect.
// The drivers word it differently — SQLite says "UNIQUE constraint failed",
// Postgres "duplicate key value violates unique constraint" — and neither
// surfaces a typed error through this path, so the text is what is left.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}
