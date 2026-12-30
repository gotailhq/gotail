package page_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
)

func TestPageSignals(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "S"
	p.BasePage.Slug = "s"

	var called []string
	// A handler receives only its own page type, or every page if it takes a BasePage.
	hooks.BeforeSave(func(ctx context.Context, p *SectionPage) error {
		called = append(called, "saving")
		return nil
	})
	hooks.AfterSave(func(ctx context.Context, p *page.BasePage) error {
		called = append(called, "saved:"+p.Title)
		return nil
	})

	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if len(called) != 2 || called[0] != "saving" || called[1] != "saved:S" {
		t.Errorf("signal order = %v", called)
	}

	hooks.BeforeSave(func(ctx context.Context, p *SectionPage) error {
		return errors.New("boom")
	})
	p2 := &SectionPage{}
	p2.BasePage.Title = "S2"
	p2.BasePage.Slug = "s2"
	if err := s.CreatePage(ctx, root, p2); err == nil {
		t.Error("aborted save should return error")
	}
	var count int64
	s.DB().Model(&page.BasePage{}).Where("slug = ?", "s2").Count(&count)
	if count != 0 {
		t.Error("aborted page must not be persisted")
	}
}

func TestCodeCannotPublishWhatASignalRefuses(t *testing.T) {
	s, root := newTestStore(t)
	defer hooks.Reset()
	ctx := context.Background()
	asked := 0
	hooks.BeforeSave(func(_ context.Context, p *SectionPage) error {
		asked++
		if p.Intro == "Too long" {
			return errors.New("Make it shorter.")
		}
		p.MetaTitle = p.Title + ", " + p.Intro
		return nil
	})
	p := &SectionPage{Intro: "Short"}
	p.Title, p.Slug = "P", "p"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	draft := func() *SectionPage {
		t.Helper()
		stored, err := s.GetDraft(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return stored.(*SectionPage)
	}
	for _, step := range []struct {
		name  string
		p     *SectionPage
		intro string
		asked int
		err   string
		title string
	}{
		{"right after its creation", p, "Short", 1, "", "P, Short"},
		{"as it is stored", draft(), "Short", 1, "", "P, Short"},
		{"with another text", draft(), "New", 2, "", "P, New"},
		{"with a text that is refused", draft(), "Too long", 3, "Make it shorter.", "P, New"},
	} {
		step.p.Intro = step.intro
		err := s.Publish(ctx, step.p)
		if got := fmt.Sprint(err); got != cmp.Or(step.err, "<nil>") || asked != step.asked || draft().MetaTitle != step.title {
			t.Errorf("publishing it %s: %s, the signal was asked %d times, and the title is %q", step.name, got, asked, draft().MetaTitle)
		}
	}

	changed := draft()
	changed.Intro = "Draft"
	if err := errors.Join(s.SavePage(ctx, changed), s.Publish(ctx, changed)); err != nil || asked != 4 || draft().MetaTitle != "P, Draft" {
		t.Errorf("saving a draft and publishing it: %v, the signal was asked %d times, and the title is %q", err, asked, draft().MetaTitle)
	}
}

func TestThereIsOneSignalForGoingOnlineAndOneForChanges(t *testing.T) {
	s, root := newTestStore(t)
	defer hooks.Reset()
	ctx := context.Background()
	var heard []string
	hooks.AfterPublish(func(_ context.Context, p *page.BasePage) error {
		if heard = append(heard, "online"); p.FirstPublishedAt.Equal(*p.LastPublishedAt) {
			heard = append(heard, "for the first time")
		}
		return nil
	})
	hooks.AfterUpdate(func(context.Context, *page.BasePage) error { heard = append(heard, "changed"); return nil })
	p := &SectionPage{}
	p.Title, p.Slug = "P", "p"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	for first := time.Now().UnixMicro(); time.Now().UnixMicro() == first; { // the clock of Windows takes larger steps
	}
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, stored); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.Unpublish(ctx, stored), s.Publish(ctx, stored)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"online", "for the first time", "changed", "changed", "online"}; !slices.Equal(heard, want) {
		t.Errorf("the signals are %q, want %q", heard, want)
	}
}

// A visitor sends a form that makes a page, and leaves while a signal still sends the news to a chat.
func TestASignalHearsOfAPageAlsoWhenTheVisitorHasLeft(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	limited, stop := context.WithTimeout(t.Context(), time.Hour) // as many routers do
	defer stop()
	ctx, leave := context.WithCancel(limited)
	defer leave()
	p := mustCreate(t, s, root, "news")
	var heard []error
	for range 2 {
		hooks.AfterPublish(func(ctx context.Context, _ *page.BasePage) error {
			leave()
			heard = append(heard, ctx.Err())
			return nil
		})
	}
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 2 || heard[0] != nil || heard[1] != nil {
		t.Errorf("the signals have a context with %v", heard)
	}
}
