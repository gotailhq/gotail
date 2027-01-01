package page

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/internal/instead"
	"gotail.org/internal/refusal"
)

const (
	ReviewWaiting   = "waiting"
	ReviewApproved  = "approved"
	ReviewRejected  = "rejected"  // sent back to its author
	ReviewWithdrawn = "withdrawn" // or settled by a later one
)

// Review is one request to look at a page before it goes online. A page has one open
// request at most: a waiting one, or one that was sent back. To ask for one, create it:
//
//	db.Create(&page.Review{PageID: story.ID, SubmittedBy: ada.ID, Note: "Please check the numbers."})
//
// A change of its status decides it, with the checks and the signals of the admin. Approved, the page goes online:
//
//	review.Status, review.DecidedBy = page.ReviewApproved, ben.ID
//	db.Save(&review)
//
// Somebody who is signed in to the admin does it, when the context of db is that of their request and no account is named.
type Review struct {
	ID          uint      `gorm:"primaryKey"`
	PageID      uint      `gorm:"not null;index;uniqueIndex:idx_gotail_page_reviews_waiting,where:status = 'waiting'"`
	Status      string    `gorm:"not null;index"`
	SubmittedBy uint      `gorm:"not null"` // an account
	SubmittedAt time.Time `gorm:"not null"`
	Note        string    `gorm:"type:text"`
	DecidedBy   uint
	DecidedAt   *time.Time
	Comment     string `gorm:"type:text"`

	Hook reviewHook `gorm:"-" json:"-"` // lets GoTail do what GORM is asked for
}

func (Review) TableName() string { return "gotail_page_reviews" }

func (r Review) event() hooks.Review {
	return hooks.Review{SubmittedBy: r.SubmittedBy, Note: r.Note, DecidedBy: r.DecidedBy, Comment: r.Comment}
}

var errNotWaiting = refusal.New("This page is not waiting for a review any more.")

func reviewsOf(tx *gorm.DB, page uint, status string) *gorm.DB {
	return instead.Own(tx).Model(&Review{}).Where("page_id = ? AND status = ?", page, status)
}

// reviewHook does for a review what Path does for a page, see internal/instead.
type reviewHook struct{}

func (reviewHook) CreateClauses(*schema.Field) []clause.Interface { return reviewRows.Creates() }
func (reviewHook) UpdateClauses(*schema.Field) []clause.Interface { return reviewRows.Updates() }

var reviewRows = instead.Rows[*Review]{In: alone, Add: addReview, Change: changeReview}

// storeIn is for what a statement about a review does with its page.
func storeIn(tx *gorm.DB, end *instead.End) *Store {
	usePlain(tx)
	s := NewStore(tx)
	s.end, s.hasTurn = end, true
	if own := defaultStore.Load(); own != nil && own.isPlain {
		s.isPlain, s.hasTrash = true, true
	}
	return s
}

// account is the one that a statement names, or else the one that is signed in.
func account(ctx context.Context, named uint) uint {
	if session := auth.SessionFrom(ctx); named == 0 && session != nil {
		return session.UserID
	}
	return named
}

func addReview(tx *gorm.DB, end *instead.End, r *Review) error {
	ctx, s := tx.Statement.Context, storeIn(tx, end)
	by := account(ctx, r.SubmittedBy)
	if r.Status != "" && r.Status != ReviewWaiting {
		return refusal.New("A new review is waiting. Somebody else decides it.")
	}
	if by == 0 {
		return refusal.New("SubmittedBy has to say which account asks for the review.")
	}
	p, err := s.GetDraft(ctx, r.PageID)
	if err != nil {
		return err
	}
	if err := s.Submit(ctx, p, by, r.Note); err != nil {
		return err
	}
	var stored Review
	err = reviewsOf(tx, r.PageID, ReviewWaiting).Take(&stored).Error
	*r = stored
	return err
}

