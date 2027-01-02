package page_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
)

// comeDue moves the time of every schedule into the past, and returns what is due then.
func comeDue(t *testing.T, s *page.Store) []page.Schedule {
	t.Helper()
	if err := s.DB().Model(&page.Schedule{}).Where("failure = ''").UpdateColumn("at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	due, err := s.DueSchedules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return due
}

func scheduleOf(t *testing.T, s *page.Store, id uint) *page.Schedule {
	t.Helper()
	found, err := s.Schedules(context.Background(), []uint{id})
	if err != nil {
		t.Fatal(err)
	}
	if schedule, ok := found[id]; ok {
		return &schedule
	}
	return nil
}

func TestAPageGoesLiveAtASetTime(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	defer hooks.Reset()
	var published []string
	hooks.AfterPublish(func(_ context.Context, p *SectionPage) error {
		published = append(published, p.Title)
		return nil
	})
	const author, moderator = 3, 4
	p := mustCreate(t, s, root, "news")
	at := time.Now().Add(time.Hour)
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

	refused(s.SchedulePublish(ctx, p, time.Now().Add(-time.Second), moderator), "This time is over already.")
	// In UTC it is the year 10000, which SQLite cannot read back, and a text that is before every other time.
	refused(s.SchedulePublish(ctx, p, time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("New York", -5*3600)), moderator), "This time is too far away.")
	refused(s.CancelSchedule(ctx, p), "not scheduled any more")
	refused(s.SchedulePublish(ctx, p, at, moderator, func(page.PageInterface) error { return errors.New("not as seen") }), "not as seen")
	accepted(s.SchedulePublish(ctx, p, at.Add(time.Hour), author))
	accepted(s.SchedulePublish(ctx, p, at.In(time.FixedZone("Kyiv", 2*3600)), moderator)) // another time takes its place
	if got := scheduleOf(t, s, p.ID); got == nil || !got.At.Equal(at.Truncate(time.Second)) || got.SetBy != moderator || got.Failure != "" {
		t.Fatalf("the schedule is %+v, want %s by %d", got, at, moderator)
	}
	if due, err := s.DueSchedules(ctx); err != nil || len(due) != 0 {
		t.Errorf("before the time %v is due (error %v)", due, err)
	}
	accepted(s.Submit(ctx, p, author, ""))

	due := comeDue(t, s)
	if len(due) != 1 || due[0].PageID != p.ID {
		t.Fatalf("due is %+v, want the page", due)
	}
	accepted(s.PublishScheduled(ctx, section(t, s.GetDraft, p.ID), due[0]))
	if stored, err := s.GetPage(ctx, p.ID); err != nil || !stored.Live {
		t.Errorf("the page is not online: %+v, %v", stored, err)
	}
	if got := scheduleOf(t, s, p.ID); got != nil {
		t.Errorf("the schedule is still there: %+v", got)
	}
	if reviews, err := s.PageReviews(ctx, p.ID); err != nil || len(reviews) != 1 || reviews[0].Status != page.ReviewApproved || reviews[0].DecidedBy != moderator {
		t.Errorf("the review is %+v (error %v), want it approved by who has set the time", reviews, err)
	}
	refused(s.PublishScheduled(ctx, section(t, s.GetDraft, p.ID), due[0]), "not scheduled any more")
	refused(s.SchedulePublish(ctx, p, at, moderator), "visitors see this version already")
	if fmt.Sprint(published) != "[news]" {
		t.Errorf("AfterPublish heard %v, want it once", published)
	}
}

