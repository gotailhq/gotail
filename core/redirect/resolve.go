package redirect

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"gotail.org/core/page"
	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
)

// Resolution is where a path leads: either a page or a literal address.
type Resolution struct {
	// PageID is set when the destination is a page, and Path is its URL from the site asked.
	PageID uint
	Path   string
	// URL is set when the destination is a literal address.
	URL string
	// Temporary is true for a 302 and false for a 301. One temporary redirect on the way is
	// enough, because a browser remembers a 301 for good.
	Temporary bool
}

// Target is the address a client is sent to.
func (r Resolution) Target() string {
	if r.URL != "" {
		return r.URL
	}
	return r.Path
}

const maxHops = 10

// Resolve follows the redirect for the path of an address, and any redirects it leads to.
// It returns false when there is none, when it loops, and when it ends at a page that is
// gone or not published.
func (s *Store) Resolve(ctx context.Context, siteID uint, path string) (Resolution, bool) {
	if s == nil || siteID == 0 || !utf8.ValidString(path) || strings.Contains(path, "\x00") {
		return Resolution{}, false
	}
	seen, temporary := map[string]bool{}, false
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
		temporary = temporary || r.Temporary

		if url := strings.TrimSpace(r.URL); url != "" {
			// A path on this site may have a redirect of its own, which counts as long as no page is there.
			if next, ok := relativePath(url); ok {
				if seen[next] {
					return Resolution{}, false
				}
				if following, err := s.byPath(ctx, siteID, next); err == nil && following != nil {
					if isPage, err := s.livePageAtURL(ctx, siteID, next); err == nil && !isPage {
						current = next
						continue
					}
				}
			}
			return Resolution{URL: url, Temporary: temporary}, true
		}

		if r.PageID == nil || *r.PageID == 0 {
			return Resolution{}, false
		}
		target, err := s.livePage(ctx, *r.PageID)
		if err != nil {
			return Resolution{}, false // deleted, or a draft: not a public destination
		}
		return Resolution{PageID: *r.PageID, Path: s.urlFrom(ctx, siteID, target), Temporary: temporary}, true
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

// byPath loads the redirect for a path, or nil when there is none. Sites with the same front page, such as example.com
// and www.example.com, have the same pages, so they share their redirects as well. The site's own one goes first.
func (s *Store) byPath(ctx context.Context, siteID uint, path string) (*Redirect, error) {
	const alike = "SELECT id FROM gotail_sites WHERE root_page_id = (SELECT root_page_id FROM gotail_sites WHERE id = ?)"
	var found []Redirect
	err := s.db.WithContext(ctx).Where("site_id IN ("+alike+") AND old_path = ?", siteID, path).Order("id").Find(&found).Error
	if err != nil || len(found) == 0 {
		return nil, err
	}
	own := slices.IndexFunc(found, func(r Redirect) bool { return r.SiteID == siteID })
	return &found[max(own, 0)], nil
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
	return target.URL()
}
