package page

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/slugs"
)

// add creates p below its ParentID, or below the front page, and puts it online if PublishedAt says so.
func (s *Store) add(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	at := base.PublishedAt
	if s.inRevision {
		at, base.Live = nil, false
	}
	if base.Live && at == nil {
		return errSetPublishedAt
	}
	if base.Slug == "" {
		base.Slug = slugFor(base.Title)
	}
	return s.inOne(ctx, func(s *Store) error {
		parent, err := s.above(ctx, base.ParentID)
		if err != nil {
			return err
		}
		if err := s.create(ctx, parent, p); err != nil {
			return err
		}
		if at != nil {
			if err := s.appear(ctx, p, at); err != nil || base.Live {
				return err
			}
		}
		return s.saved(ctx, p)
	})
}

var errSetPublishedAt = errors.New("page: Live only tells whether visitors see a page: PublishedAt puts it online, and takes it offline when it is nil")

func slugFor(title string) string {
	slug := slugs.OfTitle(title)
	return slug[:min(len(slug), maxSlugLength)]
}

// above is the page that a new one goes below: parent, or the front page of the default site.
func (s *Store) above(ctx context.Context, parent uint) (*BasePage, error) {
	if parent == 0 {
		site, err := s.FindDefaultSite(ctx)
		if err != nil {
			return nil, fmt.Errorf("page: looking for the front page: %w", err)
		}
		parent = site.RootPageID
	}
	above, err := s.GetPage(ctx, parent)
	if errors.Is(err, ErrNotFound) {
		err = fmt.Errorf("page: there is no page %d to go below: %w", parent, err)
	}
	return above, err
}

// save stores p as somebody has read it and changed it. What visitors see changes at once if it is online, and a draft that an editor is
// working on gets the same changes.
func (s *Store) save(ctx context.Context, p PageInterface) error {
	if s.inRevision {
		return s.SavePage(ctx, p)
	}
	if err := s.ask(ctx, p); err != nil {
		return err
	}
	return s.store(ctx, p)
}

// ask lets the project look at p before it is stored, and refuses what no page may have.
func (s *Store) ask(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, p); err != nil {
		return err
	}
	if base.Slug == "" {
		base.Slug = slugFor(base.Title)
	}
	return validateBase(base)
}

func (s *Store) store(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	return s.inOne(ctx, func(s *Store) error {
		existing, err := readPage(s.db, base.ID)
		if err != nil {
			return err
		}
		if err := base.checkLive(existing); err != nil {
			return err
		}
		read, oldURL := *base, s.urlOf(ctx, base.ID)
		renamed, err := s.saveContent(ctx, existing, p)
		if err != nil {
			return err
		}
		if renamed {
			s.siteChanged(ctx)
			s.stampURL(ctx, base)
			s.reportMove(ctx, p, oldURL)
		}
		if err := s.follow(ctx, p, &read); err != nil {
			return err
		}
		at := read.PublishedAt
		switch {
		case !read.wantsOther(existing):
			return s.saved(ctx, p)
		case at == nil:
			return s.vanish(ctx, p)
		case isToCome(*at, time.Now()):
			if err := s.appear(ctx, p, at); err != nil {
				return err
			}
			return s.saved(ctx, p)
		}
		return s.appear(ctx, p, at)
	})
}

// wantsOther reports whether code has changed since when the page is online. read is the page as code has it, and its Live says
// what it was when code has read it: an editor may have put it online or taken it offline since, and that stays.
func (read *BasePage) wantsOther(stored *BasePage) bool {
	at, was := read.PublishedAt, stored.PublishedAt
	switch isPast := at != nil && !at.After(time.Now()); {
	case read.Live && isPast && !stored.Live, !read.Live && at == nil && stored.Live:
		return false
	case at == nil || was == nil:
		return at != was
	}
	return !sameTime(at, was)
}

func sameTime(a, b *time.Time) bool {
	return a == b || a != nil && b != nil && a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond)) // PostgreSQL keeps no more
}

// checkLive refuses a Live that somebody has set by hand, which would do nothing.
func (read *BasePage) checkLive(stored *BasePage) error {
	isOn := read.Live && read.PublishedAt == nil && !stored.Live
	isOff := !read.Live && stored.Live && read.LastPublishedAt != nil && sameTime(read.LastPublishedAt, stored.LastPublishedAt) && sameTime(read.PublishedAt, stored.PublishedAt)
	if isOn || isOff {
		return errSetPublishedAt
	}
	return nil
}

