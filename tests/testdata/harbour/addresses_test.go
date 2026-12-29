package main

import (
	"errors"
	"net/http/httptest"
	"testing"

	"gotail.org/core/page"

	"harbour/models"
)

// This runs in the project that the docs have made, see TestTheCodeInTheDocsWorks.
func TestOldAddressesLeadOn(t *testing.T) {
	app, ctx := newApp(t), t.Context()
	keepAddresses(app)
	publish := func(under *page.BasePage, slug string) *page.BasePage {
		t.Helper()
		p := &models.HomePage{}
		p.Title, p.Slug = slug, slug
		if err := errors.Join(app.Pages().CreatePage(ctx, under, p), app.Pages().Publish(ctx, p)); err != nil {
			t.Fatal(err)
		}
		return p.GetBasePage()
	}
	_, home, errHome := app.SiteRoot(ctx)
	top, errTop := app.Pages().GetPageByPath(ctx, page.RootPath)
	if err := errors.Join(errHome, errTop); err != nil {
		t.Fatal(err)
	}
	ferries, news, sea := publish(home, "ferries"), publish(home, "news"), publish(top, "sea")
	publish(ferries, "timetable")
	leadsTo := func(want string, old ...string) {
		t.Helper()
		for _, path := range old {
			w := httptest.NewRecorder()
			app.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
			if to := w.Header().Get("Location"); to != want {
				t.Errorf("%s answers %d and leads to %q, want %q", path, w.Code, to, want)
			}
		}
	}

	if err := app.Pages().MovePage(ctx, ferries, news); err != nil {
		t.Fatal(err)
	}
	leadsTo("/news/ferries", "/ferries")
	leadsTo("/news/ferries/timetable", "/ferries/timetable")

	other := &page.Site{Hostname: "sea.example", RootPageID: sea.ID}
	if err := errors.Join(app.Pages().CreateSite(ctx, other), app.Pages().MovePage(ctx, ferries, sea)); err != nil {
		t.Fatal(err)
	}
	leadsTo("http://sea.example/ferries", "/ferries", "/news/ferries")
	leadsTo("http://sea.example/ferries/timetable", "/ferries/timetable", "/news/ferries/timetable")

	// To become a site, a section moves to the top level first, where it has no address.
	quay := publish(home, "quay")
	publish(quay, "cranes")
	if err := app.Pages().MovePage(ctx, quay, top); err != nil {
		t.Fatal(err)
	}
	if err := app.Pages().CreateSite(ctx, &page.Site{Hostname: "quay.example", RootPageID: quay.ID}); err != nil {
		t.Fatal(err)
	}
	leadsTo("http://quay.example/", "/quay")
	leadsTo("http://quay.example/cranes", "/quay/cranes")

	attic := publish(top, "attic")
	publish(attic, "box")
	if err := app.Pages().MovePage(ctx, attic, home); err != nil {
		t.Fatal(err)
	}
	leadsTo("", "/box") // which has never been an address
}
