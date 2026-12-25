package page

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/internal/refusal"
)

// DiscardDraft drops the unpublished changes of a page that is online, for the account by. p
// gets the content that visitors see. An open request for a review is withdrawn, and the links
// to previews end.
func (s *Store) DiscardDraft(ctx context.Context, p PageInterface, by uint, when ...Condition) error {
	base := p.GetBasePage()
	err := s.changePage(ctx, base.ID, when, func(tx *gorm.DB, stored *BasePage) error {
		if !stored.Live {
			return refusal.New("This page is not published, so there is no version that it could go back to.")
		}
		if !stored.HasUnpublishedChanges {
			return refusal.New("There is nothing to discard: visitors see this version already.")
		}
		live, err := MaterializePage(ctx, tx, stored)
		if err != nil {
			return err
		}
		if err := deleteDrafts(tx, base.ID); err != nil {
			return err
		}
		if err := tx.Model(stored).UpdateColumn("has_unpublished_changes", false).Error; err != nil {
			return err
		}
		if _, err := decideReview(tx, base.ID, ReviewWithdrawn, by, ""); err != nil && !errors.Is(err, errNotWaiting) {
			return err
		}
		if err := reviewsOf(tx, base.ID, ReviewRejected).Update("status", ReviewWithdrawn).Error; err != nil {
			return err
		}
		if err := deletePreviews(tx, base.ID); err != nil {
			return err
		}
		content, err := contentOf(ctx, tx, live)
		if err != nil {
			return err
		}
		*base = *stored
		return content.apply(ctx, tx, p)
	})
	if err != nil {
		return err
	}
	s.stampURL(ctx, base)
	hooks.Fire(s.hookContext(ctx), hooks.HookAfterSave, p)
	return nil
}
