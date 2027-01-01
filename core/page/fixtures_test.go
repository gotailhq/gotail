package page_test

import (
	"context"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// RootPage is the root node type used in tests.
type RootPage struct {
	page.BasePage `gorm:"embedded"`
}

func (RootPage) ContentType() string            { return "root.RootPage" }
func (p RootPage) AllowedParentTypes() []string { return nil }
func (p RootPage) AllowedChildTypes() []string  { return nil } // any type may be a top-level page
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
func (p SectionPage) TemplatePath() string { return "" }

// BlogPostPage has fields of its own and is allowed only under a section.
type BlogPostPage struct {
	page.BasePage `gorm:"embedded"`
	Date          time.Time `json:"date" gotail:"date"`
	Excerpt       string    `gorm:"type:text" json:"excerpt"`
	AuthorID      uint      `json:"author_id"`
}

func (BlogPostPage) ContentType() string { return "blog.BlogPostPage" }
func (p BlogPostPage) AllowedParentTypes() []string {
	return []string{"section.SectionPage"}
}
func (p BlogPostPage) AllowedChildTypes() []string { return nil }
func (p BlogPostPage) TemplatePath() string        { return "" }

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
	trash.UseDefault(true)
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}, &versioning.Revision{}, &search.ContentIndex{}, &trash.Entry{})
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

func childrenOf(ctx context.Context, s *page.Store, p *page.BasePage) (found []page.BasePage, err error) {
	return found, s.DB().WithContext(ctx).Scopes(p.Below).Where("depth = ?", p.Path.Depth()+1).Order("sort_order, id").Find(&found).Error
}

func liveChildrenOf(ctx context.Context, s *page.Store, p *page.BasePage) (found []page.BasePage, err error) {
	return found, s.DB().WithContext(ctx).Scopes(p.Below).Where("depth = ? AND live", p.Path.Depth()+1).Order("sort_order, id").Find(&found).Error
}
