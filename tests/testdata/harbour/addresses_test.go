package main

import (
	"net/http/httptest"
	"testing"
	"time"

	"gotail.org/core/page"

	"harbour/models"
)

// This runs in the project that the docs have made, see TestTheCodeInTheDocsWorks.
func TestOldAddressesLeadOn(t *testing.T) {
	app := newApp(t)
	db := app.DB()
	keepAddresses(app)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	publish := func(under uint, slug string) *models.HomePage {
		t.Helper()
		p := &models.HomePage{BasePage: page.BasePage{Title: slug, Slug: slug, ParentID: under, PublishedAt: new(time.Now())}}
		must(db.Create(p).Error)
		return p
	}
	move := func(p *models.HomePage, under uint) {
		t.Helper()
		must(db.Model(p).Update("parent_id", under).Error)
	}
	var front models.HomePage
	must(db.Where("slug = ?", "home").First(&front).Error)
	home, top := front.ID, front.ParentID
	ferries, news, sea := publish(home, "ferries"), publish(home, "news"), publish(top, "sea")
	publish(ferries.ID, "timetable")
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

	move(ferries, news.ID)
	leadsTo("/news/ferries", "/ferries")
	leadsTo("/news/ferries/timetable", "/ferries/timetable")

	must(db.Create(&page.Site{Hostname: "sea.example", RootPageID: sea.ID}).Error)
	move(ferries, sea.ID)
	leadsTo("http://sea.example/ferries", "/ferries", "/news/ferries")
	leadsTo("http://sea.example/ferries/timetable", "/ferries/timetable", "/news/ferries/timetable")

	// To become a site, a section moves to the top level first, where it has no address.
	quay := publish(home, "quay")
	publish(quay.ID, "cranes")
	move(quay, top)
	must(db.Create(&page.Site{Hostname: "quay.example", RootPageID: quay.ID}).Error)
	leadsTo("http://quay.example/", "/quay")
	leadsTo("http://quay.example/cranes", "/quay/cranes")

	attic := publish(top, "attic")
	publish(attic.ID, "box")
	move(attic, home)
	leadsTo("", "/box") // which has never been an address
}
