package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
)

func TestReviewOfAPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	hooks.Reset()
	defer hooks.Reset()
	var heard []string
	hear := func(what string) func(context.Context, *SectionPage, hooks.Review) error {
		return func(_ context.Context, p *SectionPage, r hooks.Review) error {
			heard = append(heard, fmt.Sprintf("%s %s %d %q %d %q", what, p.Title, r.SubmittedBy, r.Note, r.DecidedBy, r.Comment))
			return nil
		}
	}
	hooks.AfterSubmit(hear("submitted"))
	hooks.AfterApprove(hear("approved"))
	hooks.AfterSendBack(hear("sent back"))
	const author, reviewer, other = 3, 4, 5
	p := mustCreate(t, s, root, "news")
	refused := func(err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want a refusal with %q", err, want)
		}
	}
	accepted := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	state := func() string {
		t.Helper()
		open, err := s.OpenReviews(ctx, []uint{p.ID, root.ID})
		accepted(err)
		stored, err := s.GetPage(ctx, p.ID)
		accepted(err)
		return fmt.Sprintf("%s, live %v", open[p.ID].Status, stored.Live)
	}

	refused(s.Approve(ctx, p, reviewer), "not waiting")
	refused(s.SendBack(ctx, p, reviewer, "No"), "not waiting")
	refused(s.Withdraw(ctx, p, author), "not waiting")
	accepted(s.Submit(ctx, p, author, " Please look "))
	refused(s.Withdraw(ctx, p, other), "asked for the review")
	if got := state(); got != "waiting, live false" {
		t.Errorf("another account's withdrawal changed the request: %s", got)
	}
	refused(s.Submit(ctx, p, other, ""), "waiting for a review already")
	refused(s.Approve(ctx, p, author), "Somebody else has to approve")
	if got := state(); got != "waiting, live false" {
		t.Errorf("after a refused approval: %s", got)
	}
	refused(s.SendBack(ctx, p, reviewer, "  "), "Say what has to change")
	accepted(s.SendBack(ctx, p, reviewer, "A source, please"))
	if got := state(); got != "rejected, live false" {
		t.Errorf("after it was sent back: %s", got)
	}
	for account, want := range map[uint]string{author: "0 waiting, 1 sent back", reviewer: "0 waiting, 0 sent back"} {
		waiting, back, err := s.ReviewsFor(ctx, account)
		accepted(err)
		if got := fmt.Sprintf("%d waiting, %d sent back", len(waiting), len(back)); got != want {
			t.Errorf("account %d has %s, want %s", account, got, want)
		}
	}
	accepted(s.Submit(ctx, p, author, "With a source"))
	if waiting, back, err := s.ReviewsFor(ctx, author); err != nil || len(waiting)+len(back) != 0 {
		t.Errorf("the author has %d to decide and %d sent back (error %v), want none", len(waiting), len(back), err)
	}
	accepted(s.Approve(ctx, p, reviewer))
	if got := state(); got != ", live true" {
		t.Errorf("after the approval: %s", got)
	}
	refused(s.Submit(ctx, p, author, ""), "nothing to review")

	p.Title = "News two"
	accepted(s.SavePage(ctx, p))
	accepted(s.Submit(ctx, p, author, ""))
	accepted(s.Withdraw(ctx, p, author))
	accepted(s.Submit(ctx, p, author, ""))
	accepted(s.Publish(ctx, p)) // by code
	if got := state(); got != ", live true" {
		t.Errorf("publishing leaves the request open: %s", got)
	}

	reviews, err := s.PageReviews(ctx, p.ID)
	accepted(err)
	var history []string
	for _, r := range reviews {
		history = append(history, fmt.Sprintf("%s by %d", r.Status, r.DecidedBy))
	}
	if got, want := strings.Join(history, ", "), "approved by 0, withdrawn by 3, approved by 4, withdrawn by 4"; got != want {
		t.Errorf("history: %s, want %s", got, want)
	}
	want := []string{
		`submitted news 3 "Please look" 0 ""`,
		`sent back news 3 "Please look" 4 "A source, please"`,
		`submitted news 3 "With a source" 0 ""`,
		`approved news 3 "With a source" 4 ""`,
		`submitted News two 3 "" 0 ""`,
		`submitted News two 3 "" 0 ""`,
	}
	if got := strings.Join(heard, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("the hooks heard\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}

	accepted(s.Submit(ctx, mustCreate(t, s, p.GetBasePage(), "child"), author, ""))
	accepted(s.DeletePage(ctx, p.GetBasePage(), true))
	if waiting, sentBack, err := s.ReviewsFor(ctx, 4); err != nil || len(waiting)+len(sentBack) != 0 {
		t.Errorf("deleted pages still wait for a review: %v, %v, %v", waiting, sentBack, err)
	}
}

func TestOnlyOneDecisionCounts(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	for i := range 10 {
		p := mustCreate(t, s, root, fmt.Sprint("page-", i))
		if err := s.Submit(ctx, p, 1, ""); err != nil {
			t.Fatal(err)
		}
		results := make([]error, 2)
		var both sync.WaitGroup
		both.Go(func() { results[0] = s.Approve(ctx, section(t, s.GetDraft, p.ID), 2) })
		both.Go(func() { results[1] = s.SendBack(ctx, section(t, s.GetDraft, p.ID), 3, "No") })
		both.Wait()
		stored, err := s.GetPage(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (results[0] == nil) == (results[1] == nil) || stored.Live != (results[0] == nil) {
			t.Fatalf("approve: %v, send back: %v, live %v", results[0], results[1], stored.Live)
		}
	}
}

func TestAChangeSeesWhatIsStoredByThen(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	const author, reviewer = 3, 4
	for _, live := range []bool{false, true} {
		p := mustCreate(t, s, root, fmt.Sprint("news-", live))
		if live {
			if err := s.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		read := *p
		asRead := func(stored page.PageInterface) error {
			if title := stored.GetBasePage().Title; title != read.Title {
				return fmt.Errorf("it is %s by now", title)
			}
			return nil
		}
		if err := s.SavePage(ctx, p, asRead); err != nil {
			t.Fatalf("nothing has changed: %v", err)
		}
		p.Title = "Second"
		if err := s.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
		refused := func(what string, err error) {
			t.Helper()
			if err == nil || err.Error() != "it is Second by now" {
				t.Errorf("live %v, %s: %v", live, what, err)
			}
		}
		refused("submit", s.Submit(ctx, &read, author, "", asRead))
		if err := s.Submit(ctx, p, author, ""); err != nil {
			t.Fatal(err)
		}
		refused("save", s.SavePage(ctx, &read, asRead))
		refused("publish", s.PublishBy(ctx, &read, reviewer, asRead))
		refused("approve", s.Approve(ctx, &read, reviewer, asRead))
		refused("send back", s.SendBack(ctx, &read, reviewer, "No", asRead))
		stored, err := s.GetDraft(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		open, err := s.OpenReviews(ctx, []uint{p.ID})
		if base := stored.GetBasePage(); err != nil || base.Title != "Second" || base.Live != live || open[p.ID].Status != page.ReviewWaiting {
			t.Errorf("a refused change has done something: %+v, %+v, %v", base, open, err)
		}
	}
}

func TestReviewsOfVeryManyPages(t *testing.T) {
	s, root := newTestStore(t)
	ids := make([]uint, 40_000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	p := mustCreate(t, s, root, "news")
	if err := s.Submit(context.Background(), p, 3, ""); err != nil {
		t.Fatal(err)
	}
	if open, err := s.OpenReviews(context.Background(), ids); err != nil || len(open) != 1 {
		t.Errorf("%d open reviews, %v", len(open), err)
	}
}

func TestReviewsWithGORM(t *testing.T) {
	e := newPlain(t)
	defer hooks.Reset()
	const author, reviewer = 3, 4
	var heard []string
	hear := func(what string) func(context.Context, *article, hooks.Review) error {
		return func(_ context.Context, p *article, r hooks.Review) error {
			heard = append(heard, fmt.Sprintf("%s %s, %d %q, %d %q", what, p.Title, r.SubmittedBy, r.Note, r.DecidedBy, r.Comment))
			return nil
		}
	}
	hooks.AfterSubmit(hear("submitted"))
	hooks.AfterApprove(hear("approved"))
	hooks.AfterSendBack(hear("sent back"))
	expect := func(want ...string) {
		t.Helper()
		if !slices.Equal(heard, want) {
			t.Errorf("the signals are %q, want %q", heard, want)
		}
		heard = nil
	}

	story, live := newArticle("Story", nil), newArticle("Live", new(time.Now()))
	e.must(e.db.Create(&[]*article{story, live}))
	e.refuses(e.db.Create(&page.Review{PageID: story.ID}), "SubmittedBy has to say")
	e.refuses(e.db.Create(&page.Review{PageID: 999, SubmittedBy: author}), "not found")
	e.refuses(e.db.Create(&page.Review{PageID: live.ID, SubmittedBy: author}), "There is nothing to review")
	e.refuses(e.db.Create(&page.Review{PageID: story.ID, SubmittedBy: author, Status: page.ReviewApproved}), "A new review is waiting")

	review := page.Review{PageID: story.ID, SubmittedBy: author, Note: " The numbers, please "}
	e.must(e.db.Create(&review))
	if review.ID == 0 || review.Status != page.ReviewWaiting || review.SubmittedAt.IsZero() || review.Note != "The numbers, please" {
		t.Errorf("the new review is %+v", review)
	}
	expect(`submitted Story, 3 "The numbers, please", 0 ""`)
	e.refuses(e.db.Create(&page.Review{PageID: story.ID, SubmittedBy: reviewer}), "waiting for a review already")

	decide := func(status string, by uint, comment string) *gorm.DB {
		r := review
		r.Status, r.DecidedBy, r.Comment = status, by, comment
		return e.db.Save(&r)
	}
	e.refuses(decide(page.ReviewApproved, 0, ""), "DecidedBy has to say")
	e.refuses(decide(page.ReviewApproved, author, ""), "Somebody else has to approve")
	e.refuses(decide(page.ReviewRejected, reviewer, " "), "Say what has to change.")
	e.refuses(decide("fine", reviewer, ""), "and not “fine”")
	e.refuses(e.db.Model(&page.Review{ID: review.ID}).Update("page_id", live.ID), "stays with its page")
	if expect(); e.read(story.ID).Live {
		t.Error("what was refused has put the page online")
	}

	e.must(decide(page.ReviewRejected, reviewer, "The date is wrong."))
	expect(`sent back Story, 3 "The numbers, please", 4 "The date is wrong."`)
	e.refuses(decide(page.ReviewApproved, reviewer, ""), "not waiting for a review any more")

	again := page.Review{PageID: story.ID, SubmittedBy: author}
	e.must(e.db.Create(&again))
	heard = nil
	e.must(e.db.Model(&page.Review{}).Where("page_id = ? AND status = ?", story.ID, page.ReviewWaiting).
		Updates(map[string]any{"status": page.ReviewApproved, "decided_by": reviewer, "comment": "Well done"}))
	expect(`approved Story, 3 "", 4 "Well done"`)
	if !e.read(story.ID).Live {
		t.Error("the page was approved and is not online")
	}
	var all []page.Review
	e.must(e.db.Where("page_id = ?", story.ID).Order("id").Find(&all))
	if len(all) != 2 || all[0].Status != page.ReviewWithdrawn || all[1].Status != page.ReviewApproved || all[1].DecidedAt == nil || all[1].Comment != "Well done" {
		t.Errorf("the reviews are %+v", all)
	}

	other := newArticle("Other", nil)
	e.must(e.db.Create(other))
	err := e.db.Transaction(func(tx *gorm.DB) error {
		mine := page.Review{PageID: other.ID, SubmittedBy: author}
		e.must(tx.Create(&mine))
		e.must(tx.Model(&mine).Update("status", page.ReviewWithdrawn))
		if mine.Status != page.ReviewWithdrawn || e.must(tx.First(&page.Review{}, "id = ? AND decided_by = ?", mine.ID, author)).Error != nil {
			t.Errorf("withdrawn: %+v", mine)
		}
		return errors.New("something else has failed")
	})
	var left int64
	if e.must(e.db.Model(&page.Review{}).Where("page_id = ?", other.ID).Count(&left)); err == nil || left != 0 {
		t.Errorf("%v, and %d reviews are left of the transaction", err, left)
	}

	// Who is signed in needs no name.
	ctx := auth.WithSession(t.Context(), &auth.Session{UserID: author})
	e.must(e.db.WithContext(ctx).Create(&page.Review{PageID: other.ID}))
	var last page.Review
	if e.must(e.db.Last(&last)); last.SubmittedBy != author {
		t.Errorf("the review was asked for by %d", last.SubmittedBy)
	}
}
