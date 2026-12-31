package admin_test

import (
	"bytes"
	"fmt"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/page"
)

// Somebody copies a passage with a picture from the site and pastes it into another text.
func TestAPictureThatIsCopiedFromTheSiteIsTheOneOfTheLibrary(t *testing.T) {
	env := newEnv(t)
	_, home := createTestSite(t, env)
	ask(t, env, "POST", "/admin/api/sites", map[string]string{"hostname": "hub.test", "root_page": home})
	upload(t, env, "/admin/api/media/upload", "pier.png", makePNG(t, 40, 30))
	ask(t, env, "PUT", "/admin/api/media/1", map[string]string{"alt_text": "A pier at dawn"})
	small, err := env.media.MakeRendition(t.Context(), 1, "max-20x20|format-webp")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": home, "content_type": "test.EssayPage", "title": "Essay", "slug": "essay"})["id"])
	save := func(field, value string) string {
		t.Helper()
		vals := formValues(ask(t, env, "GET", path, nil))
		vals[field] = value
		return formValues(ask(t, env, "PUT", path, vals))[field]
	}
	const original, copied, refers = "/media/images/original/pier.png", `<p>Look: <img src="%s%s" alt="The pier" width="20" height="15"></p>`, `<p>Look: <img src="image:1" alt="The pier" width="20"></p>`
	file := env.media.FileURL(small.File)
	for text, want := range map[string]string{
		fmt.Sprintf(copied, "", file):                                          refers,
		fmt.Sprintf(copied, "https://main.test", file):                         refers, // the base URL
		fmt.Sprintf(copied, "http://example.com", file):                        refers, // where the admin is open
		fmt.Sprintf(copied, "http://hub.test:8080", file+"?v=2#x"):             refers, // another site
		`<img src='` + original + `' alt="A pier at dawn" width=40 height=30>`: `<img src="image:1">`,
		`<p>1 &lt; 2 <img src="` + original + `" width="10"> 3</p>`:            `<p>1 &lt; 2 <img src="image:1" width="10"> 3</p>`,
		fmt.Sprintf(copied, "https://other.test", file):                        "",
		`<img src="/media/images/original/other.png">`:                         "",
		`<a href="` + original + `">Large</a> <b>and</b> <img alt>`:            "",
	} {
		if want == "" {
			want = text
		}
		if got := save("free", text); got != want {
			t.Errorf("%s is stored as %s, want %s", text, got, want)
		}
	}
	blocks := func(text string) string {
		return streamBodyJSON(map[string]any{"type": "rich_text", "value": text}, map[string]any{"type": "struct.quote_card", "value": map[string]any{"text": "<p>Quote</p>"}})
	}
	if got := save("body", blocks(fmt.Sprintf(copied, "", file))); !sameJSON(got, blocks(refers)) {
		t.Errorf("the blocks are stored as %s", got)
	}

	upload(t, env, "/admin/api/media/upload", "coast.png", makePNG(t, 2400, 1200))
	inText, err := env.media.MakeRendition(t.Context(), 2, "max-1600x1600|format-webp") // which the site makes for a text
	if err != nil {
		t.Fatal(err)
	}
	if got, want := save("free", fmt.Sprintf(`<img src="%s" alt="" width="1600" height="800">`, env.media.FileURL(inText.File))), `<img src="image:2">`; got != want {
		t.Errorf("a picture from another text is stored as %s, want %s", got, want)
	}

	// The addresses from before its file was replaced are still those of the picture.
	if err := env.db.Model(&media.Image{ID: 1}).Updates(media.Image{Upload: bytes.NewReader(makePNG(t, 60, 60))}).Error; err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		fmt.Sprintf(copied, "", file): refers,
		`<img src="` + original + `" alt="A pier at dawn" width="40" height="30">`: `<img src="image:1" width="40">`,
	} {
		if got := save("free", text); got != want {
			t.Errorf("%s is stored as %s, want %s", text, got, want)
		}
	}

	// A text that is as it was stays like that, and a picture that is deleted has no reference.
	if err := env.db.Table(page.ExtrasTableName("test.EssayPage")).Where("1 = 1").Update("free", fmt.Sprintf(copied, "", file)).Error; err != nil {
		t.Fatal(err)
	}
	if got := save("title", "Essay on piers"); got != "Essay on piers" || formValues(ask(t, env, "GET", path, nil))["free"] != fmt.Sprintf(copied, "", file) {
		t.Error("saving the title has changed a text")
	}
	if err := env.db.Where("id = 1").Delete(&media.Image{}).Error; err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf(copied, "http://main.test", file); save("free", text) != text {
		t.Error("a text refers to a picture that is gone")
	}
}
