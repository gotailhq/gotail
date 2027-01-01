package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"gotail.org"
	"gotail.org/core/cache"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/search"
)

// Two programs can have one database, such as two servers. Neither hears the signals of the other.
func TestAPageThatAnotherProgramHasChanged(t *testing.T) {
	p := newProject(t, gotail.Config{Cache: cache.NewMemory()}, map[string]string{"section.html": "{{.Title}}, {{.Intro}}"}, &section{})
	news := &section{Intro: "all is quiet"}
	p.publish(p.home, "news", news)
	if _, body := p.visit("/news"); body != "NEWS, all is quiet" {
		t.Fatal(body)
	}
	found := func() (titles []string) {
		t.Helper()
		hits, err := searchOf(p).Search(context.Background(), "storm", search.SearchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range hits {
			titles = append(titles, hit.Title)
		}
		return titles
	}
	p.StartJobs() // fills the index
	other := page.NewStore(p.DB())
	page.UseDefaultCache(cache.NewMemory())
	for step, tc := range []struct {
		do         func(ctx context.Context) error
		code       int
		body, hits string
	}{
		{func(ctx context.Context) error { news.Intro = "a storm"; return other.Publish(ctx, news) }, 200, "NEWS, a storm", "[NEWS]"},
		{func(ctx context.Context) error { news.Title = "Storm"; return other.SavePage(ctx, news) }, 200, "NEWS, a storm", "[NEWS]"},
		{func(ctx context.Context) error { return other.Unpublish(ctx, news) }, 404, "", "[Storm]"},
		{func(ctx context.Context) error {
			return errors.Join(other.Publish(ctx, news), other.CreatePage(ctx, p.home, &section{BasePage: page.BasePage{Title: "Storms", Slug: "storms"}}))
		}, 200, "Storm, a storm", "[Storm Storms]"},
		{func(ctx context.Context) error { return other.DeletePage(ctx, &news.BasePage, true) }, 404, "", "[Storms]"},
	} {
		hooks.Reset()
		if err := tc.do(context.Background()); err != nil {
			t.Fatal(step, err)
		}
		if code, body := p.visit("/news"); code != tc.code || code == http.StatusOK && body != tc.body {
			t.Errorf("after step %d visitors get %d %q, want %d %q", step, code, body, tc.code, tc.body)
		}
		if got := fmt.Sprint(found()); got != tc.hits {
			t.Errorf("after step %d the search finds %s, want %s", step, got, tc.hits)
		}
	}
}
