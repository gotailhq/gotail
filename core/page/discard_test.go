package page_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
)

func TestDiscardingADraftBringsBackWhatVisitorsSee(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	hooks.Reset()
	defer hooks.Reset()
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	online := section(t, s.GetMaterialized, p.ID)
	p.Title, p.Slug, p.Intro, p.MetaTitle = "Draft title", "draft-slug", "draft intro", "draft meta"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(ctx, p, 3, ""); err != nil {
		t.Fatal(err)
	}
	token, err := s.KeepPreview(ctx, p, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	var heard []string
	hooks.AfterSave(func(_ context.Context, p *SectionPage) error {
		heard = append(heard, fmt.Sprintf("%s, a draft %v", p.Title, p.HasUnpublishedChanges))
		return nil
	})

	if err := s.DiscardDraft(ctx, p, 4); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]*SectionPage{
		"the page that was passed": p, "the draft": section(t, s.GetDraft, p.ID), "the live page": section(t, s.GetMaterialized, p.ID),
	} {
		if got.Title != "news" || got.Slug != "news" || got.Intro != "intro of news" || got.MetaTitle != "" || got.HasUnpublishedChanges || !got.Live {
			t.Errorf("%s is %+v", name, got)
		}
		if !got.UpdatedAt.Equal(online.UpdatedAt) && got != p {
			t.Errorf("%s: discarding changed when it was last updated", name)
		}
	}
	if got := strings.Join(heard, "; "); got != "news, a draft false" {
		t.Errorf("the signals heard %q", got)
	}
	reviews, err := s.PageReviews(ctx, p.ID)
	if err != nil || len(reviews) != 1 || reviews[0].Status != page.ReviewWithdrawn || reviews[0].DecidedBy != 4 {
		t.Errorf("the reviews are %+v (error %v), want one that account 4 has withdrawn", reviews, err)
	}
	if _, err := s.GetPreview(ctx, p.ContentType(), token); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("the link to the preview still works: %v", err)
	}
	if err := s.DiscardDraft(ctx, p, 4); err == nil || !strings.Contains(err.Error(), "visitors see this version already") {
		t.Errorf("without a draft: %v", err)
	}
}

func TestDiscardingADraftSettlesAPageThatWasSentBack(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	accepted := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	accepted(s.Publish(ctx, p))
	p.Intro = "draft"
	accepted(s.SavePage(ctx, p))
	accepted(s.Submit(ctx, p, 3, ""))
	accepted(s.SendBack(ctx, p, 4, "A source, please"))
	accepted(s.DiscardDraft(ctx, p, 3))
	reviews, err := s.PageReviews(ctx, p.ID)
	accepted(err)
	if got := reviews[0]; got.Status != page.ReviewWithdrawn || got.DecidedBy != 4 || got.Comment != "A source, please" {
		t.Errorf("the review is %+v, want it withdrawn, with who had sent it back", got)
	}
}

func TestDiscardingADraftIsRefused(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.DiscardDraft(ctx, p, 3); err == nil || !strings.Contains(err.Error(), "not published") {
		t.Errorf("a page that was never online: %v", err)
	}
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Intro = "draft"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	changed := errors.New("somebody has changed it")
	err := s.DiscardDraft(ctx, p, 3, func(stored page.PageInterface) error {
		if got := stored.(*SectionPage).Intro; got != "draft" {
			t.Errorf("the condition looks at %q, want the draft", got)
		}
		return changed
	})
	if !errors.Is(err, changed) {
		t.Errorf("a condition that is not met: %v", err)
	}
	if got := section(t, s.GetDraft, p.ID); got.Intro != "draft" || p.Intro != "draft" {
		t.Error("what was refused has discarded the draft")
	}
	if err := s.DeletePage(ctx, p.GetBasePage(), false); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardDraft(ctx, p, 3); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("a deleted page: %v", err)
	}
}

func TestOfPublishingAndDiscardingAtTheSameMomentOneWins(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	for i := range 10 {
		slug := fmt.Sprint("news-", i)
		p := mustCreate(t, s, root, slug)
		if err := s.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
		p.Intro = "draft"
		if err := s.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
		draft := section(t, s.GetDraft, p.ID)
		var published, discarded error
		var wg sync.WaitGroup
		wg.Go(func() { published = s.Publish(ctx, draft) })
		wg.Go(func() { discarded = s.DiscardDraft(ctx, p, 3) })
		wg.Wait()
		live, edited := section(t, s.GetMaterialized, p.ID), section(t, s.GetDraft, p.ID)
		if published != nil || live.Intro != edited.Intro || live.HasUnpublishedChanges {
			t.Errorf("%s: publishing gives %v, visitors see %q and editors %q", slug, published, live.Intro, edited.Intro)
		}
		if discarded != nil && !strings.Contains(discarded.Error(), "visitors see this version already") {
			t.Errorf("%s: discarding gives %v", slug, discarded)
		}
	}
}

func TestADiscardedDraftNoLongerGoesOnlineByItself(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Title = "Later"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if err := s.SchedulePublish(ctx, p, at, 7); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardDraft(ctx, p, 7); err != nil {
		t.Fatal(err)
	}
	if was := p.GetBasePage().Unscheduled(); was == nil || !was.At.Equal(at) {
		t.Errorf("it says that %v was cancelled, want %v", was, at)
	}
	if next, err := s.NextSchedules(ctx, 10); err != nil || len(next) != 0 {
		t.Errorf("%v are still scheduled (%v)", next, err)
	}
}
