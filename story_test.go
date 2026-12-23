package gotail

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
)

var storyTemplate string

type storyPage struct {
	page.BasePage
	Text  richtext.RichText `json:"text"`
	Cover media.ImageRef    `json:"cover"`
}

func (storyPage) ContentType() string          { return "e2e.StoryPage" }
func (storyPage) AllowedParentTypes() []string { return nil }
func (storyPage) AllowedChildTypes() []string  { return nil }
func (storyPage) TemplatePath() string         { return storyTemplate }

func newStories(t *testing.T, template string) *searchEnv {
	t.Helper()
	storyTemplate = filepath.Join(t.TempDir(), "story.html")
	if err := os.WriteFile(storyTemplate, []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	return newSearchEnv(t, &storyPage{})
}

func TestVisitorsSeeAChangeOfTheLibraryAtOnce(t *testing.T) {
	env := newStories(t, `{{.Cover.HTML}}`)
	if err := env.app.db.Create(&media.Image{Title: "Crane", File: "crane.png", AltText: "A crane"}).Error; err != nil {
		t.Fatal(err)
	}
	env.must(t, "POST", "pages", `{"parent":"2","content_type":"e2e.StoryPage","title":"Story","slug":"story"}`)
	env.must(t, "PUT", "pages/3", `{"title":"Story","slug":"story","text":"x","cover":"1"}`)
	env.must(t, "POST", "pages/3/publish", "")
	for _, alt := range []string{"A crane", "A crane at dawn"} {
		env.must(t, "PUT", "media/1", fmt.Sprintf(`{"title":"Crane","alt_text":%q}`, alt))
		if got, want := visit(env.app, "/story").Body.String(), fmt.Sprintf(`<img src="/media/crane.png" alt="%s">`, alt); got != want {
			t.Errorf("the page shows %s, want %s", got, want)
		}
	}
}
