package page_test

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

func keep(t *testing.T, s *page.Store, p page.PageInterface, by uint) string {
	t.Helper()
	token, err := s.KeepPreview(context.Background(), p, by, false)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// shown is the title and the intro that a link shows, or "ended".
func shown(t *testing.T, s *page.Store, token string) string {
	t.Helper()
	p, err := s.GetPreview(context.Background(), "section.SectionPage", token)
	if errors.Is(err, page.ErrNotFound) {
		return "ended"
	}
	if err != nil {
		t.Fatal(err)
	}
	return p.GetBasePage().Title + ", " + p.(*SectionPage).Intro
}

func previewRows(t *testing.T, s *page.Store) (tokens []string) {
	t.Helper()
	if err := s.DB().Table("gotail_page_previews").Pluck("token", &tokens).Error; err != nil {
		t.Fatal(err)
	}
	return tokens
}

// age makes the previews older, as if nobody had touched them for so long.
func age(t *testing.T, s *page.Store, by time.Duration, tokens ...string) {
	t.Helper()
	err := s.DB().Table("gotail_page_previews").Where("token IN ?", tokens).UpdateColumn("changed_at", time.Now().UTC().Add(-by)).Error
	if err != nil {
		t.Fatal(err)
	}
}

func TestAPreviewChangesNoPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	ada, yann := section(t, s.GetDraft, p.ID), section(t, s.GetDraft, p.ID)
	ada.Title, ada.Slug, ada.Intro = "Ada types", "not valid!", ""
	link := keep(t, s, ada, 1)
	yann.Title = "Yann types"
	other := keep(t, s, yann, 2)
	if link == other {
		t.Fatal("two accounts have the same link")
	}
	ada.Intro = "more"
	if again := keep(t, s, ada, 1); again != link {
		t.Errorf("the link changed while typing: %s, then %s", link, again)
	}
	for token, want := range map[string]string{link: "Ada types, more", other: "Yann types, intro of news"} {
		if got := shown(t, s, token); got != want {
			t.Errorf("a link shows %q, want %q", got, want)
		}
	}
	for name, get := range map[string]func(context.Context, uint) (page.PageInterface, error){"page": s.GetMaterialized, "draft": s.GetDraft} {
		if got := section(t, get, p.ID); got.Title != "news" || got.Slug != "news" || got.Intro != "intro of news" || got.HasUnpublishedChanges {
			t.Errorf("a preview changed the %s: %+v", name, got)
		}
	}
}

func TestAPreviewHasThePlaceOfItsPage(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p, elsewhere := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "archive")
	link := keep(t, s, p, 1)
	if err := s.MovePage(ctx, p.GetBasePage(), elsewhere.GetBasePage()); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPreview(ctx, "section.SectionPage", link)
	if err != nil || got.GetBasePage().Path != "root.archive.news" {
		t.Errorf("after a move the preview is %+v, %v", got, err)
	}
}

func TestPublishingEndsEveryLink(t *testing.T) {
	ctx := context.Background()
	for name, publish := range map[string]func(s *page.Store, p page.PageInterface) error{
		"publish": func(s *page.Store, p page.PageInterface) error { return s.PublishBy(ctx, p, 1) },
		"approve": func(s *page.Store, p page.PageInterface) error {
			return errors.Join(s.Submit(ctx, p, 1, ""), s.Approve(ctx, p, 2))
		},
	} {
		s, root := newTestStore(t)
		p, other := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "other")
		links := []string{keep(t, s, p, 1), keep(t, s, p, 2)}
		stays := keep(t, s, other, 1)
		if err := s.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
		if got := shown(t, s, links[0]); got != "news, intro of news" {
			t.Errorf("%s: after saving a draft the link shows %q", name, got)
		}
		if err := publish(s, p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		next := section(t, s.GetDraft, p.ID)
		next.Title = "Secret"
		fresh := keep(t, s, next, 1)
		for _, link := range links {
			if got := shown(t, s, link); got != "ended" || link == fresh {
				t.Errorf("%s: an old link shows %q", name, got)
			}
		}
		if got := shown(t, s, fresh); got != "Secret, intro of news" {
			t.Errorf("%s: the new link shows %q", name, got)
		}
		if got := shown(t, s, stays); got != "other, intro of other" {
			t.Errorf("%s: the link of another page shows %q", name, got)
		}
	}
}

