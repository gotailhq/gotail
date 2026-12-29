package page_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/internal/testutil"
)

// DraftFieldsPage has one field of every kind a draft must give back unchanged.
type DraftFieldsPage struct {
	page.BasePage `gorm:"embedded"`
	Text          richtext.RichText `json:"text"`
	Hidden        string            `json:"-"`
	Count         int               `gorm:"default:7" json:"count"`
	Big           int64             `json:"big"`
	Small         uint8             `json:"small"`
	Ratio         float32           `json:"ratio"`
	Yes           bool              `gorm:"default:true" json:"yes"`
	When          time.Time         `json:"when"`
	Maybe         *time.Time        `json:"maybe"`
	ImageID       *uint             `json:"image_id"`
	Raw           []byte            `json:"raw"`
	Tags          []string          `gorm:"serializer:json" json:"tags"`
	Path2         page.Path         `gorm:"type:text" json:"path2"`
}

func (DraftFieldsPage) ContentType() string          { return "draft.DraftFieldsPage" }
func (DraftFieldsPage) AllowedParentTypes() []string { return nil }
func (DraftFieldsPage) AllowedChildTypes() []string  { return nil }
func (DraftFieldsPage) TemplatePath() string         { return "" }

func section(t *testing.T, get func(context.Context, uint) (page.PageInterface, error), id uint) *SectionPage {
	t.Helper()
	p, err := get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p.(*SectionPage)
}

func TestSavingALivePageKeepsItPublished(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	child := mustCreate(t, s, p.GetBasePage(), "child")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	published := section(t, s.GetMaterialized, p.ID)

	p.Title, p.Slug, p.Intro, p.MetaTitle = "Draft title", "draft-slug", "draft intro", "draft meta"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	live := section(t, s.GetMaterialized, p.ID)
	if live.Title != "news" || live.Slug != "news" || live.Path != "root.news" || live.MetaTitle != "" || live.Intro != "intro of news" {
		t.Errorf("the draft reached the live page: %+v", live)
	}
	if !live.UpdatedAt.Equal(published.UpdatedAt) {
		t.Error("the draft changed when the live page was last updated")
	}
	if !live.HasUnpublishedChanges || !p.HasUnpublishedChanges {
		t.Error("the page is not marked as having unpublished changes")
	}
	if got := pathOf(t, s, child.ID); got != "root.news.child" {
		t.Errorf("a draft slug moved the child to %q", got)
	}

	draft := section(t, s.GetDraft, p.ID)
	if draft.Title != "Draft title" || draft.Slug != "draft-slug" || draft.Intro != "draft intro" || draft.MetaTitle != "draft meta" {
		t.Errorf("draft = %+v", draft)
	}
	if !draft.Live || draft.Path != "root.news" {
		t.Errorf("draft lost the state of the page: live %v, path %q", draft.Live, draft.Path)
	}

	if err := s.SavePage(ctx, draft); err != nil {
		t.Fatal(err)
	}
	if again := section(t, s.GetMaterialized, p.ID); !again.HasUnpublishedChanges {
		t.Error("saving the same draft twice marked it as published")
	}

	if err := s.Publish(ctx, draft); err != nil {
		t.Fatal(err)
	}
	live = section(t, s.GetMaterialized, p.ID)
	if live.Title != "Draft title" || live.Intro != "draft intro" || live.Path != "root.draft-slug" || live.HasUnpublishedChanges {
		t.Errorf("after publishing: %+v", live)
	}
	if got := pathOf(t, s, child.ID); got != "root.draft-slug.child" {
		t.Errorf("after publishing the child is at %q", got)
	}
	live.Intro = "written straight after"
	if err := s.Publish(ctx, live); err != nil {
		t.Fatal(err)
	}
	if after := section(t, s.GetDraft, p.ID); after.Intro != "written straight after" {
		t.Errorf("an old draft came back: %q", after.Intro)
	}
}

func TestSavingTheLiveContentDropsTheDraft(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Intro = "changed"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Intro = "intro of news"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if live := section(t, s.GetMaterialized, p.ID); live.HasUnpublishedChanges {
		t.Error("a page saved back to its published content still has unpublished changes")
	}
}

func TestUnpublishKeepsTheDraft(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Title, p.Intro = "Draft title", "draft intro"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Unpublish(ctx, p); err != nil {
		t.Fatal(err)
	}
	draft := section(t, s.GetDraft, p.ID)
	for name, got := range map[string]*SectionPage{"row": section(t, s.GetMaterialized, p.ID), "draft": draft} {
		if got.Live || got.HasUnpublishedChanges || got.Title != "Draft title" || got.Intro != "draft intro" {
			t.Errorf("%s: live %v, unpublished changes %v, title %q, intro %q", name, got.Live, got.HasUnpublishedChanges, got.Title, got.Intro)
		}
	}
	draft.Intro = "edited while offline"
	if err := s.SavePage(ctx, draft); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]*SectionPage{"row": section(t, s.GetMaterialized, p.ID), "draft": section(t, s.GetDraft, p.ID)} {
		if got.Intro != "edited while offline" || got.HasUnpublishedChanges {
			t.Errorf("%s: intro %q, unpublished changes %v", name, got.Intro, got.HasUnpublishedChanges)
		}
	}
}

type numberedPage struct {
	page.BasePage `gorm:"embedded"`
	Number        *string `json:"number" gorm:"uniqueIndex"`
}

