package tests

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/internal/testutil"
)

// schedulePage makes a page that goes online after a while.
func schedulePage(t *testing.T, app *gotail.App, slug string, in time.Duration) {
	t.Helper()
	_, home, err := frontOf(t.Context(), app)
	if err != nil {
		t.Fatal(err)
	}
	p := &e2ePage{Body: "Text of " + slug}
	p.Title, p.Slug = strings.ToUpper(slug), slug
	if err := pagesOf(app).CreatePage(t.Context(), home, p); err != nil {
		t.Fatal(err)
	}
	if err := pagesOf(app).SchedulePublish(t.Context(), p, time.Now().Add(in), 0); err != nil {
		t.Fatal(err)
	}
}

func isOnline(app *gotail.App, slug string) bool {
	w := visit(app, "/"+slug)
	return w.Code == http.StatusOK && strings.Contains(w.Body.String(), "Text of "+slug)
}

func TestTheAppPublishesAPageAtItsTime(t *testing.T) {
	defer hooks.Reset() // the search listens to them, with the clock of this test
	synctest.Test(t, func(t *testing.T) {
		app := start(t, testutil.NewTestDB(t), &e2ePage{})
		sees := func(slug string, want bool) {
			t.Helper()
			if isOnline(app, slug) != want {
				t.Errorf("/%s is online: %v, want %v", slug, !want, want)
			}
		}
		schedulePage(t, app, "missed", time.Minute)
		schedulePage(t, app, "tonight", 12*time.Hour)
		schedulePage(t, app, "later", 48*time.Hour)
		time.Sleep(time.Hour)
		sees("missed", false) // the jobs are not running yet

		app.StartJobs()
		time.Sleep(time.Second) // on SQLite one job sleeps while another one reads
		sees("missed", true)
		time.Sleep(11*time.Hour - 5*time.Second)
		sees("tonight", false)
		time.Sleep(20 * time.Second)
		sees("tonight", true)

		if err := app.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(72 * time.Hour)
		var left int64
		if err := app.DB().Model(&page.Schedule{}).Count(&left).Error; err != nil || left != 1 {
			t.Errorf("after Close %d pages are waiting (error %v), want the one that nobody publishes now", left, err)
		}
	})
}

func TestASignalThatHangsHoldsUpNoOtherPage(t *testing.T) {
	defer hooks.Reset()
	synctest.Test(t, func(t *testing.T) {
		app := start(t, testutil.NewTestDB(t), &e2ePage{})
		var mu sync.Mutex
		var ended []string
		signals := func(want ...string) {
			t.Helper()
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(ended, want) {
				t.Errorf("the signals of %v have ended, want %v", ended, want)
			}
		}
		hooks.AfterPublish(func(ctx context.Context, p *e2ePage) error {
			switch p.Slug {
			case "waits":
				<-ctx.Done() // for a server that does not answer
			case "hangs":
				time.Sleep(24 * time.Hour) // the same, but it does not know the context
			case "last":
				time.Sleep(20 * time.Second)
			}
			mu.Lock()
			defer mu.Unlock()
			ended = append(ended, p.Slug)
			return nil
		})
		for _, slug := range []string{"waits", "hangs", "other"} {
			schedulePage(t, app, slug, time.Hour)
		}
		schedulePage(t, app, "last", 2*time.Hour)
		app.StartJobs()
		time.Sleep(time.Hour + time.Minute)
		if !isOnline(app, "other") {
			t.Error("a minute after its time /other is not online")
		}
		signals("other")
		time.Sleep(59*time.Minute + time.Second)
		if !isOnline(app, "last") {
			t.Error("a second after its time /last is not online")
		}
		signals("other", "waits")

		time.Sleep(14 * time.Second) // nobody waits for that signal any more
		began := time.Now()
		if err := errors.Join(app.Close(), app.Close()); err != nil { // the first one is Run's
			t.Fatal(err)
		}
		signals("other", "waits", "last") // whoever stops the program does not cut one off
		if took := time.Since(began); took != 30*time.Second {
			t.Errorf("a signal that hangs held up the end for %v", took)
		}
		time.Sleep(24 * time.Hour) // the test ends when the last signal has
	})
}