func changeReview(tx *gorm.DB, end *instead.End, r, before *Review) error {
	ctx, s := tx.Statement.Context, storeIn(tx, end)
	if r.PageID != before.PageID || r.SubmittedBy != before.SubmittedBy {
		return refusal.New("A review stays with its page, and with the account that has asked for it.")
	}
	if r.Status == before.Status { // only what somebody has written
		return tx.Model(r).Select("note", "comment").Updates(r).Error
	}
	if before.Status != ReviewWaiting {
		return errNotWaiting
	}
	by := account(ctx, r.DecidedBy)
	if by == 0 && r.Status == ReviewWithdrawn {
		by = r.SubmittedBy
	}
	if by == 0 {
		return refusal.New("DecidedBy has to say which account decides.")
	}
	p, err := s.GetDraft(ctx, r.PageID)
	if err != nil {
		return err
	}
	switch r.Status {
	case ReviewApproved:
		err = s.approve(ctx, p, by, strings.TrimSpace(r.Comment), nil)
	case ReviewRejected:
		err = s.SendBack(ctx, p, by, r.Comment)
	case ReviewWithdrawn:
		err = s.Withdraw(ctx, p, by)
	default:
		err = refusal.New("A review can be approved, rejected or withdrawn, and not “%s”.", r.Status)
	}
	if err != nil {
		return err
	}
	return tx.Take(r).Error
}

// report runs the signals of a review: now, or at the end of the statement of GORM that it is a part of.
func (s *Store) report(ctx context.Context, hook hooks.HookType, p PageInterface, review Review) error {
	if s.end != nil {
		s.fire(s.hookContext(ctx), hook, p, review.event())
		return nil
	}
	return hooks.Fire(s.hookContext(ctx), hook, p, review.event())
}

// Submit asks for a review of the page's draft, for the account by.
func (s *Store) Submit(ctx context.Context, p PageInterface, by uint, note string, when ...Condition) error {
	review := Review{PageID: p.GetBasePage().ID, Status: ReviewWaiting, SubmittedBy: by, SubmittedAt: time.Now().UTC(), Note: strings.TrimSpace(note)}
	err := s.changePage(ctx, review.PageID, when, func(tx *gorm.DB, stored *BasePage) error {
		if stored.Live && !stored.HasUnpublishedChanges {
			return refusal.New("There is nothing to review: visitors see this version already.")
		}
		var waiting int64
		if err := reviewsOf(tx, review.PageID, ReviewWaiting).Count(&waiting).Error; err != nil {
			return err
		}
		if waiting > 0 {
			return refusal.New("This page is waiting for a review already.")
		}
		if err := reviewsOf(tx, review.PageID, ReviewRejected).Update("status", ReviewWithdrawn).Error; err != nil {
			return err
		}
		return instead.Own(tx).Create(&review).Error
	})
	if err != nil {
		return err
	}
	return s.report(ctx, hooks.HookAfterSubmit, p, review)
}

// Withdraw takes the page out of the review again.
func (s *Store) Withdraw(ctx context.Context, p PageInterface, by uint) error {
	base := p.GetBasePage()
	return s.changePage(ctx, base.ID, nil, func(tx *gorm.DB, _ *BasePage) error {
		var found []Review
		if err := reviewsOf(tx, base.ID, ReviewWaiting).Limit(1).Find(&found).Error; err != nil {
			return err
		}
		if len(found) == 0 {
			return errNotWaiting
		}
		if found[0].SubmittedBy != by {
			return refusal.New("Only the account that asked for the review can withdraw it.")
		}
		_, err := decideReview(tx, base.ID, ReviewWithdrawn, by, "")
		return err
	})
}

// SendBack returns a waiting page to its author, with what has to change.
func (s *Store) SendBack(ctx context.Context, p PageInterface, by uint, comment string, when ...Condition) error {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return refusal.On("comment", "Say what has to change.")
	}
	review, err := s.decide(ctx, p, ReviewRejected, by, comment, when)
	if err != nil {
		return err
	}
	return s.report(ctx, hooks.HookAfterSendBack, p, *review)
}

func (s *Store) decide(ctx context.Context, p PageInterface, status string, by uint, comment string, when []Condition) (review *Review, err error) {
	base := p.GetBasePage()
	err = s.changePage(ctx, base.ID, when, func(tx *gorm.DB, _ *BasePage) error {
		if review, err = decideReview(tx, base.ID, status, by, comment); err != nil || status != ReviewRejected {
			return err
		}
		return base.unschedule(tx)
	})
	return review, err
}

