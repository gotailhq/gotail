package gotail

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

// TestChooserResolversAreInstalled covers the wiring behind a constrained
// chooser: mounting the public site installs the resolvers that answer what a
// reference points at, which is what lets the render check hold a stored id to
// the block's own rule. Without them a constrained chooser renders on trust.
func TestChooserResolversAreInstalled(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&webTestPage{}) // templated: the public site is mounted
	page.RegisterPageType(&apiOnlyPage{}) // not templated: content with no URL
	defer streamfield.ResetDefaultResolvers()

	app, err := New(Config{DatabaseURL: ":memory:", SiteName: "Choosers", MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	ctx := context.Background()
	info := streamfield.PageInfoResolverFrom(ctx)
	if info == nil {
		t.Fatal("no page-info resolver: a constrained page chooser could not check anything")
	}
	if streamfield.DocumentTypeResolverFrom(ctx) == nil || streamfield.ImageTypeResolverFrom(ctx) == nil {
		t.Error("no media-type resolver: a constrained document or image chooser could not check anything")
	}

	store := page.NewStore(app.DB())
	site, err := store.FindDefaultSite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home, err := store.GetPage(ctx, site.RootPageID)
	if err != nil {
		t.Fatal(err)
	}

	// The resolver answers from the database, not from the page's own fields.
	contentType, live, err := info(ctx, home.ID)
	if err != nil || contentType != home.ContentType || live != home.Live {
		t.Errorf("page info = %q/%v (%v), want %q/%v", contentType, live, err, home.ContentType, home.Live)
	}

	create := func(p page.PageInterface, publish bool) *page.BasePage {
		t.Helper()
		if err := store.CreatePage(ctx, home, p); err != nil {
			t.Fatal(err)
		}
		if publish {
			if err := store.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.GetPage(ctx, p.GetBasePage().ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	accepted := &webTestPage{}
	accepted.Title, accepted.Slug = "Accepted", "accepted"
	livePage := create(accepted, true)

	draft := &webTestPage{}
	draft.Title, draft.Slug = "Draft", "draft"
	draftPage := create(draft, false)

	other := &apiOnlyPage{}
	other.Title, other.Slug = "Other", "other"
	otherPage := create(other, true)

	// One chooser accepting one page type, registered once.
	if _, ok := streamfield.LookupBlock("page_chooser.webtest"); !ok {
		blocks.RegisterPageChooser("page_chooser.webtest", &webTestPage{})
	}

	render := func(id uint) (string, error) {
		t.Helper()
		b, ok := streamfield.LookupBlock("page_chooser.webtest")
		if !ok {
			t.Fatal("page_chooser.webtest is not registered")
		}
		if err := json.Unmarshal(streamfield.ObjectPayload(b, []byte(strconv.FormatUint(uint64(id), 10))), b); err != nil {
			t.Fatal(err)
		}
		out, err := b.RenderPublic(ctx)
		return string(out), err
	}

	// A published page of the accepted type renders its URL.
	out, err := render(livePage.ID)
	if err != nil || !strings.Contains(out, "href=") || !strings.Contains(out, "accepted") {
		t.Errorf("an accepted live page rendered %q, %v", out, err)
	}

	// A draft of the accepted type renders nothing: the editor meant to show a
	// page, and a draft shows nothing.
	if out, err := render(draftPage.ID); err != nil || out != "" {
		t.Errorf("a draft rendered %q, %v (want nothing, no error)", out, err)
	}

	// A published page of another type renders nothing either.
	if out, err := render(otherPage.ID); err != nil || out != "" {
		t.Errorf("a page of another type rendered %q, %v (want nothing, no error)", out, err)
	}

	// A reference that is not there at all is reported: the block refuses what
	// it does not allow, but it does not hide a broken reference.
	if _, err := render(9999); err == nil {
		t.Error("a missing page should be reported")
	}
}
