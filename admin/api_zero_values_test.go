package admin_test

import (
	"net/http"
	"testing"

	"github.com/gotailhq/gotail/core/snippet"
)

// shelf has columns whose default differs from the zero value.
type shelf struct {
	ID    uint     `gorm:"primarykey" json:"id"`
	Name  string   `json:"name"`
	Open  bool     `json:"open" gorm:"default:true"`
	Stars int      `json:"stars" gorm:"default:5"`
	Width *float64 `json:"width" gorm:"default:1.5"`
}

func (shelf) TableName() string                { return "test_shelves" }
func (shelf) DisplayName() string              { return "Shelves" }
func (shelf) ListFields() []string             { return []string{"Name"} }
func (shelf) SearchFields() []string           { return nil }
func (shelf) EditFields() []snippet.FieldGroup { return nil }
func (shelf) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (shelf) Defaults() map[string]any         { return nil }

func TestAnUntickedBoxIsStoredAsUnticked(t *testing.T) {
	env := newEnv(t)
	body := map[string]string{"name": "Top", "open": "", "stars": "0", "width": ""}
	if w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_shelves", env.admin, body); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	var got shelf
	if err := env.db.First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Name != "Top" || got.Open || got.Stars != 0 || got.Width != nil {
		t.Errorf("stored %+v, want what the form sent", got)
	}
	if saveFields(t, env, map[string]string{"listed": ""}).Listed {
		t.Error("the unticked box of a setting is stored as ticked")
	}
}
