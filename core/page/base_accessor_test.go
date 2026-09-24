package page_test

import (
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// barePage embeds BasePage and declares nothing else: no GetBasePage accessor.
// It is what a page type now looks like — the embedding provides the accessor,
// and the page type only answers the four questions the framework asks.
type barePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body"`
}

func (p barePage) ContentType() string          { return "bare.BarePage" }
func (p barePage) AllowedParentTypes() []string { return nil }
func (p barePage) AllowedChildTypes() []string  { return nil }
func (p barePage) TemplatePath() string         { return "" }

// TestEmbeddedBasePageIsEnough pins down that a page type needs no accessor
// method: embedding BasePage promotes GetBasePage to the pointer type, and the
// promoted method returns the embedded BasePage itself rather than a copy —
// which is what every caller mutates (CreatePage sets Id and Path on it).
func TestEmbeddedBasePageIsEnough(t *testing.T) {
	// Compile-time: registering a bare type has to work.
	page.ResetPageTypes()
	page.RegisterPageType(&barePage{})
	t.Cleanup(page.ResetPageTypes)

	// And the framework can reach the base fields through the interface.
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

	// Writing through the interface reaches the page's own fields.
	base.Title = "Hello"
	base.Slug = "hello"
	if p.Title != "Hello" || p.Slug != "hello" {
		t.Errorf("writing through GetBasePage did not reach the page: %+v", p.BasePage)
	}
	if p.Body != "" {
		t.Errorf("an unsigned field changed: %q", p.Body)
	}
}

// TestBasePageGetBasePageNilSafe covers the promotion detail that matters
// inside the embedded type: unlike the hand-written accessor it replaces,
// BasePage.GetBasePage cannot dereference a nil pointer.
func TestBasePageGetBasePageNilSafe(t *testing.T) {
	var b *page.BasePage
	if got := b.GetBasePage(); got != nil {
		t.Errorf("(*BasePage)(nil).GetBasePage() = %v, want nil", got)
	}
}
