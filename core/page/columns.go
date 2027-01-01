package page

import (
	"time"

	"gorm.io/gorm"
)

// fillDates brings published_at of some pages in line with whether they are online or planned.
func fillDates(tx *gorm.DB, pages func() *gorm.DB) error {
	planned := tx.Model(&Schedule{}).Select("page_id").Where("failure = ''")
	if err := pages().Where("live = ? AND published_at IS NOT NULL AND id NOT IN (?)", false, planned).UpdateColumn("published_at", nil).Error; err != nil {
		return err
	}
	since := gorm.Expr("COALESCE(first_published_at, last_published_at, created_at)")
	if err := pages().Where("live = ? AND published_at IS NULL", true).UpdateColumn("published_at", since).Error; err != nil {
		return err
	}
	var schedules []Schedule
	offline := pages().Select("id").Where("live = ? AND published_at IS NULL", false)
	if err := tx.Where("failure = '' AND page_id IN (?)", offline).Find(&schedules).Error; err != nil {
		return err
	}
	for _, s := range schedules {
		if err := plan(tx, s.PageID, &s.At); err != nil {
			return err
		}
	}
	return nil
}

// plan stores when a page goes online that is not, or that it does not when at is nil.
func plan(tx *gorm.DB, id uint, at *time.Time) error {
	if at != nil {
		at = new(at.Local()) // SQLite sorts times as texts, and all others are written like this
	}
	return rowsOfPages(tx).Where("id = ? AND live = ?", id, false).UpdateColumn("published_at", at).Error
}

// isToCome reports whether a page has to wait for at. Schedules know no parts of a second.
func isToCome(at, now time.Time) bool { return at.Truncate(time.Second).After(now) }

// onlineSince is the PublishedAt of a page that goes online now, or that is online already. One that was online before gets the date
// from then again, or an old story would be among the newest after a correction.
func (p *BasePage) onlineSince(now time.Time) *time.Time {
	switch {
	case p.Live && p.PublishedAt != nil:
		return p.PublishedAt
	case p.FirstPublishedAt != nil:
		return p.FirstPublishedAt
	case p.PublishedAt != nil && !p.PublishedAt.After(now): // it was planned, and is a moment late
		return p.PublishedAt
	}
	return &now
}
