package page_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

type LabelledPage struct {
	page.BasePage
	contentType string
}

func (p LabelledPage) ContentType() string        { return p.contentType }
func (LabelledPage) AllowedParentTypes() []string { return nil }
func (LabelledPage) AllowedChildTypes() []string  { return nil }
func (LabelledPage) TemplatePath() string         { return "" }

type namedPage struct{ LabelledPage }

func (namedPage) DisplayName() string { return "Story" }

func TestTypeLabel(t *testing.T) {
	page.ResetPageTypes()
	t.Cleanup(page.ResetPageTypes)
	for _, contentType := range []string{"blog.IndexPage", "shop.IndexPage", "shop.FAQPage"} {
		page.RegisterPageType(&LabelledPage{contentType: contentType})
	}
	page.RegisterPageType(&namedPage{LabelledPage{contentType: "blog.Article"}})
	for contentType, want := range map[string]string{
		"blog.IndexPage": "Index page (blog)",
		"shop.IndexPage": "Index page (shop)",
		"shop.FAQPage":   "FAQ page",
		"blog.Article":   "Story",
		"gone.OldPage":   "Old page",
	} {
		if got := page.TypeLabel(contentType); got != want {
			t.Errorf("%s is called %q, want %q", contentType, got, want)
		}
	}
}
