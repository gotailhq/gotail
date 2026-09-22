package versioning_test

import (
	"context"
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

// TestPruneToMaxPerObject keeps the newest few of every object, independently
// per object and without touching objects that are already under the cap.
func TestPruneToMaxPerObject(t *testing.T) {
	store, _ := pruneStore(t)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		if err := store.CreateRevision(ctx, "test.Page", 1, map[string]any{"n": i}, 1, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if err := store.CreateRevision(ctx, "snippet:authors", 2, map[string]any{"n": i}, 1, ""); err != nil {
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
	page, _ := store.ListRevisions(ctx, "test.Page", 1)
	if len(page) != 2 {
		t.Fatalf("page kept %d revisions, want 2", len(page))
	}
	// The newest survive: the last one written is the one still listed first.
	if got := string(page[0].Data); got != `{"n":3}` {
		t.Errorf("newest page revision = %s, want the last written", got)
	}
	snip, _ := store.ListRevisions(ctx, "snippet:authors", 2)
	if len(snip) != 2 {
		t.Errorf("snippet kept %d revisions, want 2", len(snip))
	}

	// A cap of zero or less means "keep everything".
	if n, err := store.PruneToMaxPerObject(ctx, 0); err != nil || n != 0 {
		t.Errorf("PruneToMaxPerObject(0) = %d, %v; want 0, nil", n, err)
	}
}

// TestPruneObject trims one object only, which is what the admin calls as each
// revision is recorded.
func TestPruneObject(t *testing.T) {
	store, _ := pruneStore(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := store.CreateRevision(ctx, "snippet:authors", 7, map[string]any{"n": i}, 1, ""); err != nil {
			t.Fatal(err)
		}
		if err := store.CreateRevision(ctx, "snippet:authors", 8, map[string]any{"n": i}, 1, ""); err != nil {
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
	if list, _ := store.ListRevisions(ctx, "snippet:authors", 7); len(list) != 1 {
		t.Errorf("object 7 kept %d revisions, want 1", len(list))
	}
	if list, _ := store.ListRevisions(ctx, "snippet:authors", 8); len(list) != 3 {
		t.Errorf("object 8 kept %d revisions, want 3 (untouched)", len(list))
	}
}
