package page_test

import (
	"context"
	"errors"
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

// So that it can tell a new page from one that has only changed.
func TestAfterPublishKnowsWhetherThePageIsNew(t *testing.T) {
	s, root := newTestStore(t)
	defer hooks.Reset()
	ctx := context.Background()
	var isNew []bool
	hooks.AfterPublish(func(_ context.Context, p *page.BasePage) error {
		isNew = append(isNew, p.FirstPublishedAt != nil && p.FirstPublishedAt.Equal(*p.LastPublishedAt))
		return nil
	})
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
	if want := []bool{true, false, false}; !slices.Equal(isNew, want) {
		t.Errorf("new: %v, want %v", isNew, want)
	}
}
