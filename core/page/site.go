package page

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/cache"
	"gorm.io/gorm"
)

// ErrNoSite is returned when no site matches the request host.
var ErrNoSite = errors.New("page: no site for host")

// Site maps a hostname to the page that serves "/" for that host. Port is
// stored for URL generation only; request matching uses the hostname alone
// (the port does not affect request handling).
type Site struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Hostname      string `gorm:"size:255;uniqueIndex" json:"hostname"`
	Port          int    `gorm:"not null;default:80" json:"port"`
	SiteName      string `gorm:"size:255" json:"site_name"`
	RootPageID    uint   `gorm:"index" json:"root_page_id"`
	IsDefaultSite bool   `gorm:"not null;default:false" json:"is_default_site"`
}

// TableName is the shared table for all sites.
func (Site) TableName() string { return "sites" }

// localSiteVersion counts the sites written through any Store in this process.
// It exists for the fallback in defaults.go, which resolves a root path with no
// Store involved.
var localSiteVersion atomic.Int64

// SiteStamp returns a value that changes whenever a site is created, edited or
// deleted, in this process or another one. Caches derived from the sites table
// are keyed by it.
func (s *Store) SiteStamp(ctx context.Context) string {
	local := strconv.FormatInt(s.writes.Load(), 10)
	return local + "." + s.gens.Stamp(ctx, cache.ScopeSites)
}

// loopbackHosts are the spellings of the local machine that a site's hostname
// can use.
var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

// requestHostname is the host part of a Request's Host header: lower case, with
// the port removed. An IPv6 literal is bracketed when it carries a port, and its
// colons are part of the address either way, so only a host with a single colon
// and digits after it is cut.
func requestHostname(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end > 0 {
			return host[1:end]
		}
		return host
	}
	first := strings.IndexByte(host, ':')
	if first >= 0 && strings.LastIndexByte(host, ':') == first && isDigits(host[first+1:]) {
		return host[:first]
	}
	return host
}

// isDigits reports whether s is one or more digits, which is what a port is.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// loopbackName reports whether a hostname is the machine itself.
func loopbackName(host string) bool {
	if host == "localhost" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// siteChanged invalidates every cache derived from the sites table.
func (s *Store) siteChanged(ctx context.Context) {
	s.writes.Add(1)
	localSiteVersion.Add(1)
	if err := s.gens.Bump(ctx, cache.ScopeSites); err != nil {
		slog.Error("gotail page: bumping the sites counter", "error", err)
	}
}

// FindSiteForRequest resolves the site serving a request host: an exact
// hostname match wins, then any other spelling of the loopback host, then the
// default site. Port is not part of the match.
func (s *Store) FindSiteForRequest(ctx context.Context, host string) (*Site, error) {
	host = requestHostname(host)
	// One query for the host and every spelling of the loopback host: the hostnames
	// a site might be configured with, asked for at once. Asking twice would leave a
	// miss in the query log for a request that is perfectly ordinary.
	wanted := []string{host}
	if loopbackName(host) {
		// localhost and 127.0.0.1 are the same machine. A site is configured with
		// one spelling and reached with another — a browser, curl and a test each
		// pick their own — so either has to answer for both.
		wanted = append(wanted, loopbackHosts...)
	}
	var found []Site
	if err := s.db.WithContext(ctx).Where("hostname IN ?", wanted).Order("id").Find(&found).Error; err != nil {
		return nil, err
	}
	// The exact spelling wins over another way of writing the same host.
	for i := range found {
		if strings.EqualFold(found[i].Hostname, host) {
			return &found[i], nil
		}
	}
	if len(found) > 0 {
		return &found[0], nil
	}
	return s.FindDefaultSite(ctx)
}

// FindDefaultSite returns the default site, or ErrNoSite when there is none. It
// reads with Find rather than First: a database with no default site is a state to
// report, not a query error to log on every request.
func (s *Store) FindDefaultSite(ctx context.Context) (*Site, error) {
	var found []Site
	if err := s.db.WithContext(ctx).Where("is_default_site = ?", true).Order("id").Limit(1).Find(&found).Error; err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNoSite
	}
	return &found[0], nil
}

// EnsureDefaultSite creates the default site pointing at rootPage when no
// site exists yet. It is a no-op when any site already exists.
func (s *Store) EnsureDefaultSite(ctx context.Context, hostname string, rootPageID uint) error {
	var count int64
	if err := s.db.WithContext(ctx).Model(&Site{}).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	site := Site{Hostname: hostname, Port: 80, RootPageID: rootPageID, IsDefaultSite: true}
	return s.db.WithContext(ctx).Create(&site).Error
}

// ListSites returns all sites ordered by id.
func (s *Store) ListSites(ctx context.Context) ([]Site, error) {
	var out []Site
	err := s.db.WithContext(ctx).Order("id ASC").Find(&out).Error
	return out, err
}

// GetSite loads a site by ID.
func (s *Store) GetSite(ctx context.Context, id uint) (*Site, error) {
	var out Site
	if err := s.db.WithContext(ctx).First(&out, id).Error; err != nil {
		return nil, ErrNotFound
	}
	return &out, nil
}

// CreateSite inserts a new site. Hostname must be unique among sites. The
// created id is written into *site on success.
func (s *Store) CreateSite(ctx context.Context, site *Site) error {
	if strings.TrimSpace(site.Hostname) == "" {
		return errors.New("page: site hostname must not be empty")
	}
	site.Hostname = strings.ToLower(strings.TrimSpace(site.Hostname))
	var dup Site
	err := s.db.WithContext(ctx).Where("hostname = ?", site.Hostname).First(&dup).Error
	if err == nil {
		return errors.New("page: a site with hostname " + site.Hostname + " already exists")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if site.Port == 0 {
		site.Port = 80
	}
	if err := s.db.WithContext(ctx).Create(site).Error; err != nil {
		return err
	}
	s.siteChanged(ctx) // cached host -> root resolutions are stale now
	return nil
}

// UpdateSite persists the given site's fields (hostname stays unique).
func (s *Store) UpdateSite(ctx context.Context, site Site) error {
	if strings.TrimSpace(site.Hostname) == "" {
		return errors.New("page: site hostname must not be empty")
	}
	site.Hostname = strings.ToLower(strings.TrimSpace(site.Hostname))
	var dup Site
	err := s.db.WithContext(ctx).Where("hostname = ? AND id <> ?", site.Hostname, site.ID).First(&dup).Error
	if err == nil {
		return errors.New("page: a site with hostname " + site.Hostname + " already exists")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	updates := map[string]any{
		"hostname":        site.Hostname,
		"port":            site.Port,
		"site_name":       site.SiteName,
		"root_page_id":    site.RootPageID,
		"is_default_site": site.IsDefaultSite,
	}
	if err := s.db.WithContext(ctx).Model(&Site{}).Where("id = ?", site.ID).Updates(updates).Error; err != nil {
		return err
	}
	s.siteChanged(ctx) // cached host -> root resolutions are stale now
	return nil
}

// DeleteSite removes a site by ID.
func (s *Store) DeleteSite(ctx context.Context, id uint) error {
	res := s.db.WithContext(ctx).Delete(&Site{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	s.siteChanged(ctx)
	return nil
}