func TestDeletingAPageEndsTheLinksBelowIt(t *testing.T) {
	s, root := newTestStore(t)
	p := mustCreate(t, s, root, "news")
	child, other := mustCreate(t, s, p.GetBasePage(), "child"), mustCreate(t, s, root, "other")
	links := []string{keep(t, s, p, 1), keep(t, s, child, 1)}
	stays := keep(t, s, other, 1)
	if err := s.DeletePage(context.Background(), p.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	for _, link := range links {
		if got := shown(t, s, link); got != "ended" {
			t.Errorf("the link to a deleted page shows %q", got)
		}
	}
	if left := previewRows(t, s); !slices.Equal(left, []string{stays}) {
		t.Errorf("left in the table: %v, want only %s", left, stays)
	}
}

func TestALinkEndsADayAfterTheLastEdit(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p, other := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "other")
	link, second := keep(t, s, p, 1), keep(t, s, other, 1)

	age(t, s, 23*time.Hour, link)
	if got := shown(t, s, link); got != "news, intro of news" {
		t.Errorf("after 23 hours the link shows %q", got)
	}
	p.Title = "Edited"
	if again := keep(t, s, p, 1); again != link {
		t.Error("an edit within a day gave another link")
	}
	age(t, s, 23*time.Hour, link)
	if got := shown(t, s, link); got != "Edited, intro of news" {
		t.Errorf("23 hours after the last edit the link shows %q", got)
	}

	age(t, s, 25*time.Hour, link, second)
	if got := shown(t, s, link); got != "ended" {
		t.Errorf("after 25 hours the link shows %q", got)
	}
	if err := s.UpdatePreview(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, s, link); got != "ended" {
		t.Errorf("saving brought an old link back: %q", got)
	}
	p.Title = "Secret"
	fresh := keep(t, s, p, 1)
	if got := shown(t, s, link); got != "ended" || fresh == link {
		t.Errorf("a later edit brought an old link back: %q", got)
	}
	if left := previewRows(t, s); !slices.Equal(left, []string{fresh}) {
		t.Errorf("left in the table: %v, want only %s", left, fresh)
	}
}

// Only an edit prolongs a link, or giving it away. Otherwise somebody who opens the page every
// day would keep it alive for ever.
func TestLookingAtAPageDoesNotProlongItsLink(t *testing.T) {
	s, root := newTestStore(t)
	p := mustCreate(t, s, root, "news")
	share := func() string {
		token, err := s.KeepPreview(context.Background(), p, 1, true)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	for name, step := range map[string]struct {
		do   func() string
		want bool // the link is still good two hours later
	}{
		"looking": {func() string { return keep(t, s, p, 1) }, false},
		"editing": {func() string { p.Title += "!"; return keep(t, s, p, 1) }, true},
		"sharing": {share, true},
	} {
		link := share()
		age(t, s, 23*time.Hour, link)
		if again := step.do(); again != link {
			t.Errorf("%s gave another link", name)
		}
		var changed time.Time
		if err := s.DB().Table("gotail_page_previews").Select("changed_at").Where("token = ?", link).Scan(&changed).Error; err != nil {
			t.Fatal(err)
		}
		age(t, s, time.Since(changed)+2*time.Hour, link)
		if good := shown(t, s, link) != "ended"; good != step.want {
			t.Errorf("%s after 23 hours: the link is good after 25: %v, want %v", name, good, step.want)
		}
	}
}

func TestEndingTheLinksOfAnAccount(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p, q := mustCreate(t, s, root, "news"), mustCreate(t, s, root, "other")
	one, two, theirs := keep(t, s, p, 1), keep(t, s, q, 1), keep(t, s, p, 2)
	states := func() string {
		out := ""
		for _, link := range []string{one, two, theirs} {
			out += map[bool]string{true: "-", false: "+"}[shown(t, s, link) == "ended"]
		}
		return out
	}
	if err := s.EndPreviews(ctx, 1, p.ID); err != nil || states() != "-++" {
		t.Errorf("ending the link to one page gives %s, %v", states(), err)
	}
	if err := s.EndPreviews(ctx, 1); err != nil || states() != "--+" {
		t.Errorf("ending all links of an account gives %s, %v", states(), err)
	}
}

func TestSavingUpdatesOnlyTheOwnLink(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	if err := s.UpdatePreview(ctx, p, 1); err != nil || len(previewRows(t, s)) > 0 {
		t.Errorf("saving made a link that nobody asked for: %v", err)
	}
	mine, theirs := keep(t, s, p, 1), keep(t, s, p, 2)
	p.Title = "Saved"
	if err := s.UpdatePreview(ctx, p, 1); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, s, mine) + "; " + shown(t, s, theirs); got != "Saved, intro of news; news, intro of news" {
		t.Errorf("the two links show %q", got)
	}
}

