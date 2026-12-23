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
			tree.Origin = tree.origin(base.Scheme)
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

// forHost finds the site for a request host: an exact match, then another name of the
// loopback host, then the default site. The port is ignored.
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

// urlBaseOf returns what the URL of the page at path is measured from: the nearest site
// root above it. The site of the base URL wins a tie, or without one the default site.
func (t *siteTable) urlBaseOf(path Path) urlBase {
	if len(t.trees) == 0 {
		return urlBase{root: RootPath, base: t.baseURL, known: true}
	}
	best := urlBase{known: true}
	for _, tree := range t.trees {
		if tree.RootPath == "" || !tree.RootPath.IsAncestorOf(path) || len(tree.RootPath) < len(best.root) {
			continue
		}
		if tree.RootPath != best.root || tree.Origin == t.baseURL || t.baseURL == "" && tree.IsDefaultSite {
			best.root, best.base = tree.RootPath, tree.Origin
		}
	}
	best.absolute = len(t.trees) > 1
	return best
}

// origin is the public address of a site. scheme is that of the project's base URL.
func (s Site) origin(scheme string) string {
	usual := s.Port == 0 || s.Port == 80 || s.Port == 443
	if s.Port == 443 || usual && scheme == "https" {
		scheme = "https://"
	} else {
		scheme = "http://"
	}
	if !usual {
		return scheme + net.JoinHostPort(s.Hostname, strconv.Itoa(s.Port))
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

// SiteForHost returns the site that answers a request host, which may carry a port. An
// unknown host gets the default site, and ErrNoSite means that there is none.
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

// ReloadSites is for a change by other means: of a site, or of what a rendered page shows.
func (s *Store) ReloadSites(ctx context.Context) { s.siteChanged(ctx) }
