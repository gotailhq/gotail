package trash_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

func everything(q *gorm.DB) *gorm.DB { return q }

// binWith is a trash bin with an entry for each of these things. "image Quay" is one of the kind "image" with the title "Quay".
func binWith(t *testing.T, things ...string) *gorm.DB {
	t.Helper()
	db := testutil.NewTestDB(t, &trash.Entry{})
	var entries []*trash.Entry
	for _, thing := range things {
		kind, title, _ := strings.Cut(thing, " ")
		entries = append(entries, &trash.Entry{Kind: kind, Title: title, DeletedAt: time.Now().UTC()})
	}
	if err := trash.Put(t.Context(), db, entries...); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestEmptyTakesManyOfOneKindAtOnce(t *testing.T) {
	db := binWith(t, slices.Repeat([]string{"page Story", "image Quay"}, 130)...)
	for id, below := range map[uint]int{1: 3000, 3: 60} { // two sections
		if err := db.Model(&trash.Entry{ID: id}).Update("below", below).Error; err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	n, err := trash.Empty(t.Context(), db, everything, func(_ context.Context, kind string, ids []uint) (int64, error) {
		got = append(got, fmt.Sprint(len(ids), " of the kind ", kind))
		return int64(len(ids)), nil
	})
	want := []string{"100 of the kind image", "30 of the kind image", "40 of the kind page", "89 of the kind page", "1 of the kind page"}
	if n != 260 || err != nil || !slices.Equal(got, want) {
		t.Errorf("%d are gone, %v: %q, want %q", n, err, got, want)
	}
}

// The tables of a project may refer to what is in the trash bin, and also from one thing in there to another.
func TestEmptyLeavesOnlyWhatHasToStay(t *testing.T) {
	db := binWith(t, "snippet:books Sea", "snippet:books Tide", "snippet:authors Ada", "snippet:authors Ben")
	const sea, tide, ada, order = 1, 2, 3, 99
	neededBy := map[uint]uint{ada: sea, tide: order}
	var gone []uint
	n, err := trash.Empty(t.Context(), db, everything, func(_ context.Context, _ string, ids []uint) (int64, error) {
		for _, id := range ids {
			if by := neededBy[id]; by != 0 && !slices.Contains(gone, by) {
				return 0, fmt.Errorf("%d needs it", by)
			}
		}
		gone = append(gone, ids...)
		return int64(len(ids)), nil
	})
	if n != 3 || err == nil || err.Error() != "“Tide” stays in the trash bin: 99 needs it" || !slices.Equal(gone, []uint{1, 3, 4}) {
		t.Errorf("%d are gone, %v, and the error is %v", n, gone, err)
	}
}

func TestEmptyStopsWhenItsTimeIsOver(t *testing.T) {
	db := binWith(t, slices.Repeat([]string{"image Quay"}, 250)...)
	ctx, stop := context.WithCancel(t.Context())
	n, err := trash.Empty(ctx, db, everything, func(_ context.Context, _ string, ids []uint) (int64, error) {
		stop()
		return int64(len(ids)), nil
	})
	var kept *trash.Kept
	if n != 100 || !errors.Is(err, context.Canceled) || errors.As(err, &kept) {
		t.Errorf("%d are gone, %v", n, err)
	}
}
