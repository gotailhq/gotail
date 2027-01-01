package page

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/seo"
	"gotail.org/internal/instead"
	"gotail.org/internal/refusal"
)

// SavePage stores p. The changes to a live page are kept as a draft, which GetDraft reads
// and Publish puts on the site.
func (s *Store) SavePage(ctx context.Context, p PageInterface, when ...Condition) error {
	base := p.GetBasePage()
	if err := hooks.Fire(ctx, hooks.HookBeforeSave, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}

	oldURL, urlOf := "", s.urls(ctx)
	renamed := false
	err := s.changePage(ctx, base.ID, when, func(tx *gorm.DB, existing *BasePage) (err error) {
		oldURL = urlOf(*existing)
		// Without its type p lacks the own fields of the page, and a draft may be all that has them.
		if _, err := NewPageInstance(existing.ContentType); err != nil {
			return err
		}
		base.takePlace(existing)
		if err := base.unschedule(tx); err != nil {
			return err
		}
		if existing.Live && !IsRoot(existing) {
			return saveDraft(ctx, tx, existing, p)
		}
		base.HasUnpublishedChanges = false
		renamed, err = s.writePage(ctx, tx, existing, p, map[string]any{"has_unpublished_changes": false})
		return err
	})
	if err != nil {
		return err
	}

	if renamed {
		s.siteChanged(ctx)
	}
	s.stampURL(ctx, base)
	s.fire(s.hookContext(ctx), hooks.HookAfterSave, p)
	if renamed {
		s.reportMove(ctx, p, oldURL)
	}
	return nil
}

// Publish makes p's content the live version of the page. It replaces any draft, and ends
// the links to previews. BeforeSave comes first when p has something that is not stored yet.
func (s *Store) Publish(ctx context.Context, p PageInterface) error { return s.PublishBy(ctx, p, 0) }

// publish calls settle in its transaction. If the draft is still there then, it has something that this program does not know.
func (s *Store) publish(ctx context.Context, p PageInterface, when []Condition, settle func(tx *gorm.DB) error) error {
	base := p.GetBasePage()
	before, err := readDrafted(s.db.WithContext(ctx), base.ID)
	if err != nil {
		return err
	}
	s.stampURL(ctx, &before.BasePage)
	if err := s.askAboutChanges(ctx, before, p); err != nil {
		return err
	}
	if err := validateBase(base); err != nil {
		return err
	}

	renamed, event := false, hooks.HookAfterPublish
	now := time.Now()
	first, since := &now, &now
	err = s.changePage(ctx, base.ID, when, func(tx *gorm.DB, existing *BasePage) (err error) {
		base.takePlace(existing)
		if existing.Live {
			event = hooks.HookAfterUpdate
		}
		first, since = cmp.Or(existing.FirstPublishedAt, first), existing.onlineSince(now)
		updates := map[string]any{
			"live":                    true,
			"has_unpublished_changes": false,
			"published_at":            since,
			"first_published_at":      first,
			"last_published_at":       now,
		}
		if renamed, err = s.writePage(ctx, tx, existing, p, updates); err != nil {
			return err
		}
		if err := settle(tx); err != nil {
			return err
		}
		if err := deleteDrafts(tx, base.ID); err != nil {
			return err
		}
		if err := deletePreviews(tx, base.ID); err != nil { // or an old link would show what comes next
			return err
		}
		return visitorsSee(tx, deleteSchedules(tx, base.ID).Error)
	})
	if err != nil {
		return err
	}

	base.Live = true
	base.HasUnpublishedChanges = false
	base.PublishedAt, base.FirstPublishedAt, base.LastPublishedAt = since, first, &now
	base.unscheduled = nil
	s.siteChanged(ctx)
	s.stampURL(ctx, base)
	s.fire(s.hookContext(ctx), event, p)
	if renamed {
		s.reportMove(ctx, p, before.URL())
	}
	return nil
}

// askAboutChanges fires BeforeSave when code has changed p since the page was stored. What is stored has been asked about already.
func (s *Store) askAboutChanges(ctx context.Context, before *drafted, p PageInterface) error {
	stored, err := before.draft(ctx, s.db.WithContext(ctx))
	if errors.Is(err, ErrUnknownType) {
		return nil
	}
	if err != nil {
		return err
	}
	was, errWas := contentOf(ctx, s.db, stored)
	is, errIs := contentOf(ctx, s.db, p)
	if err := errors.Join(errWas, errIs); err != nil || is.equal(was) {
		return err
	}
	return hooks.Fire(ctx, hooks.HookBeforeSave, p)
}

