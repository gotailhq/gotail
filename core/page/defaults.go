package page

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/cache"
	"gorm.io/gorm"
)

// A page's public URL is its path minus the site root's path. The path is in
// the row; the root is not, because it belongs to whichever site serves the
// page rather than to the page. So producing a URL needs one lookup that a row
// cannot carry.
//
// Store does that lookup once per read and stamps the result onto every page it
// returns, which is the cheap path (BasePage.GetURL then does string work
// only). This file covers the other path: a page read with plain GORM, or
// built by hand, where nobody stamped anything. GetURL falls back to the
// process-wide default resolved here, so this works with no Store involved:
//
//	var article models.ArticlePage
//	db.Table("page_article_pages").First(&article)
//	article.GetURL() // "/blog/hello"
//
// The fallback costs one query the first time and nothing afterwards: the
// answer is cached and thrown away whenever a site changes (Store.SiteStamp).
//
// One default database per process is assumed, which is what a goTail app
// already has. A page read through a Store uses that Store's own handle
// regardless, and needs none of this.

// UseDefaultDB tells the package which database to ask when a page's URL has to
// be resolved and no Store did it. gotail.New calls it; a project that builds
// its own stores can ignore it, since pages read through a Store never need
// the fallback.
func UseDefaultDB(db *gorm.DB) { defaultDB.Store(&db) }

// SetDefaultBaseURL sets the public base URL that GetAbsoluteURL prefixes for
// pages the fallback resolves. gotail.New calls it from Config.BaseURL.
func SetDefaultBaseURL(baseURL string) { defaultBaseURL.Store(&baseURL) }

// UseDefaultCache tells the package where the counters that invalidate the
// fallback cache live. gotail.New calls it.
func UseDefaultCache(c cache.Cache) { defaultGens.Store(cache.NewGenerations(c)) }

// defaultSiteStamp is the shared site counter when a cache was installed, and
// this process's own site writes when none was.
func defaultSiteStamp(ctx context.Context) string {
	if g := defaultGens.Load(); g != nil {
		return g.Stamp(ctx, cache.ScopeSites)
	}
	return strconv.FormatInt(localSiteVersion.Load(), 10)
}

// ResetDefaults drops the process-wide defaults UseDefaultDB and
// SetDefaultBaseURL install. Intended for tests.
func ResetDefaults() {
	defaultDB.Store(nil)
	defaultBaseURL.Store(nil)
	defaultGens.Store(nil)
	cachedRootPath.Store(nil)
}

// defaultRootPath returns the path that public URLs are measured from: the
// default site's root page, or the top of the tree when no site exists yet (a
// project that has not been given a site still gets sensible URLs).
//
// It takes a database so a Store can resolve through its own handle; the
// fallback passes the default one. The answer is shared: the same database
// backs every Store in a process, so they must agree, and the site stamp
// invalidates it when a site changes.
func defaultRootPath(ctx context.Context, db *gorm.DB) (Ltree, error) {
	version := defaultSiteStamp(ctx)
	if v := cachedRootPath.Load(); v != nil && v.stamp == version {
		return v.path, nil
	}
	if db == nil {
		if p := defaultDB.Load(); p != nil {
			db = *p
		}
	}
	if db == nil {
		return "", ErrNotFound
	}

	var root Ltree
	var site Site
	// A missing sites table (a fixture that only migrated pages) or a missing
	// site row both mean "no site configured" rather than a failure.
	if err := db.WithContext(ctx).Where("is_default_site = ?", true).First(&site).Error; err == nil {
		// Read the root row directly rather than through GetPage, which would
		// stamp a URL base and come straight back here.
		var rootPage BasePage
		if err := db.WithContext(ctx).First(&rootPage, site.RootPageID).Error; err != nil {
			return "", ErrNotFound
		}
		root = rootPage.Path
	} else {
		// No site: measure from the abstract root, when the tree has one.
		var top BasePage
		if err := db.WithContext(ctx).Where("path = ?", RootPath).First(&top).Error; err != nil {
			return "", ErrNotFound
		}
		root = top.Path
	}
	cachedRootPath.Store(&rootPathEntry{stamp: version, path: root})
	return root, nil
}

// rootPathEntry is one cached default-site root resolution.
type rootPathEntry struct {
	stamp string
	path  Ltree
}

var (
	// defaultGens carries the counters of the app cache, when one was installed.
	defaultGens atomic.Pointer[cache.Generations]
	// cachedRootPath holds the resolved default site root, tagged with the stamp
	// it was read at.
	cachedRootPath atomic.Pointer[rootPathEntry]
	// defaultDB is the handle the fallback queries. Unexported: UseDefaultDB
	// sets it.
	defaultDB atomic.Pointer[*gorm.DB]
	// defaultBaseURL is Config.BaseURL, for GetAbsoluteURL on a page the
	// fallback resolved.
	defaultBaseURL atomic.Pointer[string]
)

// baseURLDefault returns the process-wide public base URL.
func baseURLDefault() string {
	if p := defaultBaseURL.Load(); p != nil {
		return strings.TrimRight(*p, "/")
	}
	return ""
}
