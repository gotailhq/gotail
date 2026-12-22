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
func SetDefaultBaseURL(baseURL string) {
	defaultBaseURL.Store(&baseURL)
	defaultSites.Store(nil)
}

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
	defaultSites.Store(nil)
}

// defaultURLBase is the URL base of a page that no Store stamped. It is empty when the
// sites cannot be read.
func defaultURLBase(path Path) urlBase {
	ctx := context.Background()
	stamp := defaultSiteStamp(ctx)
	sites := defaultSites.Load()
	if !sites.current(stamp) {
		db := defaultDB.Load()
		if db == nil {
			return urlBase{}
		}
		var err error
		if sites, err = loadSites(ctx, *db, stamp, baseURLDefault()); err != nil {
			return urlBase{}
		}
		defaultSites.Store(sites)
	}
	return sites.urlBaseOf(path)
}

var (
	defaultGens    atomic.Pointer[cache.Generations]
	defaultSites   atomic.Pointer[siteTable]
	defaultDB      atomic.Pointer[*gorm.DB]
	defaultBaseURL atomic.Pointer[string]
)

func baseURLDefault() string {
	if p := defaultBaseURL.Load(); p != nil {
		return strings.TrimRight(*p, "/")
	}
	return ""
}
