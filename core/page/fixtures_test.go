package page_test

import (
	"context"
	"testing"
	"time"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/internal/testutil"
)

// RootPage is the root node type used in tests.
type RootPage struct {
	page.BasePage `gorm:"embedded"`
}

func (RootPage) ContentType() string            { return "root.RootPage" }
func (p RootPage) AllowedParentTypes() []string { return nil }
func (p RootPage) AllowedChildTypes() []string  { return nil } // any type may be a top-level page
func (p *RootPage) GetBasePage() *page.BasePage { return &p.BasePage }
func (p RootPage) TemplatePath() string         { return "" }

// SectionPage is a container page that can hold sections or blog posts.
type SectionPage struct {
	page.BasePage `gorm:"embedded"`
	Intro         string `gorm:"type:text" json:"intro"`
}

func (SectionPage) ContentType() string { return "section.SectionPage" }
func (p SectionPage) AllowedParentTypes() []string {
	return []string{"root.RootPage", "section.SectionPage"}
}
func (p SectionPage) AllowedChildTypes() []string {
	return []string{"section.SectionPage", "blog.BlogPostPage"}
}
func (p *SectionPage) GetBasePage() *page.BasePage { return &p.BasePage }
func (p SectionPage) TemplatePath() string         { return "" }

// BlogPostPage is a leaf page with content-type-specific fields, used to test
// single-table-inheritance extras encoding.
type BlogPostPage struct {
	page.BasePage `gorm:"embedded"`
	Date          time.Time `json:"date"`
	Excerpt       string    `gorm:"type:text" json:"excerpt"`
	AuthorID      uint      `json:"author_id"`
}

func (BlogPostPage) ContentType() string { return "blog.BlogPostPage" }
func (p BlogPostPage) AllowedParentTypes() []string {
	return []string{"section.SectionPage"}
}
func (p BlogPostPage) AllowedChildTypes() []string  { return nil }
func (p *BlogPostPage) GetBasePage() *page.BasePage { return &p.BasePage }
func (p BlogPostPage) TemplatePath() string         { return "" }

// registerTestTypes resets the registry and registers the test page types.
func registerTestTypes(t *testing.T) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&RootPage{})
	page.RegisterPageType(&SectionPage{})
	page.RegisterPageType(&BlogPostPage{})
}

// newTestStore sets up a fresh DB with the abstract root page and returns it.
func newTestStore(t *testing.T) (*page.Store, *page.BasePage) {
	t.Helper()
	registerTestTypes(t)
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	s := page.NewStore(db)
	root, err := s.EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatalf("EnsureAbstractRoot: %v", err)
	}
	return s, root
}
