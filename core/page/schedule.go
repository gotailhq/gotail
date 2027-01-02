package page

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/refusal"
)

// Schedule is a page that goes online at a set time. Whatever changes the page, or whether
// it is online, cancels it.
type Schedule struct {
	PageID  uint      `gorm:"primaryKey;autoIncrement:false"`
	At      time.Time `gorm:"not null;index"` // in UTC, because SQLite compares it as a text
	SetBy   uint      `gorm:"not null"`       // an account
	SetAt   time.Time `gorm:"not null"`
	Failure string    `gorm:"type:text;not null"` // why it could not go online then. Nobody tries it again.
}

func (Schedule) TableName() string { return "gotail_page_schedules" }

// ErrNotScheduled is returned for a schedule that is no longer there: it was cancelled, or
// another server has published the page.
var ErrNotScheduled = refusal.New("This page is not scheduled any more.")

// SchedulePublish lets the draft of a page go online at a set time, in the name of the account by,
// which has to be one that may publish then, or 0. It is what is stored of p that goes online: call
// SavePage first if you have changed it. A time that was set before no longer counts.
func (s *Store) SchedulePublish(ctx context.Context, p PageInterface, at time.Time, by uint, when ...Condition) error {
	schedule, err := newSchedule(p.GetBasePage().ID, at, by)
	if err != nil {
		return err
	}
	err = s.changePage(ctx, schedule.PageID, when, func(tx *gorm.DB, stored *BasePage) error {
		if stored.Live && !stored.HasUnpublishedChanges {
			return refusal.New("There is nothing to publish: visitors see this version already.")
		}
		if err := tx.Save(schedule).Error; err != nil {
			return err
		}
		return plan(tx, schedule.PageID, &schedule.At)
	})
	if base := p.GetBasePage(); err == nil && !base.Live {
		base.PublishedAt = new(schedule.At.Local())
	}
	return err
}

func newSchedule(page uint, at time.Time, by uint) (*Schedule, error) {
	now := time.Now().UTC()
	schedule := &Schedule{PageID: page, At: at.UTC().Truncate(time.Second), SetBy: by, SetAt: now.Truncate(time.Microsecond)}
	if !schedule.At.After(now) {
		return nil, refusal.New("This time is over already.")
	}
	if schedule.At.Year() > 9999 { // SQLite could not read it back
		return nil, refusal.New("This time is too far away.")
	}
	return schedule, nil
}

// CancelSchedule leaves the page as it is.
func (s *Store) CancelSchedule(ctx context.Context, p PageInterface) error {
	err := s.changePage(ctx, p.GetBasePage().ID, nil, func(tx *gorm.DB, stored *BasePage) error {
		cancelled := deleteSchedules(tx, stored.ID)
		if cancelled.Error == nil && cancelled.RowsAffected == 0 {
			return ErrNotScheduled
		}
		if cancelled.Error != nil {
			return cancelled.Error
		}
		return plan(tx, stored.ID, nil)
	})
	if base := p.GetBasePage(); err == nil && !base.Live {
		base.PublishedAt = nil
	}
	return err
}

// Unscheduled is the schedule that the last change of p has cancelled, or nil: SavePage,
// DiscardDraft, Unpublish and SendBack do that.
func (p *BasePage) Unscheduled() *Schedule { return p.unscheduled }

// unschedule cancels the schedule of p, inside the transaction that changes p. One that has failed
// is only deleted, because p was not going to go online any more.
func (p *BasePage) unschedule(tx *gorm.DB) error {
	p.unscheduled = nil
	found, err := findSchedules(tx.Where("page_id = ?", p.ID))
	if err != nil || len(found) == 0 {
		return err
	}
	if found[0].Failure == "" {
		p.unscheduled = &found[0]
	}
	if !p.Live {
		p.PublishedAt = nil
	}
	return errors.Join(deleteSchedules(tx, p.ID).Error, plan(tx, p.ID, nil))
}

func deleteSchedules(tx *gorm.DB, ids any) *gorm.DB {
	return tx.Where("page_id IN (?)", ids).Delete(&Schedule{})
}

// Schedules returns the schedules by page, with those that have failed.
func (s *Store) Schedules(ctx context.Context, pages []uint) (map[uint]Schedule, error) {
	schedules := map[uint]Schedule{}
	for ids := range slices.Chunk(pages, 1000) { // a statement holds a limited number of values
		found, err := findSchedules(s.db.WithContext(ctx).Where("page_id IN ?", ids))
		if err != nil {
			return nil, err
		}
		for _, schedule := range found {
			schedules[schedule.PageID] = schedule
		}
	}
	return schedules, nil
}

// NextSchedules returns what needs somebody because it has failed, and then what goes online next.
func (s *Store) NextSchedules(ctx context.Context, limit int) ([]Schedule, error) {
	return findSchedules(notDeleted(s.db.WithContext(ctx)).Order("CASE WHEN failure = '' THEN 1 ELSE 0 END, at, page_id").Limit(limit))
}

// DueSchedules returns the schedules whose time has come, for PublishScheduled.
func (s *Store) DueSchedules(ctx context.Context) ([]Schedule, error) {
	return findSchedules(notDeleted(s.db.WithContext(ctx)).Where("at <= ? AND failure = ''", time.Now().UTC()).Order("at, page_id"))
}

func findSchedules(q *gorm.DB) (found []Schedule, err error) {
	return found, q.Find(&found).Error
}

// same finds the schedule only as long as nobody has cancelled it or set another one.
func (due Schedule) same(tx *gorm.DB) *gorm.DB {
	return tx.Where("page_id = ? AND set_at = ? AND failure = ''", due.PageID, due.SetAt)
}

// PublishScheduled is PublishBy for the account that has set the time. Of several servers only
// one publishes the page, and the others get ErrNotScheduled. Code may have changed the page since
// p was read, which leaves the plan as it is. So p gets what is stored by now, and that goes online.
func (s *Store) PublishScheduled(ctx context.Context, p PageInterface, due Schedule) error {
	asStored := func(stored PageInterface) error {
		reflect.ValueOf(p).Elem().Set(reflect.ValueOf(stored).Elem())
		return nil
	}
	return s.publish(ctx, p, []Condition{asStored}, func(tx *gorm.DB) error {
		taken := due.same(tx).Delete(&Schedule{})
		if taken.Error == nil && taken.RowsAffected == 0 {
			return ErrNotScheduled
		}
		if taken.Error != nil {
			return taken.Error
		}
		if err := publishUnknown(ctx, tx, p); err != nil {
			return err
		}
		return settleReviews(tx, due.PageID, ReviewApproved, due.SetBy)
	})
}

// FailSchedule keeps the reason why the page could not go online, for its editors. It is false
// when there is no such schedule any more.
func (s *Store) FailSchedule(ctx context.Context, due Schedule, reason string) (bool, error) {
	var isThere bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		failed := due.same(tx.Model(&Schedule{})).Update("failure", reason)
		if isThere = failed.RowsAffected > 0; !isThere || failed.Error != nil {
			return failed.Error
		}
		return plan(tx, due.PageID, nil)
	})
	return isThere, err
}
