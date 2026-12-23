package versioning_test

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

func pruneStore(t *testing.T) (*versioning.Store, *gorm.DB) {
	t.Helper()
	db := testutil.NewTestDB(t, &versioning.Revision{})
	return versioning.NewStore(db), db
}

func TestPruneToMaxPerObject(t *testing.T) {
	store, _ := pruneStore(t)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		if _, err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := store.CreateRevision(ctx, "snippet:authors", 2, map[string]any{"n": i}, 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
	}

	gone, err := store.PruneToMaxPerObject(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if gone != 3 { // two from the page, one from the snippet
		t.Errorf("trimmed %d revisions, want 3", gone)
	}
	page, _, _ := store.ListRevisions(ctx, "test.Page", 1, 0, 0)
	if len(page) != 2 {
		t.Fatalf("page kept %d revisions, want 2", len(page))
	}
	if newest, err := store.LatestRevision(ctx, "test.Page", 1); err != nil || strings.ReplaceAll(string(newest.Data), " ", "") != `{"n":3}` {
		t.Errorf("newest page revision = %+v (error %v), want the last written", newest, err)
	}
	snip, _, _ := store.ListRevisions(ctx, "snippet:authors", 2, 0, 0)
	if len(snip) != 2 {
		t.Errorf("snippet kept %d revisions, want 2", len(snip))
	}

	// A cap of zero or less means "keep everything".
	if n, err := store.PruneToMaxPerObject(ctx, 0); err != nil || n != 0 {
		t.Errorf("PruneToMaxPerObject(0) = %d, %v; want 0, nil", n, err)
	}
}

func TestPruneObject(t *testing.T) {
	store, _ := pruneStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := store.CreateRevision(ctx, "snippet:authors", 7, map[string]any{"n": i}, 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.CreateRevision(ctx, "snippet:authors", 8, map[string]any{"n": i}, 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
	}

	gone, err := store.PruneObject(ctx, "snippet:authors", 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if gone != 2 {
		t.Errorf("trimmed %d revisions, want 2", gone)
	}
	if list, _, _ := store.ListRevisions(ctx, "snippet:authors", 7, 0, 0); len(list) != 1 {
		t.Errorf("object 7 kept %d revisions, want 1", len(list))
	}
	if list, _, _ := store.ListRevisions(ctx, "snippet:authors", 8, 0, 0); len(list) != 3 {
		t.Errorf("object 8 kept %d revisions, want 3 (untouched)", len(list))
	}
}

func TestThePublishedVersionIsNeverDropped(t *testing.T) {
	store, _ := pruneStore(t)
	ctx := context.Background()
	for id := range uint(2) {
		for n, status := range []string{"published", "draft", "published", "draft", "draft", "draft"} {
			if _, err := store.CreateRevision(ctx, "test.Page", id+1, map[string]any{"n": n}, 1, "", status); err != nil {
				t.Fatal(err)
			}
		}
	}
	kept := func(id uint) string {
		t.Helper()
		list, _, err := store.ListRevisions(ctx, "test.Page", id, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, rev := range list {
			out = append(out, rev.Status)
		}
		return strings.Join(out, " ")
	}
	if gone, err := store.PruneObject(ctx, "test.Page", 1, 2); err != nil || gone != 3 || kept(1) != "draft draft published" {
		t.Errorf("trimming one page removes %d (%v) and leaves %s", gone, err, kept(1))
	}
	if gone, err := store.PruneToMaxPerObject(ctx, 2); err != nil || gone != 3 || kept(2) != "draft draft published" {
		t.Errorf("trimming all removes %d (%v) and leaves %s", gone, err, kept(2))
	}
}
