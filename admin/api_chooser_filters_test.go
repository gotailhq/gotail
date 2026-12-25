package admin_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/page"
)

func TestChooserListFilters(t *testing.T) {
	env := newEnv(t)

	upload(t, env, "/admin/api/media/upload", "photo.jpg", makeJPEG(t, 8, 8))
	upload(t, env, "/admin/api/media/upload", "logo.png", makePNG(t, 8, 8))

	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"logo.png", "photo.jpg"}},
		{"?formats=jpeg", []string{"photo.jpg"}},
		// The second spelling of a format selects the same files.
		{"?formats=jpg", []string{"photo.jpg"}},
		{"?formats=PNG", []string{"logo.png"}},
		{"?formats=png,jpeg", []string{"logo.png", "photo.jpg"}},
		{"?formats=svg", nil},
		{"?formats=nonsense", nil},
		{"?formats=jpeg&q=logo", nil},
	} {
		got, total := listTitles(t, env, "/admin/api/media"+c.query, "images")
		if fmt.Sprint(got) != fmt.Sprint(c.want) || total != len(c.want) {
			t.Errorf("media%s = %v (total %d), want %v", c.query, got, total, c.want)
		}
	}

	upload(t, env, "/admin/api/documents/upload", "annual-report.pdf", []byte("%PDF-1.4 fake document bytes"))
	upload(t, env, "/admin/api/documents/upload", "meeting-notes.txt", []byte("plain text notes"))
	for _, name := range []string{"tales.EPUB", "backup.tar", "backup.tar.gz", "scan.tif"} {
		upload(t, env, "/admin/api/documents/upload", name, []byte("the content of "+name))
	}

	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"scan.tif", "backup.tar.gz", "backup.tar", "tales.EPUB", "meeting-notes.txt", "annual-report.pdf"}},
		{"?formats=pdf", []string{"annual-report.pdf"}},
		{"?formats=txt", []string{"meeting-notes.txt"}},
		{"?formats=docx", nil},
		{"?formats=nonsense", nil},
		// Any extension will do, also one that has no type of its own.
		{"?formats=epub", []string{"tales.EPUB"}},
		{"?formats=tar,gz", []string{"backup.tar.gz", "backup.tar"}},
		{"?formats=tiff", []string{"scan.tif"}},
		{"?formats=epub&q=annual", nil},
		{"?formats=pub", nil},
	} {
		got, total := listTitles(t, env, "/admin/api/documents"+c.query, "documents")
		if fmt.Sprint(got) != fmt.Sprint(c.want) || total != len(c.want) {
			t.Errorf("documents%s = %v (total %d), want %v", c.query, got, total, c.want)
		}
	}

	var root page.BasePage
	if err := env.db.Where("path = ?", page.RootPath).First(&root).Error; err != nil {
		t.Fatal(err)
	}
	newPage := func(title, contentType string) uint {
		w, out := doJSON(t, env, "POST", "/admin/api/pages", env.admin, map[string]string{
			"parent":       strconv.FormatUint(uint64(root.ID), 10),
			"content_type": contentType,
			"title":        title,
			"slug":         strings.ToLower(title),
		})
		if w.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", title, w.Code, out)
		}
		return uint(asInt(out["id"]))
	}
	alpha := newPage("Alpha", "test.TestPage")
	newPage("Beta", "test.TestPage")
	newPage("Gamma", "test.StreamPage")
	if w, out := doJSON(t, env, "POST", "/admin/api/pages/"+strconv.FormatUint(uint64(alpha), 10)+"/publish", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("publish Alpha: %d %v", w.Code, out)
	}

	for _, c := range []struct {
		params string
		want   []string
	}{
		{"", []string{"Alpha", "Beta", "Gamma"}},
		{"&types=test.TestPage", []string{"Alpha", "Beta"}},
		{"&types=test.StreamPage", []string{"Gamma"}},
		{"&types=test.TestPage,test.StreamPage", []string{"Alpha", "Beta", "Gamma"}},
		{"&live_only=true", []string{"Alpha"}},
		{"&types=test.TestPage&live_only=true", []string{"Alpha"}},
		{"&types=test.StreamPage&live_only=true", nil},
		{"&types=test.TestPage,test.ReqPage", []string{"Alpha", "Beta"}},
		{"&types=nonsense,nothing", nil},
	} {
		got, total := listTitles(t, env, "/admin/api/pages?flat=true"+c.params, "rows")
		if fmt.Sprint(got) != fmt.Sprint(c.want) || total != len(c.want) {
			t.Errorf("pages?flat=true%s = %v (total %d), want %v", c.params, got, total, c.want)
		}
	}
	newPage("Zeta", "test.TestPage")
	got, total := listTitles(t, env, "/admin/api/pages?flat=true&types=test.TestPage,test.ReqPage&page=2&per_page=2", "rows")
	if fmt.Sprint(got) != "[Zeta]" || total != 3 {
		t.Errorf("page 2 of two types = %v (total %d), want [Zeta] of 3", got, total)
	}
}

func upload(t *testing.T, env *testEnv, path, name string, data []byte) {
	t.Helper()
	body, contentType := makeMultipart(name, data)
	req := httptest.NewRequest("POST", path, body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", name, w.Code, w.Body.String())
	}
}

// listTitles returns the titles in a list response, in order, and its total.
func listTitles(t *testing.T, env *testEnv, path, key string) ([]string, int) {
	t.Helper()
	w, out := doJSON(t, env, "GET", path, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
	}
	rows, _ := out[key].([]any)
	var titles []string
	for _, r := range rows {
		row := r.(map[string]any)
		if row["type"] == page.RootPageContentType {
			continue // the hidden tree root, which no picker offers
		}
		titles = append(titles, fmt.Sprint(row["title"]))
	}
	return titles, asInt(out["total"])
}

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
