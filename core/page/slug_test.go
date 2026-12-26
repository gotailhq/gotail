package page_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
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

func pathOf(t *testing.T, s *page.Store, id uint) page.Path {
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

// Or publishing the draft would fail, perhaps at night and with nobody there.
func TestTheSlugOfADraftIsTaken(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	news, other := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "other")
	elsewhere := mustCreate(t, s, other.GetBasePage(), "journal") // another place, so no conflict
	if err := s.Publish(ctx, news); err != nil {
		t.Fatal(err)
	}
	news.Slug = "journal"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, page.ErrSlugTaken) || !strings.Contains(err.Error(), "The draft of “news” already uses this slug.") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("creating a page", s.CreatePage(ctx, root, newSection("journal")))
	refused("moving a page there", s.MovePage(ctx, elsewhere.GetBasePage(), root))
	other.Slug = "journal"
	refused("renaming a page", s.SavePage(ctx, other))
	refused("publishing a page", s.Publish(ctx, other))
	other.Slug = "other"
	if err := s.Publish(ctx, other); err != nil {
		t.Fatal(err)
	}
	other.Slug = "journal"
	refused("another draft", s.SavePage(ctx, other))

	stored, err := s.GetPage(ctx, news.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, stored, other.GetBasePage()); err == nil || !strings.Contains(err.Error(), "The draft of “news” has the slug “journal”, which is taken there.") {
		t.Errorf("moving the page to where its new slug is taken: %v", err)
	}

	for range 2 { // its own slug is not in its way
		if err := s.SavePage(ctx, news); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Publish(ctx, news); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, s, news.ID); got != "root.journal" {
		t.Errorf("the draft was published at %s", got)
	}
	mustCreate(t, s, root, "news") // the old slug is free now
}

func TestADraftThatIsGoneLeavesItsSlug(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	for _, end := range []struct {
		name string
		how  func(p *SectionPage) error
	}{
		{"changed-back", func(p *SectionPage) error { p.Slug = "changed-back"; return s.SavePage(ctx, p) }},
		{"deleted", func(p *SectionPage) error { return s.DeletePage(ctx, p.GetBasePage(), true) }},
	} {
		p := mustCreate(t, s, root, end.name)
		if err := s.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
		p.Slug = "journal"
		if err := s.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
		if err := end.how(p); err != nil {
			t.Fatalf("%s: %v", end.name, err)
		}
		if err := s.DeletePage(ctx, mustCreate(t, s, root, "journal").GetBasePage(), false); err != nil {
			t.Fatal(err)
		}
	}
}

// At first the table of the drafts had no slug.
func TestTheSlugOfADraftFromBeforeIsTaken(t *testing.T) {
	s, root := newTestStore(t)
	ctx, db := context.Background(), s.DB()
	news := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, news); err != nil {
		t.Fatal(err)
	}
	news.Slug = "journal"
	if err := s.SavePage(ctx, news); err != nil {
		t.Fatal(err)
	}
	drafts := db.Table("gotail_page_drafts").Migrator()
	if err := errors.Join(drafts.DropIndex("gotail_page_drafts", "idx_gotail_page_drafts_slug"), db.Exec("ALTER TABLE gotail_page_drafts DROP COLUMN slug").Error, page.MigrateExtras(db)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePage(ctx, root, newSection("journal")); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("another page got the slug of the draft: %v", err)
	}
}

func TestAFrontPageLeavesTheAddressesOfGoTailFree(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	for _, c := range []struct{ slug, draft string }{{"media", ""}, {"press", "media"}} {
		front := mustCreate(t, s, root, "front-"+c.slug)
		p := mustCreate(t, s, front.GetBasePage(), c.slug)
		if c.draft != "" {
			err := s.Publish(ctx, p)
			p.Slug = c.draft
			if err := errors.Join(err, s.SavePage(ctx, p)); err != nil {
				t.Fatal(err)
			}
		}
		site := &page.Site{Hostname: c.slug + ".test", RootPageID: front.ID}
		if err := s.CreateSite(ctx, site); err == nil || !strings.Contains(err.Error(), "The page "+c.slug+" would be at /media, where GoTail itself is.") {
			t.Errorf("a site with a page at %+v below its front page: %v", c, err)
		}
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
	if stored.Slug != slug || stored.Path != "root.from-hook" {
		t.Errorf("slug %q, path %q", stored.Slug, stored.Path)
	}

	slug = "Not A Slug"
	if err := s.SavePage(ctx, p); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("saving a slug a hook broke: %v, want ErrInvalidSlug", err)
	}
	if err := s.CreatePage(ctx, root, newSection("fine")); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("creating with a slug a hook broke: %v, want ErrInvalidSlug", err)
	}
}