// Of two decisions at once the second one is refused.
func decideReview(tx *gorm.DB, page uint, status string, by uint, comment string) (*Review, error) {
	var found []Review
	if err := reviewsOf(tx, page, ReviewWaiting).Limit(1).Find(&found).Error; err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errNotWaiting
	}
	review, now := &found[0], time.Now().UTC()
	review.Status, review.DecidedBy, review.DecidedAt, review.Comment = status, by, &now, comment
	done := instead.Own(tx).Model(review).Where("status = ?", ReviewWaiting).Select("status", "decided_by", "decided_at", "comment").Updates(review)
	if done.Error == nil && done.RowsAffected == 0 {
		return nil, errNotWaiting
	}
	return review, done.Error
}

// Approve publishes a waiting page. Nobody approves what they submitted themselves.
func (s *Store) Approve(ctx context.Context, p PageInterface, by uint, when ...Condition) error {
	return s.approve(ctx, p, by, "", when)
}

func (s *Store) approve(ctx context.Context, p PageInterface, by uint, comment string, when []Condition) error {
	var review *Review
	err := s.publish(ctx, p, when, func(tx *gorm.DB) (err error) {
		if review, err = decideReview(tx, p.GetBasePage().ID, ReviewApproved, by, comment); err != nil {
			return err
		}
		if review.SubmittedBy == by {
			return refusal.New("Somebody else has to approve a page that you submitted.")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.report(ctx, hooks.HookAfterApprove, p, *review)
}

// PublishBy is Publish for the account by. It approves an open request of somebody else, and withdraws its own.
func (s *Store) PublishBy(ctx context.Context, p PageInterface, by uint, when ...Condition) error {
	return s.publish(ctx, p, when, func(tx *gorm.DB) error { return settleReviews(tx, p.GetBasePage().ID, ReviewApproved, by) })
}

// settleReviews ends what is open: a waiting request with status, and one that was sent back.
func settleReviews(tx *gorm.DB, page uint, status string, by uint) error {
	review, err := decideReview(tx, page, status, by, "")
	if err == nil && review.SubmittedBy == by {
		err = instead.Own(tx).Model(review).Update("status", ReviewWithdrawn).Error
	}
	if err != nil && !errors.Is(err, errNotWaiting) {
		return err
	}
	return reviewsOf(tx, page, ReviewRejected).Update("status", ReviewWithdrawn).Error
}

// OpenReviews returns the open requests by page.
func (s *Store) OpenReviews(ctx context.Context, pages []uint) (map[uint]Review, error) {
	open := map[uint]Review{}
	for ids := range slices.Chunk(pages, 1000) { // a statement holds a limited number of values
		var found []Review
		if err := s.db.WithContext(ctx).Where("page_id IN ? AND status IN ?", ids, []string{ReviewWaiting, ReviewRejected}).Find(&found).Error; err != nil {
			return nil, err
		}
		for _, review := range found {
			open[review.PageID] = review
		}
	}
	return open, nil
}

// PageReviews returns every request about a page, the newest first.
func (s *Store) PageReviews(ctx context.Context, page uint) (found []Review, err error) {
	return found, s.db.WithContext(ctx).Where("page_id = ?", page).Order("id DESC").Find(&found).Error
}

// ReviewsFor returns what waits for a decision of the account, which is not its own, and
// what was sent back to it. A page that is going to go online at a set time needs nobody. The
// oldest come first, 50 of each at most.
func (s *Store) ReviewsFor(ctx context.Context, account uint) (waiting, sentBack []Review, err error) {
	planned := s.db.Model(&Schedule{}).Select("page_id").Where("failure = ''")
	db := notDeleted(s.db.WithContext(ctx)).Where("page_id NOT IN (?)", planned).Limit(50).Session(&gorm.Session{})
	if err = db.Where("status = ? AND submitted_by <> ?", ReviewWaiting, account).Order("submitted_at, id").Find(&waiting).Error; err != nil {
		return nil, nil, err
	}
	err = db.Where("status = ? AND submitted_by = ?", ReviewRejected, account).Order("decided_at, id").Find(&sentBack).Error
	return waiting, sentBack, err
}
