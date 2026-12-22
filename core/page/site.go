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

// ErrNoSite is returned when no site matches the host and there is no default site.
var ErrNoSite = errors.New("page: no site for host")

// Site maps a hostname to the page that serves "/" for it. Port is stored but not used.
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

// localSiteVersion counts the site changes made by every Store in this process.
var localSiteVersion atomic.Int64

// SiteStamp changes when this Store, or one that shares its cache, changes a site.
func (s *Store) SiteStamp(ctx context.Context) string {
	local := strconv.FormatInt(s.writes.Load(), 10)
	return local + "." + s.gens.Stamp(ctx, cache.ScopeSites)
}

// loopbackHosts are the names of the local machine that a site may use.
var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

// requestHostname returns the lower-case host without its port. Only a single colon marks
// a port: an IPv6 address has several.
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

// FindSiteForRequest finds the site for a request host: an exact match, then another name
// of the loopback host, then the default site. The port is ignored.
func (s *Store) FindSiteForRequest(ctx context.Context, host string) (*Site, error) {
	host = requestHostname(host)
	wanted := []string{host}
	if loopbackName(host) {
		wanted = append(wanted, loopbackHosts...)
	}
	var found []Site
	if err := s.db.WithContext(ctx).Where("hostname IN ?", wanted).Order("id").Find(&found).Error; err != nil {
		return nil, err
	}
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

// FindDefaultSite returns the default site, or ErrNoSite when there is none.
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

// EnsureDefaultSite creates the default site when no site exists yet.
func (s *Store) EnsureDefaultSite(ctx context.Context, hostname string, rootPageID uint) error {
	var count int64
	if err := s.db.WithContext(ctx).Model(&Site{}).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	site := Site{Hostname: hostname, Port: 80, RootPageID: rootPageID, IsDefaultSite: true}
	if err := s.db.WithContext(ctx).Create(&site).Error; err != nil {
		return err
	}
	s.siteChanged(ctx)
	return nil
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

// CreateSite inserts a site. The hostname must be unique.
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
	s.siteChanged(ctx)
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
	s.siteChanged(ctx)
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