// Unpublish takes the page offline. A draft is what the page has then, in lists and in the search as well.
func (s *Store) Unpublish(ctx context.Context, p PageInterface) error {
	base := p.GetBasePage()
	err := s.changePage(ctx, base.ID, nil, func(tx *gorm.DB, existing *BasePage) error {
		base.takePlace(existing)
		if err := base.unschedule(tx); err != nil {
			return err
		}
		return visitorsSee(tx, s.takeOffline(ctx, tx, existing))
	})
	if err != nil {
		return err
	}
	base.Live, base.PublishedAt = false, nil
	base.HasUnpublishedChanges = false
	s.siteChanged(ctx)
	s.stampURL(ctx, base)
	s.fire(s.hookContext(ctx), hooks.HookAfterUnpublish, p)
	return nil
}

func (s *Store) takeOffline(ctx context.Context, tx *gorm.DB, existing *BasePage) error {
	offline := func() map[string]any {
		return map[string]any{"live": false, "published_at": nil, "has_unpublished_changes": false}
	}
	if existing.HasUnpublishedChanges {
		draft, err := draftOf(ctx, tx, existing.ID)
		if err != nil && !errors.Is(err, ErrUnknownType) {
			return err
		}
		// Another slug waits for the next save, or visitors would lose the pages below at this moment. So does a draft that the database
		// refuses, such as one with a number that another page has by now: the page has to go offline all the same.
		if err == nil && draft.GetBasePage().Slug == existing.Slug && tx.Transaction(func(tx *gorm.DB) error {
			_, err := s.writePage(ctx, tx, existing, draft, offline())
			return err
		}) == nil {
			return nil
		}
	}
	return instead.Own(tx).Model(existing).UpdateColumns(offline()).Error
}

// writePage writes p's content over the stored page existing, with the columns in updates.
// Its draft only stays when another version of the type has more in it. A changed slug
// rewrites the paths of the whole subtree, except on the root, whose path is fixed.
func (s *Store) writePage(ctx context.Context, tx *gorm.DB, existing *BasePage, p PageInterface, updates map[string]any) (renamed bool, err error) {
	base := p.GetBasePage()
	if !IsRoot(existing) && existing.Slug != base.Slug {
		path := parentPathOf(existing.Path).ChildPath(base.Slug)
		if err := checkPathFree(tx, path, existing.ID); err != nil {
			return false, err
		}
		if err := rewriteSubtreePaths(tx, existing.Path, path, 0); err != nil {
			return false, err
		}
		base.Path, renamed = path, true
	}
	// A map, because Updates skips the zero values of a struct.
	updates["title"] = base.Title
	updates["slug"] = base.Slug
	for column, value := range seoColumns(base.SEOFields) {
		updates[column] = value
	}
	if err := rowsOfPages(tx).Where("id = ?", base.ID).Updates(updates).Error; err != nil {
		return false, err
	}
	if err := saveExtras(ctx, tx, p, false); err != nil {
		return false, err
	}
	now, err := contentOf(ctx, tx, p)
	if err != nil {
		return false, err
	}
	_, err = now.storeBeside(tx, base.ID, now)
	return renamed, err
}

func validateBase(base *BasePage) error {
	if strings.TrimSpace(base.Title) == "" {
		return refusal.On("title", "A title is required.")
	}
	return ValidateSlug(base.Slug)
}

// takePlace gives p the place in the tree that is stored now, and says whether it is online. That may have changed since p
// was read.
func (p *BasePage) takePlace(stored *BasePage) {
	p.Path, p.Depth, p.ParentID, p.NumChild, p.SortOrder = stored.Path, stored.Depth, stored.ParentID, stored.NumChild, stored.SortOrder
	p.Live, p.PublishedAt, p.FirstPublishedAt, p.LastPublishedAt = stored.Live, stored.PublishedAt, stored.FirstPublishedAt, stored.LastPublishedAt
}

// seoColumns must list every SEO field: writePage writes only these.
func seoColumns(s seo.SEOFields) map[string]any {
	return map[string]any{
		"meta_title":       s.MetaTitle,
		"meta_description": s.MetaDescription,
		"og_title":         s.OGTitle,
		"og_description":   s.OGDescription,
		"og_image_id":      s.OGImageID,
		"canonical_url":    s.CanonicalURL,
		"no_index":         s.NoIndex,
	}
}

// urls gives the addresses that pages have before a change. It is called before the transaction, which may have the only connection.
func (s *Store) urls(ctx context.Context) func(stored BasePage) string {
	sites, err := s.siteTable(ctx)
	return func(stored BasePage) string {
		if err == nil {
			stored.urlBase = sites.urlBaseOf(stored.Path)
		}
		return stored.URL()
	}
}

// reportMove runs the after_move hooks when p's URL is no longer oldURL.
func (s *Store) reportMove(ctx context.Context, p PageInterface, oldURL string) {
	if newURL := p.GetBasePage().URL(); newURL != oldURL {
		s.fire(s.hookContext(ctx), hooks.HookAfterMove, p, oldURL, newURL)
	}
}
