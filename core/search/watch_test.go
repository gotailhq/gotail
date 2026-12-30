package search_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// countingBackend counts what is written to the index, which takes long for each time.
type countingBackend struct {
	search.SearchBackend
	writes int
}

func (b *countingBackend) Index(ctx context.Context, entries ...search.Entry) error {
	b.writes++
	return b.SearchBackend.Index(ctx, entries...)
}

func (b *countingBackend) Remove(ctx context.Context, contentType string, ids ...uint) error {
	b.writes++
	return b.SearchBackend.Remove(ctx, contentType, ids...)
}

func TestASectionLeavesTheIndexAndComesBackInOneStep(t *testing.T) {
	defer hooks.Reset()
	page.ResetPageTypes()
	page.RegisterPageType(&idxPage{})
	trash.UseDefault(true)
	defer trash.UseDefault(false)
	ctx, db := t.Context(), testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &search.ContentIndex{}, &trash.Entry{})
	if err := errors.Join(page.MigrateExtras(db), db.Exec("CREATE TABLE gotail_redirects (page_id bigint)").Error); err != nil {
		t.Fatal(err)
	}
	store := page.NewStore(db)
	backend := &countingBackend{SearchBackend: search.NewSimpleBackend(db)}
	indexer := search.NewIndexer(store, backend)
	indexer.Watch(ctx)

	root, err := store.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	create := func(parent *page.BasePage, slug string) *idxPage {
		t.Helper()
		p := &idxPage{Subtitle: "Harbour"}
		p.Title, p.Slug = slug, slug
		if err := store.CreatePage(ctx, parent, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	section := create(root, "section")
	for i := range 4 {
		p := create(section.GetBasePage(), fmt.Sprint("page-", i))
		if i > 1 {
			if err := store.Publish(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	found := func(want ...string) {
		t.Helper()
		hits, err := indexer.Search(ctx, "harbour", search.SearchOptions{})
		titles := []string{}
		for _, hit := range hits {
			titles = append(titles, fmt.Sprint(hit.Title, " ", hit.Live))
		}
		slices.Sort(titles)
		if err != nil || !slices.Equal(titles, want) {
			t.Errorf("the search finds %q (%v), want %q", titles, err, want)
		}
	}
	found("page-0 false", "page-1 false", "page-2 true", "page-3 true", "section false")

	var signals []string
	hooks.AfterDelete(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	hooks.AfterSave(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	hooks.AfterPublish(func(ctx context.Context, p *idxPage) error {
		signals = append(signals, p.Slug)
		if p.Slug != "page-3" {
			return nil
		}
		p.Title = "changed by the signal"
		return store.Publish(ctx, p)
	})
	hooks.AfterUpdate(func(_ context.Context, p *page.BasePage) error { signals = append(signals, p.Slug); return nil })
	backend.writes = 0
	if err := store.DeletePage(ctx, section.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	found()
	if backend.writes != 1 {
		t.Errorf("deleting a section writes to the index %d times", backend.writes)
	}
	var e trash.Entry
	if err := db.Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	backend.writes = 0
	if _, err := store.RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	found("changed by the signal true", "page-0 false", "page-1 false", "page-2 true", "section false")
	if backend.writes != 2 { // with that of the signal
		t.Errorf("restoring a section writes to the index %d times", backend.writes)
	}
	pages := []string{"section", "page-0", "page-1", "page-2", "page-3"}
	if want := append(append(slices.Clone(pages), pages...), "page-3"); !slices.Equal(signals, want) {
		t.Errorf("the project gets the signals %q, want %q", signals, want)
	}
}
