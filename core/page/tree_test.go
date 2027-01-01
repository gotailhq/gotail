package page_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/internal/instead"
	"gotail.org/internal/testutil"
)

func TestCreatePageComputesPathDepthAndSortOrder(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "News"
	p.BasePage.Slug = "news"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	base := p.GetBasePage()
	if base.Path != "root.news" {
		t.Errorf("path = %q, want root.news", base.Path)
	}
	if base.Depth != 1 {
		t.Errorf("depth = %d, want 1", base.Depth)
	}
	if base.SortOrder != 0 {
		t.Errorf("sort_order = %d, want 0", base.SortOrder)
	}

	var rootAfter page.BasePage
	if err := s.DB().First(&rootAfter, root.ID).Error; err != nil {
		t.Fatal(err)
	}
	if rootAfter.NumChild != 1 {
		t.Errorf("root numchild = %d, want 1", rootAfter.NumChild)
	}

	p2 := &SectionPage{}
	p2.BasePage.Title = "About"
	p2.BasePage.Slug = "about"
	if err := s.CreatePage(ctx, root, p2); err != nil {
		t.Fatalf("CreatePage second: %v", err)
	}
	if p2.GetBasePage().SortOrder != 1 {
		t.Errorf("second sort_order = %d, want 1", p2.GetBasePage().SortOrder)
	}
}

func TestCreatePageEnforcesTreeConstraints(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	// BlogPostPage only allows section parents, so root is disallowed.
	bp := &BlogPostPage{}
	bp.BasePage.Title = "Post"
	bp.BasePage.Slug = "post"
	if err := s.CreatePage(ctx, root, bp); err == nil {
		t.Error("CreatePage under disallowed parent should fail")
	}

	sp := &SectionPage{}
	sp.BasePage.Title = "S"
	sp.BasePage.Slug = "s"
	if err := s.CreatePage(ctx, bp.GetBasePage(), sp); err == nil {
		t.Error("CreatePage under leaf type should fail")
	}

	s1 := &SectionPage{}
	s1.BasePage.Title = "A"
	s1.BasePage.Slug = "dup"
	if err := s.CreatePage(ctx, root, s1); err != nil {
		t.Fatal(err)
	}
	s2 := &SectionPage{}
	s2.BasePage.Title = "B"
	s2.BasePage.Slug = "dup"
	if err := s.CreatePage(ctx, root, s2); err == nil {
		t.Error("duplicate sibling slug should fail")
	}

	bad := &SectionPage{}
	bad.BasePage.Title = "Bad"
	bad.BasePage.Slug = "has space"
	if err := s.CreatePage(ctx, root, bad); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("want ErrInvalidSlug, got %v", err)
	}

	noTitle := &SectionPage{}
	noTitle.BasePage.Slug = "ok"
	if err := s.CreatePage(ctx, root, noTitle); err == nil {
		t.Error("empty title should fail")
	}
}

func TestACopyOfAPageIsADraftOfItsOwn(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	news := mustCreate(t, s, root, "news")
	mustCreate(t, s, news.GetBasePage(), "below")
	if err := s.Publish(ctx, news); err != nil {
		t.Fatal(err)
	}
	again := section(t, s.GetMaterialized, news.ID)
	again.ID, again.Slug = 0, "again"
	if err := s.CreatePage(ctx, root, again); err != nil {
		t.Fatal(err)
	}
	if got := section(t, s.GetMaterialized, again.ID); got.Live || got.NumChild != 0 || got.FirstPublishedAt != nil || got.LastPublishedAt != nil {
		t.Errorf("the copy is online: %v since %v, with %d pages below it", got.Live, got.FirstPublishedAt, got.NumChild)
	}
}

