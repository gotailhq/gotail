package page_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// barePage is a minimal page type: it embeds BasePage and has no GetBasePage of its own.
type barePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p barePage) ContentType() string          { return "bare.BarePage" }
func (p barePage) AllowedParentTypes() []string { return nil }
func (p barePage) AllowedChildTypes() []string  { return nil }
func (p barePage) TemplatePath() string         { return "" }

// TestEmbeddedBasePageIsEnough checks that the promoted GetBasePage returns the embedded
// BasePage itself, not a copy.
func TestEmbeddedBasePageIsEnough(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&barePage{})
	t.Cleanup(page.ResetPageTypes)

	inst, err := page.NewPageInstance("bare.BarePage")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := inst.(*barePage)
	if !ok {
		t.Fatalf("NewPageInstance returned %T", inst)
	}

	base := p.GetBasePage()
	if base == nil {
		t.Fatal("the promoted GetBasePage returned nil")
	}
	if base != &p.BasePage {
		t.Fatal("GetBasePage returned a copy, so changes to it would go nowhere")
	}

	base.Title = "Hello"
	base.Slug = "hello"
	if p.Title != "Hello" || p.Slug != "hello" {
		t.Errorf("writing through GetBasePage did not reach the page: %+v", p.BasePage)
	}
	if p.Body != "" {
		t.Errorf("an unsigned field changed: %q", p.Body)
	}
}

func TestBasePageGetBasePageNilSafe(t *testing.T) {
	var b *page.BasePage
	if got := b.GetBasePage(); got != nil {
		t.Errorf("(*BasePage)(nil).GetBasePage() = %v, want nil", got)
	}
}
