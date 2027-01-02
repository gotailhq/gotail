package page_test

import (
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"gotail.org/core/page"
)

func TestPathSegmentsAndDepth(t *testing.T) {
	cases := []struct {
		path  page.Path
		segs  []string
		depth int
		slug  string
	}{
		{"root", []string{"root"}, 0, "root"},
		{"root.blog", []string{"root", "blog"}, 1, "blog"},
		{"root.blog.my_post", []string{"root", "blog", "my_post"}, 2, "my_post"},
	}
	for _, c := range cases {
		got := c.path.Segments()
		if len(got) != len(c.segs) {
			t.Errorf("Segments(%q) = %v, want %v", c.path, got, c.segs)
			continue
		}
		for i := range got {
			if got[i] != c.segs[i] {
				t.Errorf("Segments(%q)[%d] = %q, want %q", c.path, i, got[i], c.segs[i])
			}
		}
		if got := c.path.Depth(); got != c.depth {
			t.Errorf("Depth(%q) = %d, want %d", c.path, got, c.depth)
		}
		if got := c.path.Slug(); got != c.slug {
			t.Errorf("Slug(%q) = %q, want %q", c.path, got, c.slug)
		}
	}
}

func TestPathChildPathAndAncestor(t *testing.T) {
	p := page.Path("root.blog")
	if got := p.ChildPath("my_post"); got != "root.blog.my_post" {
		t.Errorf("ChildPath = %q", got)
	}
	if !p.IsAncestorOf(page.Path("root.blog.my_post")) {
		t.Error("blog should be ancestor of my_post")
	}
	if p.IsAncestorOf(page.Path("root.other")) {
		t.Error("blog is not ancestor of other")
	}
	if !page.Path("root").IsAncestorOf(page.Path("root.blog")) {
		t.Error("root should be ancestor of blog")
	}
}

func TestPathValueAndScan(t *testing.T) {
	l := page.Path("root.a.b")
	v, err := l.Value()
	if err != nil || v != "root.a.b" {
		t.Fatalf("Value = %v, %v", v, err)
	}
	var s page.Path
	if err := s.Scan([]byte("x.y")); err != nil || s != "x.y" {
		t.Fatalf("Scan(bytes) = %q, %v", s, err)
	}
	if err := s.Scan("z"); err != nil || s != "z" {
		t.Fatalf("Scan(string) = %q, %v", s, err)
	}
	var s2 page.Path
	if err := s2.Scan(42); err == nil {
		t.Fatal("Scan(int) should fail")
	}
	var _ driver.Value = v
}

func TestValidateSlug(t *testing.T) {
	valid := []string{"a", "blog", "my-post", "x_1", "a1"}
	for _, s := range valid {
		if err := page.ValidateSlug(s); err != nil {
			t.Errorf("ValidateSlug(%q) = %v, want nil", s, err)
		}
	}
	invalid := []string{"", "has space", "dot.seg", "slash/x", "UPPER", "café"}
	for _, s := range invalid {
		if err := page.ValidateSlug(s); err == nil {
			t.Errorf("ValidateSlug(%q) should fail", s)
		}
	}
	if err := page.ValidateSlug(strings.Repeat("a", 256)); !errors.Is(err, page.ErrInvalidSlug) || err.Error() != "The slug must be at most 255 characters." {
		t.Errorf("a slug that is too long: %v", err)
	}
}

func TestPathForURLRefusesAddressesNoPageCanHave(t *testing.T) {
	root := page.Path("root")
	if got := root.PathForURL("/"); got != root {
		t.Errorf("PathForURL(/) = %q, want root", got)
	}
	if got := root.PathForURL("/blog/hello"); got != "root.blog.hello" {
		t.Errorf("PathForURL(/blog/hello) = %q", got)
	}
	if got := root.PathForURL("/a//b/"); got != "root.a.b" {
		t.Errorf("PathForURL(/a//b/) = %q", got)
	}
	if got := root.PathForURL("/bad.slug/x"); got != "" {
		t.Errorf("PathForURL with a dot in a slug = %q, want empty", got)
	}
	deep := strings.Repeat("a/", 1000) + "a"
	if got := root.PathForURL("/" + deep); string(got) != "root."+strings.ReplaceAll(deep, "/", ".") {
		t.Errorf("a path of 1000 segments was refused")
	}
	huge := "/" + strings.Repeat("a/", 40_000)
	if got := root.PathForURL(huge); got != "" {
		t.Errorf("an 80 KB path gave %q, want empty", got)
	}
	// Building a deep path used to copy the whole path for every slug.
	if allocs := testing.AllocsPerRun(20, func() { _ = root.PathForURL(deep) }); allocs > 10 {
		t.Errorf("a path of 1000 segments took %.0f allocations", allocs)
	}
}
