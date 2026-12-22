package redirect

import (
	"context"
	"strings"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
)

// Resolution is where a path leads: either a page or a literal address.
type Resolution struct {
	// PageID is set when the destination is a page, and Path is its URL from the site asked.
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
		return Resolution{PageID: *r.PageID, Path: s.urlFrom(ctx, siteID, target), Temporary: r.Temporary}, true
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
	if err := lookup.First(s.db.WithContext(ctx).Select("id", "path", "live"), &p, pageID); err != nil {
		return nil, err
	}
	if !p.Live {
		return nil, refusal.New("The page to send visitors to is not published.")
	}
	return &p, nil
}

// urlFrom is the URL of a page for a visitor of the given site: a path on that site, or the
// whole address when another site serves the page.
func (s *Store) urlFrom(ctx context.Context, siteID uint, target *page.BasePage) string {
	if root, err := s.rootPath(ctx, siteID); err == nil {
		if url := page.RelativeURL(root, target.Path); url != "" {
			return url
		}
	}
	return target.GetURL()
}
