package page_test

import (
	"context"
	"testing"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
)

func TestAfterMove(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()
	home := mustCreate(t, s, root, "home")
	if err := s.CreateSite(ctx, &page.Site{Hostname: "localhost", RootPageID: home.ID, IsDefaultSite: true}); err != nil {
		t.Fatal(err)
	}
	news := mustCreate(t, s, home.GetBasePage(), "news")
	post := mustCreate(t, s, home.GetBasePage(), "post")

	var moves []string
	hooks.AfterMove(func(_ context.Context, p *SectionPage, from, to string) error {
		moves = append(moves, p.Intro+": "+from+" -> "+to+" = "+p.GetURL())
		return nil
	})
	expect := func(step string, want ...string) {
		t.Helper()
		if len(moves) != len(want) || (len(want) == 1 && moves[0] != want[0]) {
			t.Errorf("%s: moves = %q, want %q", step, moves, want)
		}
		moves = nil
	}

	if err := s.MovePage(ctx, post.GetBasePage(), news.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	expect("move", "intro of post: /post -> /news/post = /news/post")

	base, err := s.GetPage(ctx, post.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, base, news.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	expect("move to the same parent")

	news.Slug = "blog"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	expect("new slug", "intro of news: /news -> /blog = /blog")

	news.Title = "Blog"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	expect("new title")
}

// The site root's path is cached, and a rename or a move changes it without a site write.
func TestURLsFollowTheSiteRoot(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	home := mustCreate(t, s, root, "home")
	other := mustCreate(t, s, root, "other")
	child := mustCreate(t, s, home.GetBasePage(), "child")
	if err := s.CreateSite(ctx, &page.Site{Hostname: "localhost", RootPageID: home.ID, IsDefaultSite: true}); err != nil {
		t.Fatal(err)
	}
	url := func() string {
		t.Helper()
		p, err := s.GetPage(ctx, child.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p.GetURL()
	}
	if got := url(); got != "/child" {
		t.Fatalf("before: %q", got)
	}

	before := s.SiteStamp(ctx)
	home.Slug = "start"
	if err := s.SavePage(ctx, home); err != nil {
		t.Fatal(err)
	}
	if got := url(); got != "/child" {
		t.Errorf("after renaming the site root: %q", got)
	}
	if s.SiteStamp(ctx) == before {
		t.Error("renaming the site root kept the site stamp, so the site keeps serving its old path")
	}

	before = s.SiteStamp(ctx)
	if err := s.MovePage(ctx, home.GetBasePage(), other.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	if got := url(); got != "/child" {
		t.Errorf("after moving the site root: %q", got)
	}
	if s.SiteStamp(ctx) == before {
		t.Error("moving the site root kept the site stamp")
	}
}
