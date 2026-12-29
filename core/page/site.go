package page

import (
	"context"
	"errors"
	"slices"
	"strings"

	"gorm.io/gorm"

	"gotail.org/internal/lookup"
	"gotail.org/internal/refusal"
)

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
	return siteByID(s.db.WithContext(ctx), id)
}

func siteByID(db *gorm.DB, id uint) (*Site, error) {
	var out Site
	err := lookup.First(db, &out, id)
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
		stored, err := siteByID(tx, site.ID)
		if err != nil {
			return err
		}
		if stored.IsDefaultSite && !site.IsDefaultSite {
			return refusal.New("One site has to be the default. Make another one the default instead.")
		}
		return tx.Model(stored).Updates(map[string]any{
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
	err := s.change(ctx, func(tx *gorm.DB) error {
		site, err := siteByID(tx, id)
		if err != nil {
			return err
		}
		if site.IsDefaultSite {
			return refusal.New("%s is the default site. Make another one the default first.", site.Hostname)
		}
		return tx.Delete(site).Error
	})
	if err != nil {
		return err
	}
	s.siteChanged(ctx)
	return nil
}
