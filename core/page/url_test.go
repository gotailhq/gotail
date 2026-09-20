package page_test

import (
	"context"
	"html/template"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
)

// GetURL lets a page know its own public URL without the caller resolving the
// site, which is what makes a listing loop and a template simple.
func TestGetURL(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	store.SetBaseURL("https://example.com")
	// The fallback reads a process-wide base URL, as gotail.New installs from
	// Config.BaseURL.
	page.SetDefaultBaseURL("https://example.com")
	t.Cleanup(page.ResetDefaults)

	section := &SectionPage{}
	section.Title, section.Slug = "Blog", "blog"
	if err := store.CreatePage(ctx, root, section); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, section); err != nil {
		t.Fatal(err)
	}

	// No site exists in this fixture, so every page is measured from the
	// abstract root.
	got, err := store.GetPage(ctx, section.GetBasePage().ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetURL() != "/blog" {
		t.Errorf("GetURL = %q, want /blog", got.GetURL())
	}
	if got.GetAbsoluteURL() != "https://example.com/blog" {
		t.Errorf("GetAbsoluteURL = %q", got.GetAbsoluteURL())
	}

	// Children carry it too, from the same single resolution.
	kids := []*SectionPage{}
	for _, slug := range []string{"one", "two"} {
		p := &SectionPage{}
		p.Title, p.Slug = slug, slug
		if err := store.CreatePage(ctx, got, p); err != nil {
			t.Fatal(err)
		}
		if err := store.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
		kids = append(kids, p)
	}
	children, err := store.GetLiveChildren(ctx, got)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 2 {
		t.Fatalf("children = %d, want 2", len(children))
	}
	for _, c := range children {
		want := "/blog/" + c.Slug
		if c.GetURL() != want {
			t.Errorf("child %s GetURL = %q, want %q", c.Slug, c.GetURL(), want)
		}
	}

	// A page built by hand, with nothing stamped on it, resolves through the
	// process-wide fallback: no Store, no context, one cached lookup.
	var handMade page.BasePage
	handMade.Path = page.Ltree("root.blog")
	if got := handMade.GetURL(); got != "/blog" {
		t.Errorf("a hand-built page reports URL %q, want /blog (the fallback "+
			"should resolve the default site's root)", got)
	}
	if got := handMade.GetAbsoluteURL(); got != "https://example.com/blog" {
		t.Errorf("GetAbsoluteURL = %q, want the configured base URL prefixed", got)
	}

	// An explicit base still wins over the fallback.
	handMade = handMade.WithURLBase(page.Ltree("root"), "https://other.example")
	if handMade.GetURL() != "/blog" {
		t.Errorf("after WithURLBase, GetURL = %q, want /blog", handMade.GetURL())
	}
	if handMade.GetAbsoluteURL() != "https://other.example/blog" {
		t.Errorf("after WithURLBase, GetAbsoluteURL = %q", handMade.GetAbsoluteURL())
	}

	// A page whose path is outside the site root has no URL under it.
	outside := page.BasePage{Path: page.Ltree("elsewhere.page")}
	if got := outside.GetURL(); got != "" {
		t.Errorf("a page outside the site root reports %q, want empty", got)
	}
}

// TestGetURLInTemplate is the case the method exists for: a menu rendered by a
// template, where there is no App to ask.
func TestGetURLInTemplate(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	for _, slug := range []string{"news", "about"} {
		p := &SectionPage{}
		p.Title, p.Slug = strings.ToUpper(slug[:1])+slug[1:], slug
		if err := store.CreatePage(ctx, root, p); err != nil {
			t.Fatal(err)
		}
		if err := store.Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	children, err := store.GetLiveChildren(ctx, root)
	if err != nil {
		t.Fatal(err)
	}

	tmpl, err := template.New("menu").Parse(
		`{{range .}}<a href="{{.GetURL}}">{{.Title}}</a>{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	if err := tmpl.Execute(&sb, children); err != nil {
		t.Fatal(err)
	}
	want := `<a href="/news">News</a><a href="/about">About</a>`
	if sb.String() != want {
		t.Errorf("template output = %q, want %q", sb.String(), want)
	}
}

// TestGetURLFollowsSiteChange checks that the URL a page reports is not frozen
// from an earlier site configuration.
func TestGetURLFollowsSiteChange(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	home := &SectionPage{}
	home.Title, home.Slug = "Home", "home"
	if err := store.CreatePage(ctx, root, home); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, home); err != nil {
		t.Fatal(err)
	}
	child := &SectionPage{}
	child.Title, child.Slug = "Child", "child"
	if err := store.CreatePage(ctx, home.GetBasePage(), child); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, child); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSite(ctx, &page.Site{
		Hostname: "example.com", RootPageID: home.GetBasePage().ID, IsDefaultSite: true,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.GetPage(ctx, child.GetBasePage().ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetURL() != "/child" {
		t.Fatalf("URL under the home site = %q, want /child", got.GetURL())
	}

	// Re-point the default site at the child itself: it now serves "/".
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site.RootPageID = child.GetBasePage().ID
	if err := store.UpdateSite(ctx, *site); err != nil {
		t.Fatal(err)
	}

	got, err = store.GetPage(ctx, child.GetBasePage().ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetURL() != "/" {
		t.Errorf("URL after re-pointing the site = %q, want / (the cached "+
			"site root was not invalidated)", got.GetURL())
	}
}