func TestWhatCancelsASchedule(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	other := mustCreate(t, s, root, "other")
	for i, c := range []struct {
		name    string
		do      func(p *SectionPage) error
		cancels bool
	}{
		{"an edit", func(p *SectionPage) error { p.Title = "Edited"; return s.SavePage(ctx, p) }, true},
		{"publishing", func(p *SectionPage) error { return s.Publish(ctx, p) }, true},
		{"unpublishing", func(p *SectionPage) error { return s.Unpublish(ctx, p) }, true},
		{"sending back", func(p *SectionPage) error { return s.SendBack(ctx, p, 4, "A source, please") }, true},
		{"deleting", func(p *SectionPage) error { return s.DeletePage(ctx, p.GetBasePage(), true) }, true},
		{"deleting what is above", func(p *SectionPage) error {
			above, err := s.GetPage(ctx, p.ID)
			if err == nil {
				err = s.MovePage(ctx, above, other.GetBasePage())
			}
			if err != nil {
				return err
			}
			err = s.DeletePage(ctx, other.GetBasePage(), true)
			other = mustCreate(t, s, root, "other")
			return err
		}, true},
		{"withdrawing the review", func(p *SectionPage) error { return s.Withdraw(ctx, p, 3) }, false},
		{"moving", func(p *SectionPage) error { return s.MovePage(ctx, p.GetBasePage(), other.GetBasePage()) }, false},
		{"another order", func(p *SectionPage) error { return s.ReorderPage(ctx, p.GetBasePage(), 0) }, false},
	} {
		for _, live := range []bool{false, true} {
			p := mustCreate(t, s, root, fmt.Sprintf("page-%d-%v", i, live))
			steps := []func() error{
				func() error { return s.Submit(ctx, p, 3, "") },
				func() error { return s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 4) },
				func() error { return c.do(p) },
			}
			if live {
				steps = append([]func() error{
					func() error { return s.Publish(ctx, p) },
					func() error { p.Title = "Changed"; return s.SavePage(ctx, p) },
				}, steps...)
			}
			for _, step := range steps {
				if err := step(); err != nil {
					t.Fatalf("%s, live %v: %v", c.name, live, err)
				}
			}
			next, err := s.NextSchedules(ctx, 100)
			isNext := slices.ContainsFunc(next, func(planned page.Schedule) bool { return planned.PageID == p.ID })
			if err != nil || isNext == c.cancels {
				t.Errorf("%s, live %v: the schedules are %+v, %v", c.name, live, next, err)
			}
		}
	}
}

func TestAPageKnowsWhichScheduleAChangeHasCancelled(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	schedule := func() page.Schedule {
		t.Helper()
		if err := s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 4); err != nil {
			t.Fatal(err)
		}
		return *scheduleOf(t, s, p.ID)
	}
	changes := []struct {
		name string
		do   func() error
	}{
		{"an edit", func() error { p.Title += "!"; return s.SavePage(ctx, p) }},
		{"sending back", func() error { return s.SendBack(ctx, p, 4, "A source, please") }},
		{"unpublishing", func() error { return s.Unpublish(ctx, p) }},
	}
	for _, c := range changes {
		for _, was := range []string{"nothing", "a schedule", "one that has failed"} {
			if err := s.Submit(ctx, p, 3, ""); err != nil {
				t.Fatal(err)
			}
			var want *page.Schedule
			switch was {
			case "a schedule":
				set := schedule()
				want = &set
			case "one that has failed":
				schedule()
				if failed, err := s.FailSchedule(ctx, comeDue(t, s)[0], "No"); err != nil || !failed {
					t.Fatal(failed, err)
				}
			}
			if err := c.do(); err != nil {
				t.Fatalf("%s, with %s: %v", c.name, was, err)
			}
			if got := p.Unscheduled(); (got == nil) != (want == nil) || got != nil && (!got.At.Equal(want.At) || got.SetBy != 4) {
				t.Errorf("%s, with %s, has cancelled %+v, want %+v", c.name, was, got, want)
			}
			if left := scheduleOf(t, s, p.ID); left != nil {
				t.Errorf("%s, with %s, leaves %+v", c.name, was, left)
			}
			if err := s.Withdraw(ctx, p, 3); err != nil && !strings.Contains(err.Error(), "not waiting") {
				t.Fatal(err)
			}
		}
	}

	schedule()
	if err := s.SavePage(ctx, p, func(page.PageInterface) error { return errors.New("not as seen") }); err == nil || scheduleOf(t, s, p.ID) == nil {
		t.Errorf("an edit that was refused (%v) has cancelled the schedule", err)
	}
	if err := s.SavePage(ctx, p); err != nil || p.Unscheduled() == nil {
		t.Fatal(err, p.Unscheduled())
	}
	if err := s.Publish(ctx, p); err != nil || p.Unscheduled() != nil {
		t.Errorf("publishing (error %v) has cancelled %+v", err, p.Unscheduled())
	}
}