// saveContent writes what is in p over the stored page.
func (s *Store) saveContent(ctx context.Context, existing *BasePage, p PageInterface) (renamed bool, err error) {
	base := p.GetBasePage()
	stored, err := MaterializePage(ctx, s.db, existing)
	if err != nil {
		return false, err
	}
	was, errWas := contentOf(ctx, s.db, stored)
	is, errIs := contentOf(ctx, s.db, p)
	if err := errors.Join(errWas, errIs); err != nil {
		return false, err
	}
	base.takePlace(existing)
	var draft PageInterface // of an editor
	if existing.Live && existing.HasUnpublishedChanges {
		if draft, err = draftOf(ctx, s.db, existing); err != nil {
			return false, err
		}
		theirs, err := contentOf(ctx, s.db, draft)
		if err != nil {
			return false, err
		}
		if err := theirs.with(was, is).apply(ctx, s.db, draft); err != nil {
			return false, err
		}
	}
	if renamed, err = s.writePage(ctx, s.db, existing, p, map[string]any{"has_unpublished_changes": false}); err != nil {
		return false, err
	}
	base.HasUnpublishedChanges = false
	if draft != nil {
		now := *existing
		now.Title, now.Slug, now.Path, now.SEOFields = base.Title, base.Slug, base.Path, base.SEOFields
		if err := saveDraft(ctx, s.db, &now, draft); err != nil {
			return false, err
		}
		if base.HasUnpublishedChanges = draft.GetBasePage().HasUnpublishedChanges; !base.HasUnpublishedChanges { // it is online now
			return renamed, errors.Join(settleReviews(s.db, base.ID, ReviewApproved, 0), deletePreviews(s.db, base.ID), deleteSchedules(s.db, base.ID).Error)
		}
	}
	return renamed, nil
}

// with is c with what has changed between was and is.
func (c pageContent) with(was, is pageContent) pageContent {
	if was.Title != is.Title {
		c.Title = is.Title
	}
	if was.Slug != is.Slug {
		c.Slug = is.Slug
	}
	if !reflect.DeepEqual(was.SEO, is.SEO) {
		c.SEO = is.SEO
	}
	for name, value := range is.Fields {
		if !value.Equal(was.Fields[name]) {
			c.Fields[name] = value
		}
	}
	return c
}

// follow moves p below the ParentID that code has given it. The path in read says where the page was when code has read it: if somebody
// has moved it since, it does not go back.
func (s *Store) follow(ctx context.Context, p PageInterface, read *BasePage) error {
	base := p.GetBasePage()
	if read.ParentID == 0 || read.ParentID == base.ParentID {
		return nil
	}
	above, err := s.above(ctx, read.ParentID)
	if err != nil || read.Path != "" && above.Path == parentPathOf(read.Path) {
		return err
	}
	return s.MovePage(ctx, base, above)
}

// saved is the end of a change that leaves the page as visible as it was. A plan stays as well.
func (s *Store) saved(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	s.stampURL(ctx, base)
	if !base.Live {
		s.fire(s.hookContext(ctx), hooks.HookAfterSave, p)
		return nil
	}
	return s.show(ctx, p, map[string]any{}, hooks.HookAfterUpdate)
}

// appear puts p online, at once or at a time that is still to come.
func (s *Store) appear(ctx context.Context, p PageInterface, at *time.Time) error {
	base, event := p.GetBasePage(), hooks.HookAfterUpdate
	if isToCome(*at, time.Now()) {
		if base.Live {
			if err := s.vanish(ctx, p); err != nil {
				return err
			}
		}
		// Without the first date, or the page would get that one again.
		if err := s.db.Model(&BasePage{}).Where("id = ?", base.ID).UpdateColumn("first_published_at", nil).Error; err != nil {
			return err
		}
		base.FirstPublishedAt = nil
		return s.SchedulePublish(ctx, p, *at, 0)
	}
	at = new(at.Local()) // see plan
	if !base.Live {
		event = hooks.HookAfterPublish
		if err := settleReviews(s.db, base.ID, ReviewApproved, 0); err != nil {
			return err
		}
		if err := errors.Join(deletePreviews(s.db, base.ID), deleteSchedules(s.db, base.ID).Error); err != nil {
			return err
		}
	}
	base.Live, base.PublishedAt, base.FirstPublishedAt = true, at, at
	return s.show(ctx, p, map[string]any{"live": true, "published_at": at, "first_published_at": at}, event)
}

func (s *Store) show(ctx context.Context, p PageInterface, columns map[string]any, event hooks.HookType) error {
	base, now := p.GetBasePage(), time.Now()
	columns["last_published_at"], base.LastPublishedAt = now, &now
	err := s.db.Model(&BasePage{}).Where("id = ?", base.ID).UpdateColumns(columns).Error
	if err := visitorsSee(s.db, err); err != nil {
		return err
	}
	s.siteChanged(ctx)
	s.stampURL(ctx, base)
	s.fire(s.hookContext(ctx), event, p)
	return nil
}

// vanish takes p offline, or cancels when it was to go online.
func (s *Store) vanish(ctx context.Context, p PageInterface) error {
	if p.GetBasePage().Live {
		return s.Unpublish(ctx, p)
	}
	if err := s.CancelSchedule(ctx, p); err != nil && !errors.Is(err, ErrNotScheduled) {
		return err
	}
	return s.saved(ctx, p)
}

var errUnscoped = errors.New("page: Unscoped does not work for pages: Delete puts them into the trash bin")

// BeforeDelete refuses what GORM would do to the row alone, also in a program that has no gotail.New, see typeReader.refuse.
func (p *BasePage) BeforeDelete(tx *gorm.DB) error {
	if tx.Statement.Unscoped {
		return errUnscoped
	}
	return nil
}