func TestOnlyTheRightLinkFindsAPreview(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	link := keep(t, s, mustCreate(t, s, root, "news"), 1)
	for _, asked := range [][2]string{
		{"blog.BlogPostPage", link}, {"", link}, {"section.SectionPage", ""}, {"section.SectionPage", link[:35]},
		{"section.SectionPage", "00000000-0000-4000-8000-000000000000"}, {"section.SectionPage", "x\x00\xff'--"},
		{"section.SectionPage", strings.Repeat("a", 1<<20)},
	} {
		if p, err := s.GetPreview(ctx, asked[0], asked[1]); !errors.Is(err, page.ErrNotFound) {
			t.Errorf("%.60q gives %v, %v", asked, p, err)
		}
	}
}

func TestTwoWindowsAtOnceShareALink(t *testing.T) {
	s, root := newTestStore(t)
	p := mustCreate(t, s, root, "news")
	links := make([]string, 16)
	var wg sync.WaitGroup
	for i := range links {
		wg.Go(func() { links[i], _ = s.KeepPreview(context.Background(), p, uint(i%2+1), false) })
	}
	wg.Wait()
	for i, link := range links {
		if link == "" || link != links[i%2] {
			t.Errorf("the windows of the accounts got %v", links)
			break
		}
	}
}

func TestGORMFindsAPreview(t *testing.T) {
	s, root := newTestStore(t)
	ctx := context.Background()
	p := mustCreate(t, s, root, "news")
	mustCreate(t, s, root, "other")
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Title, p.Intro = "Typed", ""
	link := keep(t, s, p, 1)
	rootLink := keep(t, s, &RootPage{BasePage: *root}, 1)

	db := s.DB()
	var found SectionPage
	if err := db.Scopes(page.Preview(link)).First(&found).Error; err == nil || !strings.Contains(err.Error(), "gotail.New") {
		t.Errorf("a database that cannot read page types gives %v", err)
	}
	if err := page.ReadTypes(db); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func(q *gorm.DB) ([]SectionPage, error){
		"First": func(q *gorm.DB) (all []SectionPage, err error) {
			var one SectionPage
			err = q.First(&one).Error
			return []SectionPage{one}, err
		},
		"Find": func(q *gorm.DB) (all []SectionPage, err error) { return all, q.Where("live").Find(&all).Error },
		"pointers": func(q *gorm.DB) (all []SectionPage, err error) {
			var them []*SectionPage
			err = q.Order("title").Limit(5).Find(&them).Error
			for _, one := range them {
				all = append(all, *one)
			}
			return all, err
		},
		"a transaction": func(q *gorm.DB) (all []SectionPage, err error) {
			err = db.Transaction(func(tx *gorm.DB) error { return tx.Scopes(page.Preview(link)).Find(&all).Error })
			return all, err
		},
	} {
		got, err := read(db.Scopes(page.Preview(link)))
		if err != nil || len(got) != 1 || got[0].ID != p.ID || got[0].Title != "Typed" || got[0].Intro != "" || !got[0].Live || !got[0].IsPreview() {
			t.Errorf("%s gives %+v, %v", name, got, err)
		}
	}
	var n int64
	if err := db.Model(&SectionPage{}).Scopes(page.Preview(link)).Count(&n).Error; err != nil || n != 1 {
		t.Errorf("Count gives %d, %v", n, err)
	}
	var top RootPage
	if err := db.Scopes(page.Preview(rootLink)).First(&top).Error; err != nil || top.ID != root.ID || !top.IsPreview() {
		t.Errorf("a type without fields of its own gives %+v, %v", top, err)
	}
	var (
		title  struct{ Title string }
		titles []string
		number int64
		base   page.BasePage
		card   struct {
			SectionPage
			Label string `gorm:"-"`
		}
		view = db.Table(page.ViewName("section.SectionPage"))
	)
	preview := page.Preview(link)
	for name, err := range map[string]error{
		"Scan":              db.Model(&SectionPage{}).Scopes(preview).Scan(&title).Error,
		"Find":              db.Model(&SectionPage{}).Scopes(preview).Find(&title).Error,
		"Pluck":             db.Model(&SectionPage{}).Scopes(preview).Pluck("title", &titles).Error,
		"Pluck of a number": db.Model(&SectionPage{}).Scopes(preview).Pluck("id", &number).Error,
		"Select":            db.Scopes(preview).Select("title").Find(&[]SectionPage{}).Error,
		"a view":            view.Scopes(preview).Find(&title).Error,
		"BasePage":          db.Scopes(preview).First(&base).Error,
		"another record":    db.Scopes(preview).First(&page.Site{}).Error,
		"a type around it":  db.Scopes(preview).First(&card).Error,
	} {
		if err == nil || !strings.Contains(err.Error(), "needs a registered page type") {
			t.Errorf("%s would read what is saved: %v", name, err)
		}
	}
	var stored SectionPage
	if err := db.First(&stored, p.ID).Error; err != nil || stored.Title != "news" || stored.IsPreview() {
		t.Errorf("a query without the scope gives %+v, %v", stored, err)
	}

	nothing := func(when, token string, into page.PageInterface) {
		t.Helper()
		if err := db.Scopes(page.Preview(token)).First(into).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("%s: %v, and %+v", when, err, into)
		}
	}
	nothing("another type", link, &BlogPostPage{})
	nothing("no token", "", &SectionPage{})
	nothing("a made-up token", "x\x00\xff", &SectionPage{})
	age(t, s, 25*time.Hour, link)
	nothing("after a day", link, &SectionPage{})
	link = keep(t, s, p, 1)
	if err := s.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	nothing("after publishing", link, &SectionPage{})
}