func TestTheJobNeverPublishesAnOlderVersion(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	schedule := func() {
		t.Helper()
		if err := s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 4); err != nil {
			t.Fatal(err)
		}
	}
	schedule()
	due := comeDue(t, s)[0]
	read := section(t, s.GetDraft, p.ID)
	p.Title = "Edited since"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, again := range []bool{false, true} {
		if again {
			for before := time.Now(); !time.Now().Round(0).After(before.Round(0)); { // the clock of Windows moves in steps
				time.Sleep(time.Millisecond)
			}
			schedule()
		}
		if err := s.PublishScheduled(ctx, read, due); !errors.Is(err, page.ErrNotScheduled) {
			t.Errorf("scheduled again %v: %v", again, err)
		}
		if failed, err := s.FailSchedule(ctx, due, "No"); err != nil || failed {
			t.Errorf("scheduled again %v: the old schedule has failed (%v, %v)", again, failed, err)
		}
		if stored, err := s.GetPage(ctx, p.ID); err != nil || stored.Live || stored.Title != "Edited since" {
			t.Errorf("scheduled again %v: %+v, %v", again, stored, err)
		}
	}
}

// A shop sells a ticket when the job has read the page and has not locked it yet. That leaves the plan as it is.
func TestWhatCodeSavesRightBeforeAPageGoesOnlineStays(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	defer hooks.Reset()
	var heard string
	hooks.AfterPublish(func(_ context.Context, p *SectionPage) error { heard = p.Intro; return nil })
	hooks.AfterUpdate(func(_ context.Context, p *SectionPage) error { heard = p.Intro; return nil })
	first, again := mustCreate(t, s, root, "first"), mustCreate(t, s, root, "again")
	if err := s.Publish(ctx, again); err != nil {
		t.Fatal(err)
	}
	again.Title = "With another title"
	if err := s.SavePage(ctx, again); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*SectionPage{first, again} {
		if err := s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 4); err != nil {
			t.Fatal(err)
		}
		due, read := comeDue(t, s)[0], section(t, s.GetDraft, p.ID)
		if err := s.DB().Model(&SectionPage{}).Where("id = ?", p.ID).Update("intro", "31 tickets").Error; err != nil {
			t.Fatal(err)
		}
		if err := s.PublishScheduled(ctx, read, due); err != nil {
			t.Fatal(err)
		}
		if got := section(t, s.GetMaterialized, p.ID); !got.Live || got.Title != p.Title || got.Intro != "31 tickets" || heard != got.Intro {
			t.Errorf("%s: online is %q with %q (%v), and a signal hears of %q", p.Slug, got.Title, got.Intro, got.Live, heard)
		}
	}
}

func TestTwoServersPublishAPageOnce(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	defer hooks.Reset()
	var published atomic.Int32
	hooks.AfterPublish(func(context.Context, *SectionPage) error { published.Add(1); return nil })
	const pages = 8
	for i := range pages {
		p := mustCreate(t, s, root, fmt.Sprint("page-", i))
		if err := s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 4); err != nil {
			t.Fatal(err)
		}
	}
	due := comeDue(t, s)
	var both sync.WaitGroup
	for range 2 {
		server := page.NewStore(s.DB())
		both.Go(func() {
			for _, schedule := range due {
				p, err := server.GetDraft(ctx, schedule.PageID)
				if err == nil {
					err = server.PublishScheduled(ctx, p, schedule)
				}
				if err != nil && !errors.Is(err, page.ErrNotScheduled) {
					t.Error(err)
				}
			}
		})
	}
	both.Wait()
	if live, err := liveChildrenOf(ctx, s, root); err != nil || len(live) != pages || published.Load() != pages {
		t.Errorf("%d pages are online and %d were published (error %v), want %d", len(live), published.Load(), err, pages)
	}
}

