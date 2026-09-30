package redirect

import (
	"context"
	"errors"
	"strings"

	"github.com/gotailhq/gotail/core/page"
)

// Resolution is where a path leads: a page to serve, or an address to send the
// client to. Exactly one of the two is filled in.
type Resolution struct {
	// PageID is set when the destination is a page, and Path is that page's
	// site-relative URL.
	PageID uint
	Path   string
	// URL is set when the destination is a literal address.
	URL string
	// Temporary distinguishes the two status codes a client reacts to: false is
	// a 301, true is a 302.
	Temporary bool
}

// Target is the string a client is sent to: the path for a page, the URL for an
// address.
func (r Resolution) Target() string {
	if r.URL != "" {
		return r.URL
	}
	return r.Path
}

// maxHops bounds a chain of URL destinations. One redirect pointing at another
// is legal — a path moved twice, with the middle one left in place — and each
// hop is another lookup, so the count has to stop somewhere.
const maxHops = 10

// Resolve follows the redirect for a site-relative path and reports where the
// request should end up. The second result is false when there is no redirect
// for the path, or when it leads nowhere — a page that is gone or unpublished,
// or a chain that turns back on itself. Both mean the same thing to a caller:
// serve the 404 you were about to serve anyway.
//
// A URL destination is followed when it is itself a path with a redirect on it,
// so a path moved twice still lands where it was last put. A page destination is
// final, and for the same kind of reason from the other side: the page owns its
// URL, so there is nowhere left to go.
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
			// A site-relative address may itself have been redirected since;
			// an absolute one belongs to another server, and is final.
			if next, ok := relativePath(url); ok {
				if seen[next] {
					// The chain has come back to a path it already passed:
					// serving either end would send a client in a circle, so
					// neither is served.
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

// relativePath returns the site-relative path of an address, and whether it is
// one: an absolute URL points at another server, so there is nothing here to
// follow.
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
	// Find, not First: most paths have no redirect — every 404 checks — and First
	// logs a miss for each of those checks.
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
// A redirect to either would promise a visitor something that is not there.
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

// urlPathOf is a node path as the public URL a visitor sees, measured from the
// default site's root: "root.home.about" -> "/about". The site's own root page
// is "/", never the empty string.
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

// defaultRootPath is the path of the page serving / — the measure every public
// URL on a site is relative to.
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
