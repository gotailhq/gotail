package page_test

import (
	"database/sql/driver"
	"testing"

	"github.com/gotailhq/gotails/core/page"
)

func TestLtreeSegmentsAndDepth(t *testing.T) {
	cases := []struct {
		path  page.Ltree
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

func TestLtreeChildPathAndAncestor(t *testing.T) {
	p := page.Ltree("root.blog")
	if got := p.ChildPath("my_post"); got != "root.blog.my_post" {
		t.Errorf("ChildPath = %q", got)
	}
	if !p.IsAncestorOf(page.Ltree("root.blog.my_post")) {
		t.Error("blog should be ancestor of my_post")
	}
	if p.IsAncestorOf(page.Ltree("root.other")) {
		t.Error("blog is not ancestor of other")
	}
	if !page.Ltree("root").IsAncestorOf(page.Ltree("root.blog")) {
		t.Error("root should be ancestor of blog")
	}
}

func TestLtreeValueAndScan(t *testing.T) {
	l := page.Ltree("root.a.b")
	v, err := l.Value()
	if err != nil || v != "root.a.b" {
		t.Fatalf("Value = %v, %v", v, err)
	}
	var s page.Ltree
	if err := s.Scan([]byte("x.y")); err != nil || s != "x.y" {
		t.Fatalf("Scan(bytes) = %q, %v", s, err)
	}
	if err := s.Scan("z"); err != nil || s != "z" {
		t.Fatalf("Scan(string) = %q, %v", s, err)
	}
	var s2 page.Ltree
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
}

func TestURLFor(t *testing.T) {
	cases := map[page.Ltree]string{
		"root":           "/",
		"root.home":      "/home",
		"root.home.blog": "/home/blog",
	}
	for in, want := range cases {
		if got := page.URLFor(in); got != want {
			t.Errorf("URLFor(%q) = %q, want %q", in, got, want)
		}
	}
}
