package admin_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
)

// The hooks are shared by every test, so these only answer to titles of their own.
func TestBeforeSaveRefusesEveryKindOfSave(t *testing.T) {
	env := newEnv(t)
	hooks.BeforeSave(func(_ context.Context, m any) error {
		name := ""
		switch v := m.(type) {
		case *media.Image:
			name = v.Title
		case *media.Document:
			name = v.Title
		case *auth.User:
			name = v.FirstName
		case *author:
			name = v.Name
		}
		if name == "refuse-me" {
			return errors.New("Not this one.")
		}
		return nil
	})

	upload(t, env, "/admin/api/media/upload", "photo.png", makePNG(t, 8, 8))
	upload(t, env, "/admin/api/documents/upload", "notes.txt", []byte("notes"))
	for _, c := range []struct {
		method, path string
		body         map[string]string
	}{
		{"PUT", "/admin/api/media/1", map[string]string{"title": "refuse-me"}},
		{"PUT", "/admin/api/documents/1", map[string]string{"title": "refuse-me"}},
		{"POST", "/admin/api/snippets/test_authors", map[string]string{"name": "refuse-me"}},
		{"POST", "/admin/api/users", map[string]string{"email": "no@test.dev", "password": "secret-123", "first_name": "refuse-me"}},
	} {
		w, out := doJSON(t, env, c.method, c.path, env.admin, c.body)
		if w.Code != http.StatusUnprocessableEntity || out["error"] != "Not this one." {
			t.Errorf("%s %s = %d %v, want the reason of the hook", c.method, c.path, w.Code, out)
		}
	}
	for column, model := range map[string]any{"title": &media.Image{}, "TITLE": &media.Document{}, "first_name": &auth.User{}, "name": &author{}} {
		var n int64
		if err := env.db.Model(model).Where(column+" = ?", "refuse-me").Count(&n).Error; err != nil || n != 0 {
			t.Errorf("%T: %d refused rows are stored (%v)", model, n, err)
		}
	}
}

// Its fields are of every kind, so that none of them looks changed by itself.
func TestPublishingWhatIsSavedAsksBeforeSaveOnlyOnce(t *testing.T) {
	env := newEnv(t)
	asked := 0
	hooks.BeforeSave(func(_ context.Context, p *concertPage) error {
		if p.Slug == "asked" {
			asked++
		}
		return nil
	})
	path := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ConcertPage", "title": "Concert", "slug": "asked"})["id"])
	for i, publish := range []func(){
		func() { ask(t, env, "POST", path+"/publish", nil) },
		func() {
			bulk(t, env, env.admin, "publish", []uint{mustID(t, strings.TrimPrefix(path, "/admin/api/pages/"))}, nil)
		},
	} {
		ask(t, env, "PUT", path, map[string]string{
			"title": "Concert", "slug": "asked", "text": fmt.Sprint("Text ", i), "plan": `{"rows": 4, "aisles": [1, 2]}`, "extra": "", "seats": "7", "price": "12.10", "sold": "1",
			"starts": "2026-03-14T19:30:00", "day": "2026-03-14", "doors": "18:15", "cover": "3", "maker": "1", "no_index": "1", "og_image_id": "2",
			"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": "<p>One & two</p>"}, map[string]any{"type": "integer", "value": 5})})
		publish()
		if saved := ask(t, env, "GET", path, nil)["page"].(map[string]any); saved["live"] != true || saved["has_unpublished_changes"] == true || asked != i+2 {
			t.Errorf("after publishing it %d times BeforeSave was asked %d times, and the page is %v", i+1, asked, saved)
		}
	}
}

func TestUploadIsSavedOnceWithItsAltText(t *testing.T) {
	env := newEnv(t)
	hooks.BeforeSave(func(_ context.Context, img *media.Image) error {
		if img.Title == "needs-alt" && img.AltText == "" {
			return errors.New("Describe the image first.")
		}
		return nil
	})
	for alt, want := range map[string]int{"": http.StatusUnprocessableEntity, "A red square": http.StatusCreated} {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		_ = form.WriteField("title", "needs-alt")
		_ = form.WriteField("alt_text", alt)
		file, _ := form.CreateFormFile("file", "square.png")
		_, _ = file.Write(makePNG(t, 8, 8))
		_ = form.Close()
		req := httptest.NewRequest("POST", "/admin/api/media/upload", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
		w := httptest.NewRecorder()
		env.server.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("alt text %q: %d %s, want %d", alt, w.Code, w.Body.String(), want)
		}
	}
}

func TestAfterDeleteHearsDocuments(t *testing.T) {
	env := newEnv(t)
	var heard []string
	hooks.AfterDelete(func(_ context.Context, d *media.Document) error {
		if d.Title == "goodbye.txt" {
			heard = append(heard, d.Title)
		}
		return nil
	})
	upload(t, env, "/admin/api/documents/upload", "goodbye.txt", []byte("notes"))
	if w, out := doJSON(t, env, "DELETE", "/admin/api/documents/1", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %v", w.Code, out)
	}
	if fmt.Sprint(heard) != "[goodbye.txt]" {
		t.Errorf("the handler heard %v", heard)
	}
}
