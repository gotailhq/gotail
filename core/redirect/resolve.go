package redirect

import (
	"context"
	"errors"
	"strings"

	"github.com/gotailhq/gotail/core/page"
)

// Resolution is where a path leads: either a page or a literal address.
type Resolution struct {
	// PageID is set when the destination is a page, and Path is that page's URL.
	PageID uint
	Path   string
	// URL is set when the destination is a literal address.
	URL string
	// Temporary is true for a 302 and false for a 301.
	Temporary bool
}

// Target is the address a client is sent to.
func (r Resolution) Target() string {
	if r.URL != "" {
		return r.URL
	}
	return r.Path
}

// maxHops bounds how many redirects in a row are followed.
const maxHops = 10

// Resolve follows the redirect for a site-relative path, and any redirects it leads to.
// It returns false when there is none, when it loops, and when it ends at a page that is
// gone or not published.
func (s *Store) Resolve(ctx context.Context, siteID uint, path string) (Resolution, bool) {
	if s == nil || siteID == 0 {
		return Resolution{}, false
	}
	seen := map[string]bool{}
	current := NormalizePath(path)
	for hop := 0; hop < maxHops; hop++ {
		if current == "" || seen[current] {
			return Resolution{}, false // a loop: this path leads back to itself
		}
		seen[current] = true

		r, err := s.byPath(ctx, siteID, current)
		if err != nil || r == nil {
			return Resolution{}, false // nothing answers for this path
		}

		if url := strings.TrimSpace(r.URL); url != "" {
			// A path on this site may have a redirect of its own.
			if next, ok := relativePath(url); ok {
				if seen[next] {
					return Resolution{}, false
				}
				if following, err := s.byPath(ctx, siteID, next); err == nil && following != nil {
					current = next
					continue
				}
			}
			return Resolution{URL: url, Temporary: r.Temporary}, true
		}

		if r.PageID == nil || *r.PageID == 0 {
			return Resolution{}, false
		}
		target, err := s.livePage(ctx, *r.PageID)
		if err != nil {
			return Resolution{}, false // deleted, or a draft: not a public destination
		}
		return Resolution{PageID: *r.PageID, Path: s.urlPathOf(ctx, target.Path), Temporary: r.Temporary}, true
	}
	return Resolution{}, false
}

// relativePath returns the site-relative path of an address, and whether it is one.
func relativePath(url string) (string, bool) {
	if strings.HasPrefix(url, "//") || strings.Contains(url, "://") {
		return "", false
	}
	if !strings.HasPrefix(url, "/") {
		return "", false // relative to wherever the visitor was; not ours to resolve
	}
	return NormalizePath(url), true
}

// byPath loads the redirect for a path, or nil when there is none.
func (s *Store) byPath(ctx context.Context, siteID uint, path string) (*Redirect, error) {
	// Find, not First, which would log "record not found" for every 404.
	var found []Redirect
	err := s.db.WithContext(ctx).
		Where("site_id = ? AND old_path = ?", siteID, path).
		Limit(1).
		Find(&found).Error
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &found[0], nil
}

// livePage loads a published page, or fails for one that is gone or is a draft.
func (s *Store) livePage(ctx context.Context, pageID uint) (*page.BasePage, error) {
	var p page.BasePage
	if err := s.db.WithContext(ctx).Select("id", "path", "live").First(&p, pageID).Error; err != nil {
		return nil, err
	}
	if !p.Live {
		return nil, errors.New("redirect: the destination page is not published")
	}
	return &p, nil
}

// urlPathOf is the public URL of a tree path, relative to the default site's root page:
// "root.home.about" -> "/about".
func (s *Store) urlPathOf(ctx context.Context, nodePath page.Ltree) string {
	root, err := s.defaultRootPath(ctx)
	if err != nil {
		return ""
	}
	if url := page.RelativeURL(root, nodePath); url != "" {
		return url
	}
	return "/"
}

// defaultRootPath is the path of the default site's root page.
func (s *Store) defaultRootPath(ctx context.Context) (page.Ltree, error) {
	var site page.Site
	err := s.db.WithContext(ctx).Where("is_default_site = ?", true).First(&site).Error
	if err != nil {
		return page.Ltree(page.RootPath), nil // no site: measure from the top
	}
	var root page.BasePage
	if err := s.db.WithContext(ctx).Select("path").First(&root, site.RootPageID).Error; err != nil {
		return page.Ltree(page.RootPath), nil
	}
	return root.Path, nil
}
