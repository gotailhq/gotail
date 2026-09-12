package search_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gotailhq/gotails/core/search"
	"github.com/gotailhq/gotails/internal/testutil"
)

func setup(t *testing.T) *search.PortableBackend {
	t.Helper()
	db := testutil.NewTestDB(t, &search.ContentIndex{})
	return search.NewPortableBackend(db)
}

func TestPortableSearch(t *testing.T) {
	b := setup(t)
	ctx := context.Background()

	docs := []map[string]interface{}{
		{"title": "CMS History", "body_text": "GoTail is a CMS built on Go, with plenty of practical tips.", "url": "/blog/cms-history"},
		{"title": "Go Tailwind", "body_text": "Styling Go web apps with Tailwind CSS.", "url": "/blog/go-tailwind"},
		{"title": "Go Tips", "body_text": "Ten tips for writing Go views.", "url": "/blog/go-tips"},
	}
	for i, d := range docs {
		if err := b.Index(ctx, "blog.BlogPage", uint(i+1), d); err != nil {
			t.Fatal(err)
		}
	}

	// Basic match: "tips" hits two docs; title hit scores higher.
	res, err := b.Search(ctx, "tips", search.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("results = %+v", res)
	}
	if res[0].Title != "Go Tips" {
		t.Errorf("top result = %q (want title-hit first)", res[0].Title)
	}

	// Type filter.
	res, err = b.Search(ctx, "tips", search.SearchOptions{ContentTypes: []string{"snippet.Author"}})
	if err != nil || len(res) != 0 {
		t.Errorf("filtered results = %+v, %v", res, err)
	}

	// Fuzzy: prefix "tail" matches "Tailwind".
	res, err = b.Search(ctx, "tail", search.SearchOptions{Fuzzy: true})
	if err != nil || len(res) != 1 || res[0].Title != "Go Tailwind" {
		t.Errorf("fuzzy results = %+v, %v", res, err)
	}

	// Offset/Limit.
	res, err = b.Search(ctx, "tips", search.SearchOptions{Limit: 1, Offset: 1})
	if err != nil || len(res) != 1 {
		t.Errorf("paged results = %+v, %v", res, err)
	}

	// Snippet excerpt contains the match.
	res, err = b.Search(ctx, "gotail", search.SearchOptions{})
	if err != nil || len(res) != 1 {
		t.Fatalf("snippet search = %+v, %v", res, err)
	}
	if !strings.Contains(strings.ToLower(res[0].Snippet), "gotail") {
		t.Errorf("snippet = %q", res[0].Snippet)
	}

	// Remove.
	if err := b.Remove(ctx, "blog.BlogPage", 1); err != nil {
		t.Fatal(err)
	}
	res, _ = b.Search(ctx, "gotail", search.SearchOptions{})
	if len(res) != 0 {
		t.Errorf("after remove = %+v", res)
	}

	// Rebuild is a no-op success.
	if err := b.RebuildIndex(ctx); err != nil {
		t.Fatal(err)
	}
}
