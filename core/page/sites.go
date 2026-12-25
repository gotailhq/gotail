package page

import (
	"context"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SiteTree is a site with the part of the page tree that it serves.
type SiteTree struct {
	Site
	// RootPath is the path of the page that serves "/", empty when that page is gone.
	RootPath Path
	Origin   string // the public address, "" for a single site without a base URL
}

// siteTable is every site, as of one site stamp.
type siteTable struct {
	stamp   string
	read    time.Time
	baseURL string
	trees   []SiteTree
}

// maxSiteAge limits how long this server misses the changes of one that shares no cache.
var maxSiteAge = 5 * time.Second

func (t *siteTable) current(stamp string) bool {
	return t != nil && t.stamp == stamp && time.Since(t.read) < maxSiteAge
}

func loadSites(ctx context.Context, db *gorm.DB, stamp, baseURL string) (*siteTable, error) {
	t := &siteTable{stamp: stamp, read: time.Now(), baseURL: baseURL}
	var sites []Site
	if err := db.WithContext(ctx).Order("id").Find(&sites).Error; err != nil {
		return nil, err
	}
	if len(sites) == 0 {
		return t, nil
	}
	ids := make([]uint, len(sites))
	for i, site := range sites {
		ids[i] = site.RootPageID
	}
	var roots []BasePage
	if err := db.WithContext(ctx).Select("id", "path").Where("id IN ?", ids).Find(&roots).Error; err != nil {
		return nil, err
	}
	for _, site := range sites {
		tree := SiteTree{Site: site}
		if i := slices.IndexFunc(roots, func(p BasePage) bool { return p.ID == site.RootPageID }); i >= 0 {
			tree.RootPath = roots[i].Path
		}
		t.trees = append(t.trees, tree)
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	own := t.forHost(base.Host)
	for i := range t.trees {
		if tree := &t.trees[i]; tree == own && (baseURL != "" || len(t.trees) == 1) {
			tree.Origin = baseURL
		} else {
			tree.Origin = tree.origin(base)
		}
	}
	return t, nil
}

func (t *siteTable) find(match func(SiteTree) bool) *SiteTree {
	if i := slices.IndexFunc(t.trees, match); i >= 0 {
		return &t.trees[i]
	}
	return nil
}

// forHost is the site of that name, or of another name of this computer, or the default one.
func (t *siteTable) forHost(host string) *SiteTree {
	host = requestHostname(host)
	if tree := t.find(func(s SiteTree) bool { return strings.EqualFold(s.Hostname, host) }); tree != nil {
		return tree
	}
	if loopbackName(host) {
		if tree := t.find(func(s SiteTree) bool { return slices.Contains(loopbackHosts, s.Hostname) }); tree != nil {
			return tree
		}
	}
	return t.find(func(s SiteTree) bool { return s.IsDefaultSite })
}

// siteOf is the site with the nearest root above path. The base URL or the default breaks a tie.
func (t *siteTable) siteOf(path Path) (best SiteTree) {
	for _, tree := range t.trees {
		if tree.RootPath == "" || !tree.RootPath.IsAncestorOf(path) || len(tree.RootPath) < len(best.RootPath) {
			continue
		}
		if tree.RootPath != best.RootPath || tree.Origin == t.baseURL || t.baseURL == "" && tree.IsDefaultSite {
			best = tree
		}
	}
	return best
}

// urlBaseOf returns what the URL of the page at path is measured from.
func (t *siteTable) urlBaseOf(path Path) urlBase {
	if len(t.trees) == 0 {
		return urlBase{root: RootPath, base: t.baseURL, known: true}
	}
	site := t.siteOf(path)
	return urlBase{root: site.RootPath, base: site.Origin, known: true, absolute: len(t.trees) > 1}
}

// Pages narrows a query to the pages of the site: db.Scopes(site.Pages).
func (s SiteTree) Pages(db *gorm.DB) *gorm.DB { return subtreeWhere(db, s.RootPath, true) }

// origin is the public address of a site. A site without a port has that of the base URL.
func (s Site) origin(base *url.URL) string {
	scheme, port := "http://", strconv.Itoa(s.Port)
	switch s.Port {
	case 443:
		scheme, port = "https://", ""
	case 0, 80:
		port = base.Port()
		if base.Scheme == "https" {
			scheme = "https://"
		}
	}
	if port != "" {
		return scheme + net.JoinHostPort(s.Hostname, port)
	}
	if strings.Contains(s.Hostname, ":") {
		return scheme + "[" + s.Hostname + "]"
	}
	return scheme + s.Hostname
}

// siteTable returns the sites, read again when the site stamp changes.
func (s *Store) siteTable(ctx context.Context) (*siteTable, error) {
	stamp := s.SiteStamp(ctx)
	if t := s.sites.Load(); t.current(stamp) {
		return t, nil
	}
	t, err := loadSites(ctx, s.db, stamp, s.baseURL)
	if err != nil {
		return nil, err
	}
	s.sites.Store(t)
	return t, nil
}

// SiteForHost is the site that answers a request host. An unknown one gets the default site.
func (s *Store) SiteForHost(ctx context.Context, host string) (SiteTree, error) {
	t, err := s.siteTable(ctx)
	if err != nil {
		return SiteTree{}, err
	}
	if tree := t.forHost(host); tree != nil {
		return *tree, nil
	}
	return SiteTree{}, ErrNoSite
}

// Origins are the public addresses of all sites, but for a single one without a base URL.
func (s *Store) Origins(ctx context.Context) (origins []string, err error) {
	t, err := s.siteTable(ctx)
	if err != nil {
		return nil, err
	}
	for _, tree := range t.trees {
		if tree.Origin != "" {
			origins = append(origins, tree.Origin)
		}
	}
	return origins, nil
}

// ReloadSites is for a change by other means: of a site, or of what a rendered page shows.
func (s *Store) ReloadSites(ctx context.Context) { s.siteChanged(ctx) }
