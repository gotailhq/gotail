package gotail

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/internal/testutil"
)

func TestALinkFollowsItsPage(t *testing.T) {
	env := newStories(t, `{{.Text.HTML}}`)
	add := func(slug, text string) string {
		t.Helper()
		id := env.must(t, "POST", "pages", fmt.Sprintf(`{"parent":"2","content_type":"e2e.StoryPage","title":%q,"slug":%q}`, slug, slug))["id"]
		env.must(t, "PUT", fmt.Sprint("pages/", id), fmt.Sprintf(`{"title":%q,"slug":%q,"text":%q}`, slug, slug, text))
		env.must(t, "POST", fmt.Sprintf("pages/%v/publish", id), "")
		return fmt.Sprint(id)
	}
	times := add("times", "<p>Every hour</p>")
	add("home-story", fmt.Sprintf(`<p>See the <a href="page:%s#winter">times</a>.</p>`, times))
	shows := func(want string) {
		t.Helper()
		if got := strings.TrimSpace(visit(env.app, "/home-story").Body.String()); got != want {
			t.Errorf("the page shows %s, want %s", got, want)
		}
	}
	shows(`<p>See the <a href="/times#winter">times</a>.</p>`)
	env.must(t, "PUT", "pages/"+times, `{"title":"Timetable","slug":"timetable","text":"<p>Every hour</p>"}`)
	env.must(t, "POST", "pages/"+times+"/publish", "")
	shows(`<p>See the <a href="/timetable#winter">times</a>.</p>`)
	env.must(t, "POST", "pages/"+times+"/unpublish", "")
	shows(`<p>See the times.</p>`)
	env.must(t, "POST", "pages/"+times+"/publish", "")
	shows(`<p>See the <a href="/timetable#winter">times</a>.</p>`)
	env.must(t, "DELETE", "pages/"+times, "")
	shows(`<p>See the times.</p>`)

	if found := fmt.Sprint(env.must(t, "GET", "search?q=page", "")["results"]); strings.Contains(found, "home-story") {
		t.Errorf("the search finds a reference: %s", found)
	}
}

type loud struct{ richtext.HTMLBackend }

func (l loud) HTML(ctx context.Context, stored string) (template.HTML, error) {
	out, err := l.HTMLBackend.HTML(ctx, stored)
	return template.HTML(strings.ReplaceAll(string(out), "<p>", `<p class="loud">`)), err
}

func TestAProjectDecidesHowRichTextIsShown(t *testing.T) {
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, RichText: loud{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = app.Close()
		richtext.UseDefaultBackend(nil)
	})
	if got := richtext.RichText("<p>Hi</p><script>x</script>").HTML(); got != `<p class="loud">Hi</p>` {
		t.Errorf("shown as %s", got)
	}
}
