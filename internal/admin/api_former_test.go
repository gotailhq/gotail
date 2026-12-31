package admin_test

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/rbac"
)

// give replaces the file of something in the library, and returns the answer.
func give(t *testing.T, env *testEnv, cookie, path, name string, data []byte) (code int, out map[string]any) {
	t.Helper()
	body, contentType := makeMultipart(name, data)
	r := httptest.NewRequest("POST", "/admin/api/"+path+"/file", body)
	r.Header.Set("Content-Type", contentType)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, r)
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return w.Code, out
}

func formerOf(out map[string]any) (rows []map[string]any) {
	for _, row := range out["former"].([]any) {
		rows = append(rows, row.(map[string]any))
	}
	return rows
}

// open asks for a file that nobody gets from the site.
func open(env *testEnv, cookie, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, r)
	return w
}

func TestSomebodyReplacesAPictureAndUsesTheOldOneAgain(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/media/upload", "pier.jpg", makeJPEG(t, 80, 40))
	ask(t, env, "PUT", "/admin/api/media/1", map[string]string{"title": "The pier", "alt_text": "At dawn", "focal_point": "60,20"})
	was := ask(t, env, "GET", "/admin/api/media/1", nil)
	if len(formerOf(was)) != 0 {
		t.Errorf("a new picture had %v before", was["former"])
	}
	code, out := give(t, env, env.admin, "media/1", "pier new.png", makePNG(t, 60, 60))
	now, before := out["image"].(map[string]any), was["image"].(map[string]any)
	if code != http.StatusOK || now["title"] != "The pier" || now["alt_text"] != "At dawn" || now["width"] != 60.0 || now["mime"] != "image/png" || now["file_url"] == before["file_url"] || now["thumb_url"] == before["thumb_url"] {
		t.Errorf("%d: the picture is %v, and was %v", code, now, before)
	}
	if point := formValues(out)["focal_point"]; point != "" {
		t.Errorf("the new picture has the focal point %s of the old one", point)
	}
	if stored := ask(t, env, "GET", "/admin/api/media/1", nil); fmt.Sprint(stored) != fmt.Sprint(out) {
		t.Errorf("the answer is\n%v\nand not\n%v", out, stored)
	}
	former := formerOf(out)
	if len(former) != 1 || former[0]["name"] != "pier.jpg" || former[0]["width"] != 80.0 || former[0]["mime"] != "image/jpeg" || former[0]["by"] != "Admin User" || former[0]["until"] == "" {
		t.Fatalf("the former pictures are %v", former)
	}
	small := open(env, env.editor, former[0]["url"].(string))
	if small.Code != http.StatusOK || small.Header().Get("Content-Type") != "image/webp" || !strings.HasPrefix(small.Body.String(), "RIFF") || !strings.Contains(small.Header().Get("Cache-Control"), "private") {
		t.Errorf("the former picture answers %d, %v", small.Code, small.Header())
	}

	use := former[0]["url"].(string) + "/use"
	out = ask(t, env, "POST", use, nil)
	if now := out["image"].(map[string]any); now["file_url"] != before["file_url"] || now["title"] != "The pier" || formValues(out)["focal_point"] != "60,20" {
		t.Errorf("the picture is %v, with the point %s", now, formValues(out)["focal_point"])
	}
	if former := formerOf(out); len(former) != 1 || former[0]["name"] != "pier new.png" {
		t.Errorf("the former pictures are %v", former)
	}
	if w, out := doJSON(t, env, "POST", use, env.admin, nil); w.Code != http.StatusNotFound || out["error"] != "This file no longer exists." {
		t.Errorf("the same once more: %d %v", w.Code, out)
	}
	rows, _ := auditRows(t, env, env.admin, "per_page=3")
	for i, want := range []string{
		"media.file.restore: Could not bring back an earlier file of image “The pier”", "media.file.restore: Brought back an earlier file of image “The pier”",
		"media.file.replace: Replaced the file of image “The pier”",
	} {
		if got := fmt.Sprintf("%v: %v", rows[i]["action"], rows[i]["summary"]); got != want {
			t.Errorf("the audit log says %s, want %s", got, want)
		}
	}
}

func TestSomebodyReplacesADocument(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/documents/upload", "menu spring.txt", []byte("Fish"))
	code, out := give(t, env, env.admin, "documents/1", "menu summer.txt", []byte("Salad"))
	if doc := out["document"].(map[string]any); code != http.StatusOK || doc["size"] != 5.0 || formValues(out)["download_filename"] != "menu summer.txt" {
		t.Errorf("%d: the document is %v, called %s", code, doc, formValues(out)["download_filename"])
	}
	former := formerOf(out)
	if len(former) != 1 || former[0]["name"] != "menu spring.txt" || former[0]["size"] != 4.0 {
		t.Fatalf("the former files are %v", former)
	}
	file := open(env, env.admin, former[0]["url"].(string))
	if file.Code != http.StatusOK || file.Body.String() != "Fish" || file.Header().Get("Content-Disposition") != `attachment; filename="menu spring.txt"` {
		t.Errorf("the former document answers %d %q, %v", file.Code, file.Body, file.Header())
	}
	if out := ask(t, env, "POST", former[0]["url"].(string)+"/use", nil); formValues(out)["download_filename"] != "menu spring.txt" {
		t.Errorf("the document is called %s", formValues(out)["download_filename"])
	}
}

