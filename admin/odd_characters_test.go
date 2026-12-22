package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
)

func TestCharactersThatCannotBeStored(t *testing.T) {
	env := newEnv(t)
	for _, address := range []string{"snippets/test_authors?q=%00", "pages?flat=true&q=%ff", "audit?action=a%00", "roles/%00", "search?q=%c3%28"} {
		if w := doRaw(t, env, "GET", "/admin/api/"+address, env.admin); w.Code != http.StatusBadRequest {
			t.Errorf("GET %s: %d %s", address, w.Code, w.Body)
		}
	}

	const saved = "/admin/api/snippets/test_authors/1"
	w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "A\x00da \\u0000"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	_, out = doJSON(t, env, "GET", saved, env.admin, nil)
	if got := fieldByName(t, out, "name")["value"]; got != `Ada \u0000` {
		t.Errorf("the name is %q", got)
	}

	home := homePageID(t, env)
	w, out = doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
		"parent": fmt.Sprint(home), "content_type": "test.StreamPage", "title": "Odd", "slug": "odd",
		"body": `[{"id":"1","type":"richtext","value":{"html":"<p>a\u0000b</p>"}}]`,
	})
	if w.Code != http.StatusCreated {
		t.Errorf("a page with a block: %d %v", w.Code, out)
	}
}

func TestOddUploadNames(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	img, err := env.media.UploadImage(ctx, media.Image{Title: "a\x00b\xff", AltText: "\x00", OriginalFilename: "c\x00\xff.jpg"}, strings.NewReader(string(makeJPEG(t, 8, 8))))
	if err != nil {
		t.Fatal(err)
	}
	if img.Title != "ab" || img.AltText != "" || img.OriginalFilename != "c.jpg" {
		t.Errorf("image %q, %q, %q", img.Title, img.AltText, img.OriginalFilename)
	}
	doc, err := env.media.UploadDocument(ctx, media.Document{Title: "a\x00\xff", DownloadFilename: "b\x00.txt"}, strings.NewReader("text"))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "a" || doc.DownloadFilename != "b.txt" {
		t.Errorf("document %q, %q", doc.Title, doc.DownloadFilename)
	}
}
