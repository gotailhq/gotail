package page

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/internal/instead"
	"gotail.org/internal/refusal"
)

// Site maps a hostname to the page that serves "/" for it. A Port other than 80 and 443
// becomes part of its URLs.
//
//	db.Create(&page.Site{Hostname: "sea.example.com", RootPageID: sea.ID})
//
// One site is always the default, and another one takes its place when it gets IsDefaultSite. The
// program knows a new or changed site at once. What is wrong with it comes back as the error.
type Site struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	Hostname      string `gorm:"uniqueIndex" json:"hostname"`
	Port          int    `gorm:"not null;default:80" json:"port"`
	SiteName      string `json:"site_name"`
	RootPageID    uint   `gorm:"index" json:"root_page_id"`
	IsDefaultSite bool   `gorm:"not null;default:false" json:"is_default_site"`

	Hook siteHook `gorm:"-" json:"-"` // lets GoTail check what GORM is going to store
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
	if err := instead.Own(s.db.WithContext(ctx)).Create(&site).Error; err != nil { // whatever the base URL has for a name
		return err
	}
	s.siteChanged(ctx)
	return nil
}

// siteHook does for a site what Path does for a page, see internal/instead.
type siteHook struct{}

func (siteHook) CreateClauses(*schema.Field) []clause.Interface { return siteRows.Creates() }
func (siteHook) UpdateClauses(*schema.Field) []clause.Interface { return siteRows.Updates() }
func (siteHook) DeleteClauses(*schema.Field) []clause.Interface { return siteRows.Deletes() }

var siteRows = instead.Rows[*Site]{In: alone, Add: addSite, Change: changeSite, Remove: removeSite}

// alone lets a statement be the only one that changes the pages and what belongs to them.
func alone(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return NewStore(db).change(db.Statement.Context, fn)
}

func addSite(tx *gorm.DB, end *instead.End, site *Site) error {
	others, err := checkSite(tx, site)
	if err != nil {
		return err
	}
	site.IsDefaultSite = site.IsDefaultSite || others == 0
	if site.Port == 0 {
		site.Port = 80
	}
	if err := tx.Create(site).Error; err != nil {
		return err
	}
	return siteIsStored(tx, end, site)
}

func changeSite(tx *gorm.DB, end *instead.End, site, before *Site) error {
	if _, err := checkSite(tx, site); err != nil {
		return err
	}
	if before.IsDefaultSite && !site.IsDefaultSite {
		return refusal.New("One site has to be the default. Make another one the default instead.")
	}
	if err := tx.Select("*").Updates(site).Error; err != nil {
		return err
	}
	return siteIsStored(tx, end, site)
}

func removeSite(tx *gorm.DB, end *instead.End, site *Site) error {
	if site.IsDefaultSite {
		return refusal.New("%s is the default site. Make another one the default first.", site.Hostname)
	}
	if err := tx.Delete(site).Error; err != nil {
		return err
	}
	sitesHaveChanged(tx, end)
	return nil
}

func siteIsStored(tx *gorm.DB, end *instead.End, site *Site) error {
	if site.IsDefaultSite {
		if err := tx.Model(&Site{}).Where("id <> ?", site.ID).Update("is_default_site", false).Error; err != nil {
			return err
		}
	}
	sitesHaveChanged(tx, end)
	return nil
}

func sitesHaveChanged(tx *gorm.DB, end *instead.End) {
	s := NewStore(tx)
	s.end = end
	s.siteChanged(tx.Statement.Context)
}

var hostnames = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]{0,251}[a-z0-9])?$`)

// checkSite refuses a site that could not work, and returns how many others there are.
func checkSite(tx *gorm.DB, site *Site) (others int, err error) {
	site.Hostname = strings.ToLower(strings.TrimSpace(site.Hostname))
	if !hostnames.MatchString(site.Hostname) && net.ParseIP(site.Hostname) == nil {
		return 0, refusal.On("hostname", "Hostname must be a name such as example.com, without https:// or a path.")
	}
	var all []Site
	if err := tx.Where("id <> ?", site.ID).Find(&all).Error; err != nil {
		return 0, err
	}
	if slices.ContainsFunc(all, func(o Site) bool { return o.Hostname == site.Hostname }) {
		return 0, refusal.Taken("hostname", "Another site already uses the hostname %s.", site.Hostname)
	}
	if site.RootPageID == 0 {
		return 0, refusal.On("root_page", "Root page is required.")
	}
	switch front, err := readPage(tx, site.RootPageID); {
	case errors.Is(err, ErrNotFound):
		return 0, fmt.Errorf("%w (%w)", refusal.On("root_page", "Unknown root page."), err)
	case err != nil:
		return 0, err
	case IsRoot(front):
		return 0, refusal.On("root_page", "The root page cannot be a site root.")
	}
	return len(all), checkFront(tx, site.RootPageID)
}
