package page

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// SiteTree is a site with the part of the page tree that it serves.
type SiteTree struct {
	Site
	// RootPath is the path of the page that serves "/", empty when that page is gone.
	RootPath Ltree
}

// siteTable is every site, as of one site stamp.
type siteTable struct {
	stamp string
	trees []SiteTree
}

func loadSites(ctx context.Context, db *gorm.DB, stamp string) (*siteTable, error) {
	t := &siteTable{stamp: stamp}
	var sites []Site
	if err := db.WithContext(ctx).Order("id").Find(&sites).Error; err != nil {
		if db.Migrator().HasTable(&Site{}) {
			return nil, err
		}
		return t, nil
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
// root above it. The default site wins a tie. baseURL is the default site's.
func (t *siteTable) urlBaseOf(path Ltree, baseURL string) urlBase {
	if len(t.trees) == 0 {
		return urlBase{root: RootPath, base: baseURL, known: true}
	}
	best := urlBase{known: true}
	for _, tree := range t.trees {
		if tree.RootPath == "" || !tree.RootPath.IsAncestorOf(path) || len(tree.RootPath) < len(best.root) {
			continue
		}
		if tree.RootPath != best.root || tree.IsDefaultSite {
			best.root, best.base = tree.RootPath, tree.BaseURL(baseURL)
		}
	}
	best.absolute = len(t.trees) > 1
	return best
}

// BaseURL returns the public origin of a site, such as "https://example.com". The default
// site has the project's own, which also tells whether the other sites use https.
func (s Site) BaseURL(projectBaseURL string) string {
	if s.IsDefaultSite {
		return projectBaseURL
	}
	usual := s.Port == 0 || s.Port == 80 || s.Port == 443
	scheme, host := "http://", s.Hostname
	if s.Port == 443 || usual && strings.HasPrefix(projectBaseURL, "https://") {
		scheme = "https://"
	}
	if !usual {
		return scheme + net.JoinHostPort(host, strconv.Itoa(s.Port))
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + host
}

// siteTable returns the sites, read again when the site stamp changes.
func (s *Store) siteTable(ctx context.Context) (*siteTable, error) {
	stamp := s.SiteStamp(ctx)
	if t := s.sites.Load(); t != nil && t.stamp == stamp {
		return t, nil
	}
	t, err := loadSites(ctx, s.db, stamp)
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

// ReloadSites tells every Store that the sites table was changed by other means.
func (s *Store) ReloadSites(ctx context.Context) { s.siteChanged(ctx) }