func TestAPageThatCouldNotGoLiveIsNotTriedAgain(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	at := time.Now().Add(time.Hour)
	var ids []uint
	for i := range 3 {
		p := mustCreate(t, s, root, fmt.Sprint("page-", i))
		if err := s.SchedulePublish(ctx, p, at.Add(-time.Duration(i)*time.Minute), 4); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	next := func(limit int) (got []uint) {
		t.Helper()
		found, err := s.NextSchedules(ctx, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range found {
			got = append(got, schedule.PageID)
		}
		return got
	}
	if got := next(2); fmt.Sprint(got) != fmt.Sprint([]uint{ids[2], ids[1]}) {
		t.Errorf("next are %v, want the soonest of %v", got, ids)
	}
	first := *scheduleOf(t, s, ids[0])
	for i, want := range []bool{true, false} { // the second server comes too late
		if failed, err := s.FailSchedule(ctx, first, "The address is taken."); err != nil || failed != want {
			t.Errorf("attempt %d: %v, %v", i, failed, err)
		}
	}
	if due := comeDue(t, s); len(due) != 2 {
		t.Errorf("due are %+v, want the two others", due)
	}
	if got := next(5); len(got) != 3 || got[0] != ids[0] {
		t.Errorf("next are %v, want the one that needs somebody first", got)
	}
	if got := scheduleOf(t, s, ids[0]); got.Failure != "The address is taken." {
		t.Errorf("the page says %+v", got)
	}
	p := section(t, s.GetDraft, ids[0])
	if err := s.SchedulePublish(ctx, p, at, 5); err != nil {
		t.Fatal(err)
	}
	if got := scheduleOf(t, s, ids[0]); got.Failure != "" || got.SetBy != 5 {
		t.Errorf("with a new time the page says %+v", got)
	}
}

// Whoever sets a time has decided, so nobody else has to.
func TestAPlannedPageWaitsForNoReview(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	const editor, moderator, other = 1, 2, 3
	p, sentBack := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "sent-back")
	waits := func(when string, want int) {
		t.Helper()
		if waiting, _, err := s.ReviewsFor(ctx, other); err != nil || len(waiting) != want {
			t.Errorf("%s %d pages wait for a review (%v), want %d", when, len(waiting), err, want)
		}
		if _, back, err := s.ReviewsFor(ctx, editor); err != nil || len(back) != want {
			t.Errorf("%s %d pages are sent back (%v), want %d", when, len(back), err, want)
		}
	}
	if err := errors.Join(s.Submit(ctx, sentBack, editor, ""), s.SendBack(ctx, sentBack, moderator, "A source, please")); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(ctx, p, editor, ""); err != nil {
		t.Fatal(err)
	}
	waits("after it was submitted", 1)
	each := func(do func(p *SectionPage) error) {
		t.Helper()
		if err := errors.Join(do(p), do(sentBack)); err != nil {
			t.Fatal(err)
		}
	}
	plan := func(p *SectionPage) error {
		return s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), moderator)
	}
	each(plan)
	waits("with a set time", 0)
	each(func(p *SectionPage) error { return s.SavePage(ctx, p) }) // which cancels the schedule
	waits("after an edit", 1)
	each(plan)
	each(func(p *SectionPage) error {
		_, err := s.FailSchedule(ctx, *scheduleOf(t, s, p.ID), "It could not.")
		return err
	})
	waits("when it could not go live", 1)
}
