package page

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/cache"
	"gorm.io/gorm"
)

// These process-wide defaults give a URL to pages that no Store stamped, such as those
// read with plain GORM.

// UseDefaultDB sets the database GetURL asks when a page has no URL base.
func UseDefaultDB(db *gorm.DB) { defaultDB.Store(&db) }

// SetDefaultBaseURL sets the public base URL for pages that have no URL base.
func SetDefaultBaseURL(baseURL string) { defaultBaseURL.Store(&baseURL) }

// UseDefaultCache sets the cache that tells new Stores and GetURL about site changes.
func UseDefaultCache(c cache.Cache) { defaultGens.Store(cache.NewGenerations(c)) }

// defaultSiteStamp is SiteStamp without a Store.
func defaultSiteStamp(ctx context.Context) string {
	if g := defaultGens.Load(); g != nil {
		return g.Stamp(ctx, cache.ScopeSites)
	}
	return strconv.FormatInt(localSiteVersion.Load(), 10)
}

// ResetDefaults clears the process-wide defaults. Intended for tests.
func ResetDefaults() {
	defaultDB.Store(nil)
	defaultBaseURL.Store(nil)
	defaultGens.Store(nil)
	cachedRootPath.Store(nil)
}

// defaultRootPath returns the path URLs are measured from: the default site's root page,
// or the top of the tree without a site. The cached answer assumes one database per
// process.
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
	// An error counts as no site: a test may have no sites table.
	if err := db.WithContext(ctx).Where("is_default_site = ?", true).First(&site).Error; err == nil {
		// Not GetPage, which would call back into this function.
		var rootPage BasePage
		if err := db.WithContext(ctx).First(&rootPage, site.RootPageID).Error; err != nil {
			return "", ErrNotFound
		}
		root = rootPage.Path
	} else {
		var top BasePage
		if err := db.WithContext(ctx).Where("path = ?", RootPath).First(&top).Error; err != nil {
			return "", ErrNotFound
		}
		root = top.Path
	}
	cachedRootPath.Store(&rootPathEntry{stamp: version, path: root})
	return root, nil
}

type rootPathEntry struct {
	stamp string
	path  Ltree
}

var (
	defaultGens atomic.Pointer[cache.Generations]
	// cachedRootPath is valid while the site stamp is unchanged.
	cachedRootPath atomic.Pointer[rootPathEntry]
	defaultDB      atomic.Pointer[*gorm.DB]
	defaultBaseURL atomic.Pointer[string]
)

func baseURLDefault() string {
	if p := defaultBaseURL.Load(); p != nil {
		return strings.TrimRight(*p, "/")
	}
	return ""
}
