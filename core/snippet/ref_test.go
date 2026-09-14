package snippet

import (
	"context"
	"html/template"
	"testing"

	"github.com/gotailhq/gotail/core/streamfield"
)

type testRefSnippet struct{}

func (testRefSnippet) TableName() string            { return "test_ref_snippets" }
func (testRefSnippet) DisplayName() string          { return "Test Refs" }
func (testRefSnippet) ListFields() []string         { return nil }
func (testRefSnippet) SearchFields() []string       { return nil }
func (testRefSnippet) EditFields() []FieldGroup     { return nil }
func (testRefSnippet) Meta() SnippetMeta            { return SnippetMeta{} }
func (testRefSnippet) Defaults() map[string]any     { return nil }

func TestRefTableAndID(t *testing.T) {
	r := Ref[testRefSnippet](4)
	if r.ID() != 4 {
		t.Errorf("ID = %d, want 4", r.ID())
	}
	if r.SnippetTable() != "test_ref_snippets" {
		t.Errorf("SnippetTable = %q, want the table name", r.SnippetTable())
	}
}

func TestRefHTML(t *testing.T) {
	streamfield.SetDefaultResolvers(streamfield.DefaultResolvers{
		Snippet: func(_ context.Context, typ string, id uint) (template.HTML, error) {
			if typ != "test_ref_snippets" || id != 4 {
				return "", context.Canceled
			}
			return template.HTML(`<span class="snippet"><strong>Ada</strong></span>`), nil
		},
	})
	defer streamfield.ResetDefaultResolvers()

	if got := Ref[testRefSnippet](4).HTML(); got != `<span class="snippet"><strong>Ada</strong></span>` {
		t.Errorf("Ref.HTML = %v", got)
	}
	if got := Ref[testRefSnippet](0).HTML(); got != "" {
		t.Errorf("zero Ref should render empty, got %v", got)
	}
}
