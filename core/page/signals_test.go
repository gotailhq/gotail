package page_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
)

func TestPageSignals(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "S"
	p.BasePage.Slug = "s"

	var called []string
	// A handler typed to the page type hears about that type; one that asked for
	// the base page hears about every page, and reads the fields they all have.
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

	// A hook returning an error refuses the save.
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
