package page_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
)

func newSection(slug string) *SectionPage {
	p := &SectionPage{Intro: "intro of " + slug}
	p.Title, p.Slug = slug, slug
	return p
}

func mustCreate(t *testing.T, s *page.Store, parent *page.BasePage, slug string) *SectionPage {
	t.Helper()
	p := newSection(slug)
	if err := s.CreatePage(context.Background(), parent, p); err != nil {
		t.Fatalf("creating %s: %v", slug, err)
	}
	return p
}

func pathOf(t *testing.T, s *page.Store, id uint) page.Ltree {
	t.Helper()
	p, err := s.GetPage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p.Path
}

func TestSlugIsUniqueAmongSiblings(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	news := mustCreate(t, s, root, "news")
	blog := mustCreate(t, s, root, "blog")
	child := mustCreate(t, s, news.GetBasePage(), "archive")
	mustCreate(t, s, blog.GetBasePage(), "archive")

	if err := s.CreatePage(ctx, root, newSection("news")); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("creating a second news: %v, want ErrSlugTaken", err)
	}

	blog.Slug = "news"
	if err := s.SavePage(ctx, blog); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("renaming blog to news: %v, want ErrSlugTaken", err)
	}
	if got := pathOf(t, s, blog.ID); got != "root.blog" {
		t.Errorf("refused rename left blog at %q", got)
	}

	if err := s.MovePage(ctx, child.GetBasePage(), blog.GetBasePage()); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("moving archive next to another archive: %v, want ErrSlugTaken", err)
	}
	if got := pathOf(t, s, child.ID); got != "root.news.archive" {
		t.Errorf("refused move left the page at %q", got)
	}

	news.Slug = "archive"
	if err := s.SavePage(ctx, news); err != nil {
		t.Errorf("a page could not take the slug of its own child: %v", err)
	}
	if got := pathOf(t, s, child.ID); got != "root.archive.archive" {
		t.Errorf("child is at %q after its parent was renamed", got)
	}
}

func TestMoveToTheSameParentKeepsThePage(t *testing.T) {
	s, root := newTestStore(t)
	first := mustCreate(t, s, root, "first")
	mustCreate(t, s, root, "second")
	if err := s.MovePage(context.Background(), first.GetBasePage(), root); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, s, first.ID); got != "root.first" {
		t.Errorf("path = %q", got)
	}
}

func TestBeforeSaveCanSetTheSlug(t *testing.T) {
	defer hooks.Reset()
	s, root := newTestStore(t)
	ctx := context.Background()
	slug := "from-hook"
	hooks.BeforeSave(func(_ context.Context, p *SectionPage) error {
		p.Slug = slug
		return nil
	})

	p := newSection("")
	p.Title = "No slug yet"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetPage(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Slug != slug || stored.Path != "root.from-hook" || stored.URLPath != stored.Path {
		t.Errorf("slug %q, path %q, url path %q", stored.Slug, stored.Path, stored.URLPath)
	}

	slug = "Not A Slug"
	if err := s.SavePage(ctx, p); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("saving a slug a hook broke: %v, want ErrInvalidSlug", err)
	}
	if err := s.CreatePage(ctx, root, newSection("fine")); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("creating with a slug a hook broke: %v, want ErrInvalidSlug", err)
	}
}
