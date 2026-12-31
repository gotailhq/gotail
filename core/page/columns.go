package page

import (
	"slices"
	"time"

	"gorm.io/gorm"
)

// fillColumns brings parent_id and published_at of some pages in line with the rest of what is stored about them: with their paths,
// and with whether they are online or planned. An older version of GoTail does not know these columns, and may have been at work since
// this one was here.
func fillColumns(tx *gorm.DB, which func(q *gorm.DB) *gorm.DB) error {
	pages := func() *gorm.DB { return which(tx.Model(&BasePage{})).Where("path <> ?", RootPath) }
	if err := fillParents(tx, pages); err != nil {
		return err
	}
	return fillDates(tx, pages)
}

// fillDates is the part of fillColumns for published_at.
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

// fillParents compares the paths here and not in SQL, because these are not always as long as the slugs say.
func fillParents(tx *gorm.DB, pages func() *gorm.DB) error {
	type place struct {
		ID, ParentID uint
		Path         Path
	}
	var all, some []place
	if err := tx.Model(&BasePage{}).Select("id", "path").Find(&all).Error; err != nil {
		return err
	}
	at := make(map[Path]uint, len(all))
	for _, p := range all {
		at[p.Path] = p.ID
	}
	if err := pages().Select("id", "parent_id", "path").Find(&some).Error; err != nil {
		return err
	}
	below := map[uint][]uint{}
	for _, p := range some {
		if parent := at[parentPathOf(p.Path)]; parent != p.ParentID {
			below[parent] = append(below[parent], p.ID)
		}
	}
	for parent, ids := range below {
		for ids := range slices.Chunk(ids, 1000) { // a statement holds a limited number of values
			if err := tx.Model(&BasePage{}).Where("id IN ?", ids).UpdateColumn("parent_id", parent).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// plan stores when a page goes online that is not, or that it does not when at is nil.
func plan(tx *gorm.DB, id uint, at *time.Time) error {
	if at != nil {
		at = new(at.Local()) // SQLite sorts times as texts, and all others are written like this
	}
	return tx.Model(&BasePage{}).Where("id = ? AND live = ?", id, false).UpdateColumn("published_at", at).Error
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
