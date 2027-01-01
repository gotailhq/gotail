package page_test

import (
	"context"
	"errors"
	"testing"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
)

// In these tests an editor works with pages as they were before another editor changed them.
func TestCreateUnderAParentThatChanged(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	parent := mustCreate(t, s, root, "old")
	outdated := *parent.GetBasePage()
	parent.Slug = "new"
	if err := s.SavePage(ctx, parent); err != nil {
		t.Fatal(err)
	}
	child := mustCreate(t, s, &outdated, "child")
	if got := pathOf(t, s, child.ID); got != "root.new.child" || child.Path != "root.new.child" {
		t.Errorf("the child is at %q and says %q", got, child.Path)
	}

	if err := s.DeletePage(ctx, parent.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePage(ctx, &outdated, newSection("late")); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("creating a page under a deleted one: %v", err)
	}
}

func TestMovesThatCross(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	a, b := mustCreate(t, s, root, "a"), mustCreate(t, s, root, "b")
	outdatedA, outdatedB := *a.GetBasePage(), *b.GetBasePage()
	if err := s.MovePage(ctx, b.GetBasePage(), a.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, &outdatedA, &outdatedB); err == nil {
		t.Errorf("a went below its own page: %s and %s", pathOf(t, s, a.ID), pathOf(t, s, b.ID))
	}

	c := mustCreate(t, s, root, "c")
	outdatedC := *c.GetBasePage()
	c.Slug = "c-new"
	if err := s.SavePage(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, &outdatedC, &outdatedB); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, s, c.ID); got != "root.a.b.c-new" {
		t.Errorf("c moved to %q", got)
	}
	for id, want := range map[uint]int{root.ID: 1, a.ID: 1, b.ID: 1} {
		if p, err := s.GetPage(ctx, id); err != nil || p.NumChild != want {
			t.Errorf("%s counts %d children, want %d, %v", p.Path, p.NumChild, want, err)
		}
	}
}

func TestSaveAPageThatMoved(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	parent := mustCreate(t, s, root, "old")
	child := mustCreate(t, s, parent.GetBasePage(), "child")
	parent.Slug = "new"
	if err := s.SavePage(ctx, parent); err != nil {
		t.Fatal(err)
	}
	var seen []string
	hooks.AfterSave(func(_ context.Context, p *page.BasePage) error { seen = append(seen, string(p.Path)); return nil })
	hooks.AfterPublish(func(_ context.Context, p *page.BasePage) error { seen = append(seen, string(p.Path)); return nil })
	t.Cleanup(hooks.Reset)
	if err := s.SavePage(ctx, child); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, child); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != "root.new.child" || seen[1] != "root.new.child" {
		t.Errorf("the hooks saw the page at %q", seen)
	}
	sibling := mustCreate(t, s, parent.GetBasePage(), "sibling")
	outdated := *sibling.GetBasePage()
	outdated.Path = "root.old.sibling"
	if err := s.ReorderPage(ctx, &outdated, 0); err != nil {
		t.Errorf("reorder: %v", err)
	}
}

func TestChangesToADeletedPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	gone, there := mustCreate(t, s, root, "gone"), mustCreate(t, s, root, "there")
	site := page.Site{Hostname: "there.example", RootPageID: there.ID}
	if err := errors.Join(s.DB().Create(&site).Error, s.DeletePage(ctx, gone.GetBasePage(), false)); err != nil {
		t.Fatal(err)
	}
	site.RootPageID = gone.ID
	for name, err := range map[string]error{
		"save": s.SavePage(ctx, gone), "publish": s.Publish(ctx, gone), "unpublish": s.Unpublish(ctx, gone),
		"move": s.MovePage(ctx, gone.GetBasePage(), there.GetBasePage()), "move below": s.MovePage(ctx, there.GetBasePage(), gone.GetBasePage()),
		"reorder": s.ReorderPage(ctx, gone.GetBasePage(), 0), "delete": s.DeletePage(ctx, gone.GetBasePage(), false),
		"start a site there": s.DB().Create(&page.Site{Hostname: "gone.example", RootPageID: gone.ID}).Error, "move a site there": s.DB().Save(&site).Error,
	} {
		if !errors.Is(err, page.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestThePageASiteStartsAtStays(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	above := mustCreate(t, s, root, "above")
	home := mustCreate(t, s, above.GetBasePage(), "home")
	if err := s.DB().Create(&page.Site{Hostname: "a.example", RootPageID: home.ID}).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range []*SectionPage{home, above} {
		if err := s.DeletePage(ctx, p.GetBasePage(), true); err == nil {
			t.Errorf("%s was deleted, and the site a.example starts there", p.Title)
		}
	}
}
