package admin_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestATooLargeIDIsNoOtherPage(t *testing.T) {
	env := newEnv(t)
	tooLarge := uint64(1<<32) + uint64(homePageID(t, env)) // the home page for a system of 32 bits that cuts it off
	if w := doRaw(t, env, "GET", fmt.Sprint("/admin/api/pages/", tooLarge), env.admin); w.Code != 404 && w.Code != 400 {
		t.Errorf("page %d is answered with %d %s", tooLarge, w.Code, w.Body)
	}
}

func TestAPageFarBehindTheEndIsEmpty(t *testing.T) {
	env := newEnv(t)
	homePageID(t, env)
	for _, paging := range []string{"page=65537&per_page=65536", "page=32769&per_page=65536", "page=2147483647&per_page=2147483647", fmt.Sprintf("page=%d&per_page=1", math.MaxInt)} {
		w := doRaw(t, env, "GET", "/admin/api/pages?flat=true&"+paging, env.admin)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"rows":[]`) {
			t.Errorf("%s: %d %s", paging, w.Code, w.Body)
		}
	}
}

func TestOddNumbersInRequests(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	createPage(t, env, home, "News", "news")
	doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Ada"})
	for _, n := range []string{"18446744073709551615", "9223372036854775808", "9223372036854775807", "99999999999999999999", "-1", "0", "1e3", "abc", "4.5"} {
		for _, get := range []string{
			"pages/N", "pages?parent_id=N", "pages?flat=true&ids=N", "pages?flat=true&exclude=N,1", "pages?flat=true&page=N&per_page=N", "pages?flat=true&page=N",
			"pages/2/revisions/diff?from=N&to=N", "pages/2/revisions/N/compare", "pages/2/revisions?page=N",
			"snippets/test_authors/N", "snippets/test_authors?ids=N", "snippets/test_authors?page=N&per_page=2", "snippets/test_authors/1/revisions/N/compare",
			"media/N", "media?ids=N", "media?page=N&per_page=N", "documents/N", "documents?page=N", "users/N", "users?page=N", "audit?user_id=N", "audit?page=N&per_page=N",
			"sites/N", "redirects?page=N", "search?q=a&limit=N",
		} {
			address := "/admin/api/" + strings.ReplaceAll(get, "N", n)
			if w := doRaw(t, env, "GET", address, env.admin); w.Code >= 500 {
				t.Errorf("GET %s: %d", address, w.Code)
			}
		}
		for path, body := range map[string]map[string]string{
			"POST pages":                       {"parent": n, "content_type": testPageType, "title": "x", "slug": "x" + strings.Trim(n, "-.")},
			"PUT pages/2":                      {"og_image_id": n},
			"POST sites":                       {"hostname": "example.com", "root_page": n},
			"POST redirects":                   {"site": n, "old_path": "/x", "url": "/"},
			"POST redirects ":                  {"site": "1", "old_path": "/y", "page": n},
			"PUT settings/field_settings":      {"name": "x", "size": "1", "count": n, "small": "1"},
			"PUT settings/field_settings ":     {"name": "x", "size": n, "small": n},
			"PUT media/N":                      {"title": "x"},
			"DELETE pages/N":                   nil,
			"DELETE users/N":                   nil,
			"POST pages/2/revisions/N/restore": nil,
		} {
			method, address, _ := strings.Cut(strings.TrimSpace(strings.ReplaceAll(path, "N", n)), " ")
			if w, _ := doJSON(t, env, method, "/admin/api/"+address, env.admin, body); w.Code >= 500 {
				t.Errorf("%s %s %v: %d", method, address, body, w.Code)
			}
		}
	}
	for _, body := range []map[string]any{
		{"action": "publish", "ids": []any{uint64(1<<64 - 1)}}, {"action": "move", "ids": []any{3}, "parent": uint64(1 << 63)}, {"action": "delete", "ids": []any{-1}},
	} {
		if w, _ := doJSON(t, env, "POST", "/admin/api/pages/bulk", env.admin, body); w.Code >= 500 || strings.Contains(w.Body.String(), "went wrong") {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	article := "q=" + strings.Repeat("lorem+ipsum+", 2000)
	for i := range 1500 {
		article += fmt.Sprint("+word", i)
	}
	for _, list := range []string{"search?" + article, "audit?" + article, "audit", "pages?flat=true", "media", "documents", "redirects", "snippets/test_authors"} {
		if w := doRaw(t, env, "GET", "/admin/api/"+list, env.admin); w.Code != 200 {
			t.Errorf("GET %.60s after all that: %d", list, w.Code)
		}
	}
}