func TestAChosenFileNameStays(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/documents/upload", "menu.pdf", []byte("%PDF"))
	ask(t, env, "PUT", "/admin/api/documents/1", map[string]string{"download_filename": "Our menu.pdf"})
	for _, file := range []string{"spring.pdf", "summer.pdf", "autumn.pdf"} {
		_, out := give(t, env, env.admin, "documents/1", file, []byte("%PDF"))
		if name, at := formValues(out)["download_filename"], out["document"].(map[string]any)["file_url"]; name != "Our menu.pdf" || at != "/media/documents/"+file {
			t.Errorf("with %s the document is called %s, at %s", file, name, at)
		}
	}
}

// Without a file name a document is called as its title, and a download has the extension of its file in any case.
func TestAnEarlierDocumentHasAName(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/documents/upload", "spring.pdf", []byte("%PDF"))
	for name, want := range map[string][2]string{"": {"The menu", "The menu.pdf"}, "Our menu": {"Our menu", "Our menu.pdf"}, "menu.PDF": {"menu.PDF", "menu.PDF"}} {
		ask(t, env, "PUT", "/admin/api/documents/1", map[string]string{"title": "The menu", "download_filename": name})
		_, out := give(t, env, env.admin, "documents/1", "summer.pdf", []byte("%PDF"))
		last := formerOf(out)[0]
		_, download, err := mime.ParseMediaType(open(env, env.admin, last["url"].(string)).Header().Get("Content-Disposition"))
		if last["name"] != want[0] || download["filename"] != want[1] || err != nil {
			t.Errorf("with the file name %q an earlier file is called %q, and its download %q, %v", name, last["name"], download["filename"], err)
		}
	}
}

func TestWhoMayReplaceAFile(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/media/upload", "pier.jpg", makeJPEG(t, 80, 40))
	upload(t, env, "/admin/api/media/upload", "mole.jpg", makeJPEG(t, 80, 40))
	upload(t, env, "/admin/api/documents/upload", "menu.pdf", []byte("%PDF-1.4"))
	_, out := give(t, env, env.admin, "media/1", "pier.jpg", makeJPEG(t, 60, 60))
	url := formerOf(out)[0]["url"].(string)
	for _, c := range []struct {
		perms           []rbac.Perm
		look, give, use int
	}{
		{[]rbac.Perm{rbac.PermAdminAccess}, http.StatusForbidden, http.StatusForbidden, http.StatusForbidden},
		{[]rbac.Perm{rbac.PermAdminAccess, rbac.PermMediaView}, http.StatusOK, http.StatusForbidden, http.StatusForbidden},
		{[]rbac.Perm{rbac.PermAdminAccess, rbac.PermMediaView, rbac.PermMediaEdit}, http.StatusOK, http.StatusForbidden, http.StatusForbidden},
		{[]rbac.Perm{rbac.PermAdminAccess, rbac.PermMediaView, rbac.PermMediaUpload}, http.StatusOK, http.StatusForbidden, http.StatusForbidden},
		{[]rbac.Perm{rbac.PermAdminAccess, rbac.PermMediaView, rbac.PermMediaEdit, rbac.PermMediaUpload}, http.StatusOK, http.StatusOK, http.StatusOK},
	} {
		setGroup(t, env, "editor@test.dev", c.perms...)
		look := open(env, env.editor, url).Code
		used, _ := doJSON(t, env, "POST", url+"/use", env.editor, nil)
		code, _ := give(t, env, env.editor, "media/2", "mole.jpg", makeJPEG(t, 60, 60))
		if look != c.look || used.Code != c.use || code != c.give {
			t.Errorf("%v: looking %d, using again %d, replacing %d; want %d, %d, %d", c.perms, look, used.Code, code, c.look, c.use, c.give)
		}
	}

	env.setMaxUploadSize(2000)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	for _, c := range []struct {
		path, name string
		data       []byte
		code       int
		says       string
	}{
		{"media/1", "pier.svg", svg, http.StatusBadRequest, "An SVG cannot take the place of a photo."},
		{"media/1", "pier.txt", []byte("hello"), http.StatusBadRequest, "This is not a JPEG, PNG, GIF, WebP or SVG image."},
		{"media/1", "pier.jpg", make([]byte, 3000), http.StatusRequestEntityTooLarge, "File is too large. The limit is 2000 bytes."},
		{"media/99", "pier.jpg", makeJPEG(t, 8, 8), http.StatusNotFound, "This image no longer exists."},
		{"documents/1", "menu.docx", []byte("PK"), http.StatusBadRequest, "Only another PDF file can take the place of this one."},
	} {
		if code, out := give(t, env, env.admin, c.path, c.name, c.data); code != c.code || out["error"] != c.says {
			t.Errorf("%s for %s: %d %v, want %d %s", c.name, c.path, code, out["error"], c.code, c.says)
		}
	}
	// The former file of one picture is not that of another.
	var f media.FormerFile
	if err := env.db.Where("object_id = 1").First(&f).Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fmt.Sprintf("/admin/api/media/2/former/%d", f.ID), fmt.Sprintf("/admin/api/documents/1/former/%d", f.ID), "/admin/api/media/1/former/none"} {
		if code := open(env, env.admin, path).Code; code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, code)
		}
	}
}