type writer struct {
	ID   uint
	Name string
}

// serial has a writer and a page of its own type, as GORM knows them.
type serial struct {
	page.BasePage
	Summary  string
	WriterID *uint
	Writer   *writer
	SequelID *uint
	Sequel   *serial
}

func (serial) ContentType() string          { return "test.Serial" }
func (serial) AllowedParentTypes() []string { return nil }
func (serial) AllowedChildTypes() []string  { return nil }
func (serial) TemplatePath() string         { return "" }

func TestAPreviewWithWhatBelongsToIt(t *testing.T) {
	registerTestTypes(t)
	page.RegisterPageType(&serial{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &writer{})
	if err := errors.Join(page.MigrateExtras(db), page.ReadTypes(db), db.Create(&[]writer{{Name: "Ada"}, {Name: "Yann"}}).Error); err != nil {
		t.Fatal(err)
	}
	s, ctx := page.NewStore(db), context.Background()
	root, err := s.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ada, yann := uint(1), uint(2)
	sequel := &serial{Summary: "the sequel", WriterID: &ada}
	sequel.Title, sequel.Slug = "Sequel", "sequel"
	first := &serial{Summary: "saved", WriterID: &ada}
	first.Title, first.Slug = "First", "first"
	for _, p := range []*serial{sequel, first} {
		if err := s.CreatePage(ctx, root, p); err != nil {
			t.Fatal(err)
		}
	}
	first.Title, first.Summary, first.WriterID, first.SequelID = "Typed", "typed", &yann, &sequel.ID
	preview := page.Preview(keep(t, s, first, 1))

	var got serial
	if err := db.Scopes(preview).Preload("Writer").Preload("Sequel").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Title != "Typed" || got.Summary != "typed" || got.Writer == nil || got.Writer.Name != "Yann" {
		t.Errorf("the preview is %+v by %+v", got, got.Writer)
	}
	if got.Sequel == nil || got.Sequel.Title != "Sequel" || got.Sequel.Summary != "the sequel" {
		t.Errorf("the page that is loaded with it is %+v", got.Sequel)
	}
	for _, name := range []string{"Writer", "Writer.Town"} {
		if err := db.Scopes(preview).Joins(name).First(&serial{}).Error; err == nil || !strings.Contains(err.Error(), `Preload("`+name+`")`) {
			t.Errorf("Joins(%q) would read what belongs to the saved page: %v", name, err)
		}
	}
	var both []serial
	if err := db.Where("title = ?", "Sequel").Or("title = ?", "First").Scopes(preview).Order("id").Find(&both).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range both {
		if typed := p.Title == "Typed"; typed != (p.ID == first.ID) {
			t.Errorf("the page %d has the content of the preview: %v", p.ID, typed)
		}
	}
}

func TestPreviewLink(t *testing.T) {
	for from, want := range map[string]string{
		"/news":                         "/news?content_type=blog.Post&token=T",
		"http://localhost:3000/preview": "http://localhost:3000/preview?content_type=blog.Post&token=T",
		"https://a.test/?lang=de#/show": "https://a.test/?content_type=blog.Post&lang=de&token=T#/show",
	} {
		to, _ := url.Parse(from)
		link := page.PreviewLink(*to, "blog.Post", "T")
		if link != want || to.String() != from {
			t.Errorf("%s gives %s, want %s", from, link, want)
		}
		back, _ := url.Parse(link)
		if contentType, token, ok := page.PreviewAsked(back); contentType != "blog.Post" || token != "T" || !ok {
			t.Errorf("%s is read as %q %q %v", link, contentType, token, ok)
		}
	}
	for _, other := range []string{"/news", "/news?token=T", "/news?content_type=blog.Post", "/news?content_type=&token="} {
		at, _ := url.Parse(other)
		if _, _, ok := page.PreviewAsked(at); ok {
			t.Errorf("%s is taken for a preview", other)
		}
	}
}
