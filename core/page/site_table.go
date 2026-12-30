package page

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/cache"
	"gotail.org/internal/logs"
	"gotail.org/internal/together"
)

// SiteTree is a site with the part of the page tree that it serves.
type SiteTree struct {
	Site
	// RootPath is the path of the page that serves "/", empty when that page is gone.
	RootPath Path
	Origin   string // the public address, "" for a single site without a base URL
}

// Pages narrows a query to the pages of the site: db.Scopes(site.Pages).
func (s SiteTree) Pages(db *gorm.DB) *gorm.DB { return subtreeWhere(db, s.RootPath, true) }

// siteTable is every site, as of one site stamp.
type siteTable struct {
	stamp   string
	read    time.Time
	baseURL string
	trees   []SiteTree
	// onlyPaths is for a program that does not know the base URL. It puts that in front itself, which has to work for every page.
	onlyPaths bool
}

func (t *siteTable) current(stamp string) bool {
	return t != nil && t.stamp == stamp && time.Since(t.read) < maxSiteAge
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
		return urlBase{site: SiteTree{RootPath: RootPath, Origin: t.baseURL}, known: true}
	}
	site := t.siteOf(path)
	if t.onlyPaths {
		site.Origin = ""
	}
	return urlBase{site: site, known: true, absolute: len(t.trees) > 1 && !t.onlyPaths}
}

// maxSiteAge limits how long this server misses the changes of one that shares no cache.
var maxSiteAge = 5 * time.Second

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
	t.onlyPaths = s.isPlain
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

// SiteTrees returns the sites that have pages of their own, the oldest first. Of several with the same pages, such as
// example.com and www.example.com, it has the one that BasePage.Site gives for them.
func (s *Store) SiteTrees(ctx context.Context) ([]SiteTree, error) {
	t, err := s.siteTable(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(t.trees), func(tree SiteTree) bool { return t.siteOf(tree.RootPath).ID != tree.ID }), nil
}

// loopbackHosts are the names of the local machine that a site may use.
var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

// requestHostname returns the lower-case host without its port. Only a single colon marks
// a port: an IPv6 address has several.
func requestHostname(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return strings.Trim(host, "[]")
}

func loopbackName(host string) bool {
	if host == "localhost" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// localSiteVersion counts the site changes made by every Store in this process.
var localSiteVersion atomic.Int64

// SiteStamp changes when a Store of this process, or one that shares its cache, changes a
// site.
func (s *Store) SiteStamp(ctx context.Context) string {
	stamp := strconv.FormatInt(localSiteVersion.Load(), 10) + "." + s.gens.Stamp(ctx, cache.ScopeSites)
	if last := s.lastStamp.Swap(&stamp); last == nil || *last != stamp {
		// A page that is made now is kept under this stamp, so nothing older may get into it.
		together.Changed(s.db, "")
	}
	return stamp
}

// siteChanged empties the caches of the sites and of the rendered pages.
func (s *Store) siteChanged(ctx context.Context) {
	if s.waiting != nil { // nobody else sees the change yet
		s.after(func() { s.siteHasChanged(ctx) })
	}
	s.siteHasChanged(ctx)
}

func (s *Store) siteHasChanged(ctx context.Context) {
	localSiteVersion.Add(1)
	if err := s.gens.Bump(ctx, cache.ScopeSites); err != nil {
		logs.Default().Error("gotail page: bumping the sites counter", "error", err)
	}
}

// ReloadSites is for a change by other means: of a site, or of what a rendered page shows.
func (s *Store) ReloadSites(ctx context.Context) { s.siteChanged(ctx) }

// ErrNoSite is returned when no site matches the host and there is no default site.
var ErrNoSite = errors.New("page: no site for host")
