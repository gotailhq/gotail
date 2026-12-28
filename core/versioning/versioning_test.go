package versioning_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
)

const ct = "blog.BlogPage"

func TestRevisionsOfOneObject(t *testing.T) {
	s, ctx := versioning.NewStore(testutil.NewTestDB(t, &versioning.Revision{})), context.Background()
	for _, title := range []string{"One", "Two", "Three"} {
		for _, object := range []uint{7, 8} {
			if _, err := s.CreateRevision(ctx, ct, object, map[string]any{"title": title}, 1, "saved "+title, "draft"); err != nil {
				t.Fatal(err)
			}
		}
	}
	comments := func(limit, offset int) (got string) {
		t.Helper()
		list, total, err := s.ListRevisions(ctx, ct, 7, limit, offset)
		if err != nil || total != 3 {
			t.Fatalf("%d revisions, want 3 (error %v)", total, err)
		}
		for _, rev := range list {
			got += rev.Comment + "; "
			if rev.ObjectID != 7 || len(rev.Data) != 0 {
				t.Errorf("listed %+v", rev)
			}
		}
		return got
	}
	if got := comments(0, 0); got != "saved Three; saved Two; saved One; " {
		t.Errorf("all of them: %s", got)
	}
	if got := comments(1, 1); got != "saved Two; " {
		t.Errorf("the second one: %s", got)
	}

	rev, err := s.LatestRevision(ctx, ct, 7)
	for _, want := range []string{"Three", "Two", "One"} {
		if err != nil {
			t.Fatal(err)
		}
		if content, err := rev.Content(); err != nil || content["title"] != want {
			t.Errorf("content %v (error %v), want the title %s", content, err, want)
		}
		rev, err = s.RevisionBefore(ctx, rev)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("before the first one: %v, %v", rev, err)
	}
}

// The last clock of a server may have been an hour ahead.
func TestTheNewestRevisionIsTheLastOneAlsoWhenTheClockIsSetBack(t *testing.T) {
	db := testutil.NewTestDB(t, &versioning.Revision{})
	s, ctx := versioning.NewStore(db), context.Background()
	was := versioning.Revision{ContentType: ct, ObjectID: 7, Data: versioning.Snapshot(`{"title":"Before"}`), Status: "published", CreatedAt: time.Now().UTC().Add(time.Hour)}
	if err := db.Create(&was).Error; err != nil {
		t.Fatal(err)
	}
	rev, err := s.CreateRevision(ctx, ct, 7, map[string]any{"title": "After"}, 1, "", "draft")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPublished(ctx, rev.ID); err != nil {
		t.Fatal(err)
	}
	if latest, err := s.LatestRevision(ctx, ct, 7); err != nil || latest.ID != rev.ID {
		t.Errorf("the newest one is %+v, %v", latest, err)
	}
	if online, err := s.LatestPublished(ctx, ct, 7); err != nil || online != rev.ID {
		t.Errorf("%d is online, want %d (error %v)", online, rev.ID, err)
	}
	if before, err := s.RevisionBefore(ctx, rev); err != nil || before.ID != was.ID {
		t.Errorf("before it was %+v, %v", before, err)
	}
	if _, err := s.PruneObject(ctx, ct, 7, 1); err != nil {
		t.Fatal(err)
	}
	if latest, err := s.LatestRevision(ctx, ct, 7); err != nil || latest.ID != rev.ID {
		t.Errorf("after tidying up the newest one is %+v, %v", latest, err)
	}
}