func TestMovePageRewritesSubtree(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	mk := func(parent *page.BasePage, title, slug string) *SectionPage {
		p := &SectionPage{}
		p.BasePage.Title = title
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	a := mk(root, "A", "a")
	b := mk(a.GetBasePage(), "B", "b")
	c := mk(b.GetBasePage(), "C", "c")
	d := mk(root, "D", "d")

	// Move b (with c) under d: root.d.b / root.d.b.c
	var bBase page.BasePage
	if err := s.DB().First(&bBase, b.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, &bBase, d.GetBasePage()); err != nil {
		t.Fatalf("MovePage: %v", err)
	}

	var cAfter page.BasePage
	if err := s.DB().First(&cAfter, c.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if cAfter.Path != "root.d.b.c" {
		t.Errorf("c path = %q, want root.d.b.c", cAfter.Path)
	}
	if cAfter.Depth != 3 {
		t.Errorf("c depth = %d, want 3", cAfter.Depth)
	}

	var aAfter page.BasePage
	if err := s.DB().First(&aAfter, a.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if aAfter.NumChild != 0 {
		t.Errorf("a numchild = %d, want 0", aAfter.NumChild)
	}
	var dAfter page.BasePage
	if err := s.DB().First(&dAfter, d.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if dAfter.NumChild != 1 {
		t.Errorf("d numchild = %d, want 1", dAfter.NumChild)
	}

	var bAfter page.BasePage
	if err := s.DB().First(&bAfter, b.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, &bAfter, &cAfter); err == nil {
		t.Error("move under own descendant should fail")
	}

	var rootBase page.BasePage
	if err := s.DB().First(&rootBase, root.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, &rootBase, d.GetBasePage()); err == nil {
		t.Error("move root should fail")
	}
}

// A move must satisfy the new parent's allowed children and the page's allowed parents.
func TestMovePageRespectsTreeTypes(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	mkSection := func(parent *page.BasePage, slug string) *SectionPage {
		p := &SectionPage{}
		p.BasePage.Title = slug
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mkPost := func(parent *page.BasePage, slug string) *BlogPostPage {
		p := &BlogPostPage{}
		p.BasePage.Title = slug
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	reload := func(p *page.BasePage) *page.BasePage {
		t.Helper()
		base, err := s.GetPage(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return base
	}

	a := mkSection(root, "a")
	b := mkSection(root, "b")
	post := mkPost(a.GetBasePage(), "post")

	// The root allows any child, so only the post's own rule can refuse this.
	if err := s.MovePage(ctx, reload(post.GetBasePage()), root); err == nil {
		t.Error("moving a post to the root should fail: posts allow a section as parent")
	}

	if err := s.MovePage(ctx, reload(a.GetBasePage()), reload(post.GetBasePage())); err == nil {
		t.Error("moving a section under a post should fail: posts allow no children")
	}

	if err := s.MovePage(ctx, reload(a.GetBasePage()), reload(b.GetBasePage())); err != nil {
		t.Errorf("moving a section under a section: %v", err)
	}
	var postAfter page.BasePage
	if err := s.DB().First(&postAfter, post.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if postAfter.Path != "root.b.a.post" {
		t.Errorf("the post's path = %q, want root.b.a.post", postAfter.Path)
	}
}

func TestMovePageToTheTopLevel(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	section := &SectionPage{}
	section.BasePage.Title = "Section"
	section.BasePage.Slug = "section"
	if err := s.CreatePage(ctx, root, section); err != nil {
		t.Fatal(err)
	}
	inner := &SectionPage{}
	inner.BasePage.Title = "Inner"
	inner.BasePage.Slug = "inner"
	if err := s.CreatePage(ctx, section.GetBasePage(), inner); err != nil {
		t.Fatal(err)
	}

	base, err := s.GetPage(ctx, inner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, base, root); err != nil {
		t.Fatalf("MovePage to the top level: %v", err)
	}

	var after page.BasePage
	if err := s.DB().First(&after, inner.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Path != "root.inner" {
		t.Errorf("the moved section's path = %q, want root.inner", after.Path)
	}
	if after.Depth != 1 {
		t.Errorf("its depth = %d, want 1", after.Depth)
	}
	var sectionAfter page.BasePage
	if err := s.DB().First(&sectionAfter, section.ID).Error; err != nil {
		t.Fatal(err)
	}
	if sectionAfter.NumChild != 0 {
		t.Errorf("the old parent's numchild = %d, want 0", sectionAfter.NumChild)
	}
	if rootAfter, err := s.GetPage(ctx, root.ID); err != nil {
		t.Fatal(err)
	} else if rootAfter.NumChild != 2 {
		t.Errorf("the root's numchild = %d, want 2", rootAfter.NumChild)
	}
}

func TestDeletePageCascade(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	a := &SectionPage{}
	a.BasePage.Title = "A"
	a.BasePage.Slug = "a"
	if err := s.CreatePage(ctx, root, a); err != nil {
		t.Fatal(err)
	}
	b := &SectionPage{}
	b.BasePage.Title = "B"
	b.BasePage.Slug = "b"
	if err := s.CreatePage(ctx, a.GetBasePage(), b); err != nil {
		t.Fatal(err)
	}

	var aBase page.BasePage
	if err := s.DB().First(&aBase, a.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePage(ctx, &aBase, true); err != nil {
		t.Fatalf("DeletePage: %v", err)
	}

	var count int64
	s.DB().Model(&page.BasePage{}).Where("path LIKE ?", "root.a.%").Count(&count)
	if count != 0 {
		t.Errorf("descendants still present: %d", count)
	}
}

func TestReorderPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	var pages [3]*SectionPage
	for i, slug := range []string{"a", "b", "c"} {
		pages[i] = &SectionPage{}
		pages[i].BasePage.Title = "P" + slug
		pages[i].BasePage.Slug = slug
		if err := s.CreatePage(ctx, root, pages[i]); err != nil {
			t.Fatal(err)
		}
	}

	var cBase page.BasePage
	if err := s.DB().First(&cBase, pages[2].GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderPage(ctx, &cBase, 0); err != nil {
		t.Fatalf("ReorderPage: %v", err)
	}

	sibs, err := s.GetChildren(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"root.c", "root.a", "root.b"}
	for i, p := range sibs {
		if p.Path != page.Path(want[i]) {
			t.Errorf("sibling[%d] = %q, want %q", i, p.Path, want[i])
		}
	}
}

func TestTreeQueries(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	mk := func(parent *page.BasePage, title, slug string) *SectionPage {
		p := &SectionPage{}
		p.BasePage.Title = title
		p.BasePage.Slug = slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	a := mk(root, "A", "a")
	b := mk(a.GetBasePage(), "B", "b")
	c := mk(b.GetBasePage(), "C", "c")
	mk(root, "D", "d")

	desc, err := s.GetDescendants(ctx, a.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(desc) != 2 {
		t.Errorf("descendants of a = %d, want 2", len(desc))
	}

	anc, err := s.GetAncestors(ctx, c.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	wantAnc := []string{"root", "root.a", "root.a.b"}
	if len(anc) != 3 {
		t.Fatalf("ancestors of c = %v, want 3", anc)
	}
	for i, p := range anc {
		if p.Path != page.Path(wantAnc[i]) {
			t.Errorf("ancestor[%d] = %q, want %q", i, p.Path, wantAnc[i])
		}
	}

	if err := s.Publish(ctx, b); err != nil {
		t.Fatal(err)
	}
	liveKids, err := s.GetLiveChildren(ctx, a.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(liveKids) != 1 || liveKids[0].Slug != "b" {
		t.Errorf("live children of a = %+v, want only b", liveKids)
	}
	all, err := s.GetChildren(ctx, a.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Slug != "b" {
		t.Errorf("children of a = %+v", all)
	}
	if err := s.Unpublish(ctx, b); err != nil {
		t.Fatal(err)
	}
	liveDrafts, err := s.GetLiveChildren(ctx, a.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	if len(liveDrafts) != 0 {
		t.Errorf("live children of a = %+v, want none", liveDrafts)
	}

	children, err := s.GetChildren(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 2 {
		t.Errorf("children of root = %d, want 2", len(children))
	}
}

func TestPublishAndUnpublish(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "P"
	p.BasePage.Slug = "p"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}

	if err := s.Publish(ctx, p); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	var base page.BasePage
	if err := s.DB().First(&base, p.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if !base.Live || base.FirstPublishedAt == nil || base.LastPublishedAt == nil {
		t.Errorf("published state wrong: %+v", base)
	}

	if err := s.Unpublish(ctx, p); err != nil {
		t.Fatalf("Unpublish: %v", err)
	}
	if err := s.DB().First(&base, p.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if base.Live {
		t.Error("page should be unpublished")
	}
}

func TestSaveDraftSetsUnpublishedChanges(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	sec := &SectionPage{}
	sec.BasePage.Title = "S"
	sec.BasePage.Slug = "s"
	if err := s.CreatePage(ctx, root, sec); err != nil {
		t.Fatal(err)
	}

	p := &BlogPostPage{}
	p.BasePage.Title = "Post"
	p.BasePage.Slug = "post"
	p.Date = time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
	if err := s.CreatePage(ctx, sec.GetBasePage(), p); err != nil {
		t.Fatal(err)
	}

	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Excerpt = "changed"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatalf("SavePage: %v", err)
	}
	var base page.BasePage
	if err := s.DB().First(&base, p.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if !base.HasUnpublishedChanges {
		t.Error("live page with draft change should have HasUnpublishedChanges")
	}
}

func TestSavePagePersistsAllFields(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	p := &SectionPage{}
	p.BasePage.Title = "S"
	p.BasePage.Slug = "s"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().Model(&page.BasePage{}).Where("id = ?", p.GetBasePage().ID).
		Update("meta_title", "Old SEO title").Error; err != nil {
		t.Fatal(err)
	}

	p.BasePage.Title = "S2"
	p.BasePage.MetaTitle = "" // clearing must persist
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatalf("SavePage: %v", err)
	}
	var base page.BasePage
	if err := s.DB().First(&base, p.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if base.Title != "S2" {
		t.Errorf("title = %q, want S2", base.Title)
	}
	if base.MetaTitle != "" {
		t.Errorf("meta_title = %q, want empty (zero values must persist)", base.MetaTitle)
	}

	p.BasePage.Title = "   "
	if err := s.SavePage(ctx, p); err == nil {
		t.Error("SavePage with blank title should fail")
	}
}

func TestSavePageSlugChangeRewritesSubtree(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	a := &SectionPage{}
	a.BasePage.Title = "A"
	a.BasePage.Slug = "a"
	if err := s.CreatePage(ctx, root, a); err != nil {
		t.Fatal(err)
	}
	b := &SectionPage{}
	b.BasePage.Title = "B"
	b.BasePage.Slug = "b"
	if err := s.CreatePage(ctx, a.GetBasePage(), b); err != nil {
		t.Fatal(err)
	}

	a.BasePage.Slug = "renamed"
	if err := s.SavePage(ctx, a); err != nil {
		t.Fatalf("SavePage rename: %v", err)
	}
	var got page.BasePage
	if err := s.DB().First(&got, a.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Path != "root.renamed" {
		t.Errorf("path = %q, want root.renamed", got.Path)
	}
	var child page.BasePage
	if err := s.DB().Where("slug = ?", "b").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if child.Path != "root.renamed.b" {
		t.Errorf("child path = %q, want root.renamed.b", child.Path)
	}

	d := &SectionPage{}
	d.BasePage.Title = "D"
	d.BasePage.Slug = "d"
	if err := s.CreatePage(ctx, root, d); err != nil {
		t.Fatal(err)
	}
	a.BasePage.Slug = "d"
	if err := s.SavePage(ctx, a); err == nil {
		t.Error("rename onto an existing sibling slug should fail")
	}
}

// The root's slug can change, but its path stays "root".
func TestSavePageRootSlugChange(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()

	a := &SectionPage{}
	a.BasePage.Title = "A"
	a.BasePage.Slug = "a"
	if err := s.CreatePage(ctx, root, a); err != nil {
		t.Fatal(err)
	}

	obj, err := page.MaterializePage(ctx, s.DB(), root)
	if err != nil {
		t.Fatalf("MaterializePage: %v", err)
	}
	obj.GetBasePage().Slug = "home"
	if err := s.SavePage(ctx, obj); err != nil {
		t.Fatalf("SavePage root slug: %v", err)
	}
	var got page.BasePage
	if err := s.DB().First(&got, root.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Path != "root" {
		t.Errorf("root path = %q, want root", got.Path)
	}
	if got.Slug != "home" {
		t.Errorf("root slug = %q, want home", got.Slug)
	}
	var child page.BasePage
	if err := s.DB().First(&child, a.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if child.Path != "root.a" {
		t.Errorf("child path = %q, want root.a", child.Path)
	}
}

func TestExtrasRoundTrip(t *testing.T) {
	testutil.SetTimeZone(t, "west", -5)
	s, root := newTestStore(t)
	ctx := context.Background()

	// BlogPostPage only allows section parents.
	sec := &SectionPage{}
	sec.BasePage.Title = "News"
	sec.BasePage.Slug = "news"
	if err := s.CreatePage(ctx, root, sec); err != nil {
		t.Fatalf("CreatePage section: %v", err)
	}

	p := &BlogPostPage{}
	p.BasePage.Title = "Post"
	p.BasePage.Slug = "post"
	p.Date = time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
	p.Excerpt = "Hello world"
	p.AuthorID = 7

	if err := s.CreatePage(ctx, sec.GetBasePage(), p); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	obj, err := page.MaterializePage(ctx, s.DB(), p.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	bp, ok := obj.(*BlogPostPage)
	if !ok {
		t.Fatalf("materialized type = %T", obj)
	}
	if bp.Date.Format(time.DateOnly) != "2024-05-01" || bp.Excerpt != p.Excerpt || bp.AuthorID != p.AuthorID {
		t.Errorf("round trip mismatch: %+v", bp)
	}

	// Extra fields are real columns: query the extras table directly.
	table := page.ExtrasTableName("blog.BlogPostPage")
	var count int64
	if err := s.DB().Table(table).Where("author_id = ?", 7).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("extras rows with author_id=7: %d, want 1", count)
	}

	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	bp.Excerpt = "Changed"
	if err := s.SavePage(ctx, bp); err != nil {
		t.Fatal(err)
	}
	var base page.BasePage
	if err := s.DB().First(&base, p.GetBasePage().ID).Error; err != nil {
		t.Fatal(err)
	}
	if !base.HasUnpublishedChanges {
		t.Error("expected HasUnpublishedChanges after extra-field edit")
	}

	if err := s.DB().Unscoped().Delete(bp).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.DB().Table(table).Where("base_id = ?", p.GetBasePage().ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("extras rows after delete: %d, want 0", count)
	}

	if page.ExtrasTableName("root.RootPage") != "" {
		t.Error("RootPage should have no extras table")
	}
}

// An underscore in a slug is a wildcard in SQL's LIKE.
func TestUnderscoreInSlugMatchesOnlyItself(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	create := func(parent *page.BasePage, slug string) *page.BasePage {
		t.Helper()
		p := &SectionPage{Intro: "intro of " + slug}
		p.Title, p.Slug = slug, slug
		if err := s.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p.GetBasePage()
	}

	dash := create(root, "a-b")
	first := create(dash, "first")
	create(dash, "second")
	underscore := create(root, "a_b")
	if own := create(underscore, "own"); own.SortOrder != 0 {
		t.Errorf("first child of a_b has sort order %d, want 0", own.SortOrder)
	}
	last := create(underscore, "last")

	if err := s.ReorderPage(ctx, last, 0); err != nil {
		t.Fatal(err)
	}
	again, err := s.GetPage(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.SortOrder != 0 {
		t.Errorf("reordering below a_b moved a-b/first to position %d", again.SortOrder)
	}

	if err := s.DeletePage(ctx, underscore, true); err != nil {
		t.Fatal(err)
	}
	full, err := s.GetMaterialized(ctx, first.ID)
	if err != nil {
		t.Fatalf("a-b/first was deleted together with a_b: %v", err)
	}
	if intro := full.(*SectionPage).Intro; intro != "intro of first" {
		t.Errorf("a-b/first lost its fields: intro = %q", intro)
	}
}

func TestReorderPageDown(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	bases := map[string]*page.BasePage{}
	for _, slug := range []string{"a", "b", "c"} {
		p := &SectionPage{}
		p.Title, p.Slug = slug, slug
		if err := s.CreatePage(ctx, root, p); err != nil {
			t.Fatal(err)
		}
		bases[slug] = p.GetBasePage()
	}
	child := &SectionPage{}
	child.Title, child.Slug = "child", "child"
	if err := s.CreatePage(ctx, bases["a"], child); err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		slug   string
		index  int
		behind uint
		want   string
	}{
		{"a", 1, 0, "b a c"},
		{"b", 2, 0, "a c b"},
		{"b", 99, 0, "a c b"},
		{"c", -1, 0, "c a b"},
		{"c", 0, bases["a"].ID, "a c b"},
		{"a", 0, bases["b"].ID, "c b a"},
		{"a", 0, bases["a"].ID, "a c b"}, // not one of the others
		{"b", 1, child.ID, "a b c"},
	} {
		if err := s.ReorderPage(ctx, bases[step.slug], step.index, step.behind); err != nil {
			t.Fatal(err)
		}
		siblings, err := s.GetChildren(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(siblings))
		for _, p := range siblings {
			got = append(got, p.Slug)
		}
		if order := strings.Join(got, " "); order != step.want {
			t.Errorf("after moving %s to %d: %q, want %q", step.slug, step.index, order, step.want)
		}
	}
	if err := s.DB().First(child.GetBasePage(), child.ID).Error; err != nil {
		t.Fatal(err)
	}
	if child.SortOrder != 0 {
		t.Errorf("reordering its parent moved a grandchild to position %d", child.SortOrder)
	}
}

func TestReorderPageInAHugeSection(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	section := mustCreate(t, s, root, "archive")
	pages := make([]page.BasePage, 12_000) // more than a statement can hold one by one
	for i := range pages {
		slug := fmt.Sprintf("story-%05d", i)
		pages[i] = page.BasePage{Path: section.Path.ChildPath(slug), Depth: 2, Title: slug, Slug: slug, ContentType: "blog.BlogPostPage", SortOrder: i}
	}
	if err := instead.Own(s.DB()).CreateInBatches(pages, 500).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderPage(ctx, &pages[11_999], 1); err != nil {
		t.Fatal(err)
	}
	children, err := s.GetChildren(ctx, section.GetBasePage())
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]string{0: "story-00000", 1: "story-11999", 2: "story-00001", 11_999: "story-11998"} {
		if children[i].Slug != want || children[i].SortOrder != i {
			t.Errorf("place %d has %s with the number %d, want %s", i, children[i].Slug, children[i].SortOrder, want)
		}
	}
}
