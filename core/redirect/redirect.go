// Package redirect stores the redirects of a site: an old path, and where it goes now.
// They are made by hand: GoTail creates none when a slug changes.
package redirect

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/page"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/migrate"
	"gotail.org/internal/refusal"
)

// Redirect sends a path of a site to a page or to a URL, never both. A page destination
// follows the page when it moves.
//
//	db.Create(&redirect.Redirect{SiteID: site.ID, OldPath: "/about-us", PageID: &team.ID})
//
// The path must be free of live pages and other redirects, and a destination page must be
// published. What is wrong comes back as the error.
type Redirect struct {
	ID     uint `gorm:"primaryKey" json:"id"`
	SiteID uint `gorm:"uniqueIndex:idx_gotail_redirects_target;not null" json:"site_id"`
	// OldPath is the site-relative path that no longer resolves ("/about-us").
	OldPath string `gorm:"uniqueIndex:idx_gotail_redirects_target;not null" json:"old_path"`
	// PageID is the page to send visitors to, when the destination is a page.
	PageID *uint `gorm:"index" json:"page_id"`
	// URL is the address to send visitors to, when it is not a page.
	URL string `json:"url"`
	// Temporary marks a 302 instead of the usual 301.
	Temporary bool      `gorm:"not null;default:false" json:"temporary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Hook hook `gorm:"-" json:"-"` // lets GoTail check what GORM is going to store
}

func (Redirect) TableName() string { return "gotail_redirects" }

// ErrInvalid is returned for a redirect that must not be stored.
var ErrInvalid = errors.New("redirect: invalid")

func invalid(field, format string, args ...any) error {
	return fmt.Errorf("%w: %w", ErrInvalid, refusal.On(field, format, args...))
}

// ErrExists is returned when the path already has a redirect on this site.
var ErrExists = refusal.Taken("old_path", "This path already has a redirect.")

// ErrPathInUse is returned when a live page serves the path, since the page would win.
var ErrPathInUse = refusal.Taken("old_path", "A live page is at this path, so visitors would never see the redirect.")

// ErrSelf is returned when the destination page is served at the redirect's own path.
var ErrSelf = refusal.Taken("page", "A page cannot be redirected to its own address.")

// Migrate creates the redirects table.
func Migrate(db *gorm.DB) error {
	if err := migrate.Tables(db, &Redirect{}); err != nil {
		return fmt.Errorf("redirect: migrating: %w", err)
	}
	return nil
}

// GORM asks the type of every field whether it takes part in a statement, see internal/instead. This one does it for the whole redirect, so
// that Create, Save and Update check it.
type hook struct{}

func (hook) CreateClauses(*schema.Field) []clause.Interface { return rows.Creates() }
func (hook) UpdateClauses(*schema.Field) []clause.Interface { return rows.Updates() }

var rows = instead.Rows[*Redirect]{Add: add, Change: change}

func add(db *gorm.DB, _ *instead.End, r *Redirect) error {
	r.OldPath = NormalizePath(r.OldPath)
	if err := validate(r); err != nil {
		return err
	}
	if err := checkPathFree(db, r); err != nil {
		return err
	}
	if err := checkDestination(db, r); err != nil {
		return err
	}
	created := db.Clauses(clause.OnConflict{DoNothing: true}).Create(r)
	if created.Error != nil {
		return fmt.Errorf("redirect: creating: %w", created.Error)
	}
	if created.RowsAffected == 0 {
		return ErrExists
	}
	return nil
}

func change(db *gorm.DB, _ *instead.End, r, before *Redirect) error {
	r.OldPath = NormalizePath(r.OldPath)
	if err := validate(r); err != nil {
		return err
	}
	isElsewhere := r.OldPath != before.OldPath || r.SiteID != before.SiteID
	if isElsewhere {
		if err := checkPathFree(db, r); err != nil {
			return err
		}
		var others int64
		if err := db.Model(r).Where("site_id = ? AND old_path = ?", r.SiteID, r.OldPath).Count(&others).Error; err != nil {
			return err
		}
		if others > 0 {
			return ErrExists
		}
	}
	if isElsewhere || r.PageID != nil && (before.PageID == nil || *r.PageID != *before.PageID) {
		if err := checkDestination(db, r); err != nil {
			return err
		}
	}
	if err := db.Select("*").Updates(r).Error; err != nil {
		return fmt.Errorf("redirect: updating: %w", err)
	}
	return nil
}

// checkPathFree refuses a path that a live page serves, or GoTail itself.
func checkPathFree(db *gorm.DB, r *Redirect) error {
	switch path := r.OldPath; {
	case path == "/sitemap.xml", path == "/robots.txt", path == "/favicon.ico", path == "/admin", strings.HasPrefix(path, "/admin/"):
		return invalid("old_path", "GoTail itself answers at %s, so visitors would never see the redirect.", path)
	}
	live, err := livePageAtURL(db, r.SiteID, r.OldPath)
	if err != nil {
		return err
	}
	if live {
		return ErrPathInUse
	}
	return nil
}

// checkDestination refuses a page that is not published or is served at the old path.
func checkDestination(db *gorm.DB, r *Redirect) error {
	if r.PageID == nil || *r.PageID == 0 {
		return nil
	}
	target, err := livePage(db, *r.PageID)
	if err != nil {
		return err
	}
	root, err := rootPath(db, r.SiteID)
	if err != nil {
		return err
	}
	if page.RelativeURL(root, target.Path) == r.OldPath {
		return ErrSelf
	}
	return nil
}

// livePageAtURL reports whether a site has a live page at url.
func livePageAtURL(db *gorm.DB, siteID uint, url string) (bool, error) {
	root, err := rootPath(db, siteID)
	if err != nil {
		return false, err
	}
	var n int64
	if err := db.Model(&page.BasePage{}).
		Where("path = ? AND live = ?", string(root.PathForURL(url)), true).
		Count(&n).Error; err != nil {
		return false, fmt.Errorf("redirect: looking up the page at %s: %w", url, err)
	}
	return n > 0, nil
}

// rootPath is the path of the page that serves "/" on a site.
func rootPath(db *gorm.DB, siteID uint) (page.Path, error) {
	var site page.Site
	if err := lookup.First(db, &site, siteID); err != nil {
		return "", fmt.Errorf("redirect: reading site %d: %w", siteID, err)
	}
	var root page.BasePage
	if err := lookup.First(db.Select("path"), &root, site.RootPageID); err != nil {
		return "", fmt.Errorf("redirect: reading the site root: %w", err)
	}
	return root.Path, nil
}

// validate checks that a redirect has a usable path and exactly one destination.
func validate(r *Redirect) error {
	if r.SiteID == 0 {
		return invalid("site", "A site is required.")
	}
	if r.OldPath == "" || r.OldPath == "/" {
		return invalid("old_path", "The old path has to be below the front page, such as /about-us.")
	}
	if len(r.OldPath) > 2000 { // PostgreSQL cannot index much more
		return invalid("old_path", "The old path is too long.")
	}
	hasPage := r.PageID != nil && *r.PageID != 0
	hasURL := strings.TrimSpace(r.URL) != ""
	switch {
	case hasPage && hasURL:
		return invalid("url", "Choose a page or enter a URL, not both.")
	case !hasPage && !hasURL:
		return invalid("page", "Choose the page or enter the URL to send visitors to.")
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
		return invalid("url", "A URL is required.")
	}
	if raw == "#" || strings.HasPrefix(raw, "/") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return invalid("url", "“%s” is not a URL such as https://example.com/news or a path such as /news.", raw)
	}
	switch u.Scheme {
	case "http", "https":
		return nil
	default:
		return invalid("url", "“%s” does not start with http:// or https://.", raw)
	}
}

// NormalizePath puts the path of an address in the form that is stored: a leading slash, no
// trailing or doubled slashes, no query or fragment, no percent codes.
func NormalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	// A full URL is reduced to its path. "//about-us" is a path here, not a host.
	if u, err := url.Parse(p); err == nil && u.IsAbs() && u.Host != "" {
		p = u.EscapedPath()
	}
	if text, err := url.PathUnescape(p); err == nil && utf8.ValidString(text) && !strings.Contains(text, "\x00") {
		p = text
	}
	return "/" + strings.Join(strings.FieldsFunc(p, func(r rune) bool { return r == '/' }), "/")
}
