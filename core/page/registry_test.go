package page_test

import (
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/page"
)

type shortPage struct {
	page.BasePage
	Text string
}

func (shortPage) ContentType() string  { return "tests.ShortPage" }
func (shortPage) TemplatePath() string { return "" }

type misspelt struct{ page.BasePage }

func (misspelt) ContentType() string        { return "tests.Misspelt" }
func (misspelt) TemplatePath() string       { return "" }
func (misspelt) AllowedChildType() []string { return page.NoTypes }

func TestAPageTypeNeedsTwoMethods(t *testing.T) {
	s, root := newTestStore(t)
	page.RegisterPageType(&shortPage{})
	if err := page.MigrateExtras(s.DB()); err != nil {
		t.Fatal(err)
	}
	p := &shortPage{Text: "Short"}
	p.Title, p.Slug = "Short", "short"
	if err := s.CreatePage(t.Context(), root, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMaterialized(t.Context(), p.ID)
	if err != nil || got.(*shortPage).Text != "Short" || got.AllowedParentTypes() != nil || got.AllowedChildTypes() != nil {
		t.Errorf("it is %+v, %v", got, err)
	}
	defer func() {
		if v := recover(); v == nil || !strings.Contains(fmt.Sprint(v), "AllowedChildType, which nobody calls") {
			t.Errorf("a misspelt method: %v", v)
		}
	}()
	page.RegisterPageType(&misspelt{})
}
