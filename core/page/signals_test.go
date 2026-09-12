package page_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gotailhq/gotails/core/hooks"
	"github.com/gotailhq/gotails/core/page"
)

func TestPageSignals(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "S"
	p.BasePage.Slug = "s"

	var called []string
	hooks.RegisterHook(hooks.HookBeforePageSave, func(ctx context.Context, args ...any) any {
		called = append(called, "before_save")
		return nil
	})
	hooks.RegisterHook(hooks.HookAfterPageSave, func(ctx context.Context, args ...any) any {
		called = append(called, "after_save")
		return nil
	})

	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if len(called) != 2 || called[0] != "before_save" || called[1] != "after_save" {
		t.Errorf("signal order = %v", called)
	}

	// A hook returning an error aborts the save.
	hooks.RegisterHook(hooks.HookBeforePageSave, func(ctx context.Context, args ...any) any {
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
