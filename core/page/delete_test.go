package page_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
)

func TestDeletedSlugCanBeUsedAgain(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	for range 3 {
		about := mustCreate(t, s, root, "about")
		mustCreate(t, s, about.GetBasePage(), "team")
		if err := s.DeletePage(ctx, about.GetBasePage(), true); err != nil {
			t.Fatal(err)
		}
	}
	blog := mustCreate(t, s, root, "blog")
	blog.Slug = "about"
	if err := s.SavePage(ctx, blog); err != nil {
		t.Errorf("renaming a page to a deleted page's slug: %v", err)
	}
}

func TestDeletePageReportsEveryPage(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()
	top := mustCreate(t, s, root, "top")
	mid := mustCreate(t, s, top.GetBasePage(), "mid")
	mustCreate(t, s, mid.GetBasePage(), "leaf")
	mustCreate(t, s, root, "other")

	var gone []string
	hooks.AfterDelete(func(_ context.Context, p *SectionPage) error {
		gone = append(gone, p.Intro)
		return nil
	})
	if err := s.DeletePage(ctx, top.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	slices.Sort(gone)
	if want := []string{"intro of leaf", "intro of mid", "intro of top"}; !slices.Equal(gone, want) {
		t.Errorf("AfterDelete ran for %q, want %q", gone, want)
	}
}

func TestDeletePageRefusals(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	top := mustCreate(t, s, root, "top")
	child := mustCreate(t, s, top.GetBasePage(), "child")

	if err := s.DeletePage(ctx, root, true); err == nil {
		t.Error("the root of the tree was deleted")
	}
	if err := s.DeletePage(ctx, top.GetBasePage(), false); err == nil {
		t.Error("a page with children was deleted without cascade")
	}
	for _, id := range []uint{root.ID, top.ID, child.ID} {
		if _, err := s.GetMaterialized(ctx, id); err != nil {
			t.Errorf("page %d is gone after refused deletes: %v", id, err)
		}
	}
	if err := s.DeletePage(ctx, child.GetBasePage(), false); err != nil {
		t.Errorf("deleting a leaf: %v", err)
	}
	if err := s.DeletePage(ctx, child.GetBasePage(), false); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("deleting it again: %v, want ErrNotFound", err)
	}
}
