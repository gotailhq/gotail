package page

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gotailhq/gotail/core/cache"
	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/refusal"
	"github.com/gotailhq/gotail/internal/together"
	"gorm.io/gorm"
)

// ErrNoSite is returned when no site matches the host and there is no default site.
var ErrNoSite = errors.New("page: no site for host")

// Site maps a hostname to the page that serves "/" for it. A Port other than 80 and 443
// becomes part of its URLs.
type Site struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Hostname      string `gorm:"uniqueIndex" json:"hostname"`
	Port          int    `gorm:"not null;default:80" json:"port"`
	SiteName      string `json:"site_name"`
	RootPageID    uint   `gorm:"index" json:"root_page_id"`
	IsDefaultSite bool   `gorm:"not null;default:false" json:"is_default_site"`
}

// TableName is the shared table for all sites.
func (Site) TableName() string { return "gotail_sites" }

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

// siteChanged empties the caches of the sites and of the rendered pages.
func (s *Store) siteChanged(ctx context.Context) {
	localSiteVersion.Add(1)
	if err := s.gens.Bump(ctx, cache.ScopeSites); err != nil {
		slog.Error("gotail page: bumping the sites counter", "error", err)
	}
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
	err := lookup.First(s.db.WithContext(ctx), &out, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateSite inserts a site. The hostname must be unique, and the first one is the default.
func (s *Store) CreateSite(ctx context.Context, site *Site) error {
	return s.saveSite(ctx, site, func(tx *gorm.DB, others int64) error {
		site.IsDefaultSite = site.IsDefaultSite || others == 0
		if site.Port == 0 {
			site.Port = 80
		}
		return tx.Create(site).Error
	})
}

// UpdateSite persists the given site's fields (hostname stays unique).
func (s *Store) UpdateSite(ctx context.Context, site Site) error {
	return s.saveSite(ctx, &site, func(tx *gorm.DB, _ int64) error {
		var stored Site
		if err := lookup.First(tx, &stored, site.ID); errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if stored.IsDefaultSite && !site.IsDefaultSite {
			return refusal.New("One site has to be the default. Make another one the default instead.")
		}
		return tx.Model(&stored).Updates(map[string]any{
			"hostname":        site.Hostname,
			"port":            site.Port,
			"site_name":       site.SiteName,
			"root_page_id":    site.RootPageID,
			"is_default_site": site.IsDefaultSite,
		}).Error
	})
}

// saveSite runs save, which gets the number of other sites, and leaves one default site.
func (s *Store) saveSite(ctx context.Context, site *Site, save func(tx *gorm.DB, others int64) error) error {
	site.Hostname = strings.ToLower(strings.TrimSpace(site.Hostname))
	if site.Hostname == "" {
		return refusal.On("hostname", "A hostname is required.")
	}
	err := s.change(ctx, func(tx *gorm.DB) error {
		var others []Site
		if err := tx.Where("id <> ?", site.ID).Find(&others).Error; err != nil {
			return err
		}
		if slices.ContainsFunc(others, func(o Site) bool { return o.Hostname == site.Hostname }) {
			return refusal.Taken("hostname", "Another site already uses the hostname %s.", site.Hostname)
		}
		if err := checkFront(tx, site.RootPageID); err != nil {
			return err
		}
		if err := save(tx, int64(len(others))); err != nil || !site.IsDefaultSite {
			return err
		}
		return tx.Model(&Site{}).Where("id <> ?", site.ID).Update("is_default_site", false).Error
	})
	if err != nil {
		return err
	}
	s.siteChanged(ctx)
	return nil
}

// DeleteSite removes a site by ID, but not the default one.
func (s *Store) DeleteSite(ctx context.Context, id uint) error {
	site, err := s.GetSite(ctx, id)
	if err != nil {
		return err
	}
	if site.IsDefaultSite {
		return refusal.New("%s is the default site. Make another one the default first.", site.Hostname)
	}
	if err := s.db.WithContext(ctx).Delete(site).Error; err != nil {
		return err
	}
	s.siteChanged(ctx)
	return nil
}
