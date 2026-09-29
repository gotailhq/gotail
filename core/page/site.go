package page

import (
	"context"
	"errors"
	"log/slog"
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

// siteChanged invalidates every cache derived from the sites table.
func (s *Store) siteChanged(ctx context.Context) {
	s.writes.Add(1)
	localSiteVersion.Add(1)
	if err := s.gens.Bump(ctx, cache.ScopeSites); err != nil {
		slog.Error("gotail page: bumping the sites counter", "error", err)
	}
}

// FindSiteForRequest resolves the site serving a request host: an exact
// hostname match wins, then the default site. Port is not part of the match.
func (s *Store) FindSiteForRequest(ctx context.Context, host string) (*Site, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i] // strip the port from "host:port"
	}
	var out Site
	err := s.db.WithContext(ctx).Where("hostname = ?", host).First(&out).Error
	if err == nil {
		return &out, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var dflt Site
	err = s.db.WithContext(ctx).Where("is_default_site = ?", true).First(&dflt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNoSite
	}
	if err != nil {
		return nil, err
	}
	return &dflt, nil
}

// FindDefaultSite returns the default site, or ErrNoSite when there is none.
func (s *Store) FindDefaultSite(ctx context.Context) (*Site, error) {
	var out Site
	err := s.db.WithContext(ctx).Where("is_default_site = ?", true).First(&out).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNoSite
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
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