func (numberedPage) ContentType() string          { return "shop.Numbered" }
func (numberedPage) TemplatePath() string         { return "" }
func (numberedPage) AllowedParentTypes() []string { return nil }
func (numberedPage) AllowedChildTypes() []string  { return nil }

// Only published numbers count, so another page may have that of the draft by now. The page goes offline all the same.
func TestUnpublishDoesNotAskWhetherTheDraftCouldBePublished(t *testing.T) {
	s, root := newTestStore(t)
	page.RegisterPageType(&numberedPage{})
	if err := page.MigrateExtras(s.DB()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	create := func(slug, number string) *numberedPage {
		t.Helper()
		p := &numberedPage{Number: &number, BasePage: page.BasePage{Title: slug, Slug: slug}}
		if err := errors.Join(s.CreatePage(ctx, root, p), s.Publish(ctx, p)); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := create("a", "one")
	a.Number = new("two")
	if err := s.SavePage(ctx, a); err != nil {
		t.Fatal(err)
	}
	create("b", "two")
	if err := s.Unpublish(ctx, a); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetMaterialized(ctx, a.ID)
	if err != nil || stored.GetBasePage().Live || *stored.(*numberedPage).Number != "one" {
		t.Errorf("the page is %+v, %v", stored, err)
	}
	if draft, err := s.GetDraft(ctx, a.ID); err != nil || *draft.(*numberedPage).Number != "two" {
		t.Errorf("its draft is %+v, %v", draft, err)
	}
}

func TestUnpublishLeavesThePagesBelowWhereTheyAre(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	below := mustCreate(t, s, &p.BasePage, "today")
	for _, one := range []*SectionPage{p, below} {
		if err := s.Publish(ctx, one); err != nil {
			t.Fatal(err)
		}
	}
	p.Slug, p.Intro = "stories", "draft intro"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Unpublish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if draft := section(t, s.GetDraft, p.ID); draft.Slug != "stories" || draft.Intro != "draft intro" {
		t.Errorf("the draft has the slug %q and the intro %q", draft.Slug, draft.Intro)
	}
	if got := section(t, s.GetMaterialized, below.ID); got.Path != "root.news.today" || !got.Live {
		t.Errorf("the page below is at %s, live %v", got.Path, got.Live)
	}
}

func TestDraftSlugIsChecked(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	mustCreate(t, s, root, "taken")
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Slug = "taken"
	if err := s.SavePage(ctx, p); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("saving a taken slug: %v, want ErrSlugTaken", err)
	}

	p.Slug = "free"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Slug = "taken"
	if err := s.Publish(ctx, p); !errors.Is(err, page.ErrSlugTaken) {
		t.Errorf("publishing a taken slug: %v, want ErrSlugTaken", err)
	}
	live := section(t, s.GetMaterialized, p.ID)
	if live.Path != "root.news" || !live.HasUnpublishedChanges {
		t.Errorf("refused publish changed the page: %+v", live)
	}
	p.Slug = "Not A Slug"
	if err := s.Publish(ctx, p); !errors.Is(err, page.ErrInvalidSlug) {
		t.Errorf("publishing an invalid slug: %v, want ErrInvalidSlug", err)
	}
}

func TestMovingAPageKeepsItsDraft(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	target := mustCreate(t, s, root, "target")
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Slug, p.Intro = "draft-slug", "draft intro"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.MovePage(ctx, p.GetBasePage(), target.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	if got := pathOf(t, s, p.ID); got != "root.target.news" {
		t.Errorf("moved to %q", got)
	}
	draft := section(t, s.GetDraft, p.ID)
	if draft.Slug != "draft-slug" || draft.Intro != "draft intro" || p.Slug != "draft-slug" {
		t.Errorf("the move lost the draft: %+v", draft)
	}
}

func TestDraftGivesBackEveryFieldType(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&DraftFieldsPage{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	s := page.NewStore(db)
	ctx := context.Background()
	root, err := s.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2024, 5, 1, 0, 30, 0, 0, time.FixedZone("", 3*3600))
	image := uint(12)
	p := &DraftFieldsPage{When: when, Yes: true}
	p.Title, p.Slug = "Fields", "fields"
	if err := s.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}

	p.When = when.UTC()
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	if p.HasUnpublishedChanges {
		t.Error("the same moment in another time zone counts as a change")
	}

	p.Text, p.Hidden, p.Count, p.Big, p.Small = `<p class="a">5 > 4 & "q"</p>`, "not in the JSON", 0, 1<<62+1, 255
	p.Ratio, p.Yes, p.When, p.Maybe, p.ImageID = 1.25, false, when, &when, &image
	p.Raw, p.Tags, p.Path2, p.OGImageID = []byte{0, 255, 1}, []string{"a", "b"}, "root.x", &image
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft := got.(*DraftFieldsPage)
	if !draft.When.Equal(when) || draft.When.Format(time.RFC3339) != when.Format(time.RFC3339) || draft.Maybe == nil || !draft.Maybe.Equal(when) {
		t.Errorf("times: %v and %v, want %v", draft.When, draft.Maybe, when)
	}
	draft.When, draft.Maybe = p.When, p.Maybe
	draft.BasePage, p.BasePage = page.BasePage{SEOFields: draft.SEOFields}, page.BasePage{SEOFields: p.SEOFields}
	if !reflect.DeepEqual(draft, p) {
		t.Errorf("draft = %+v\nwant    %+v", draft, p)
	}
}
