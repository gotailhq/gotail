package versioning_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/core/versioning"
	"github.com/gotailhq/gotail/internal/testutil"
)

const ct = "blog.BlogPage"

func setup(t *testing.T) (*versioning.Store, *gorm.DB) {
	t.Helper()
	db := testutil.NewTestDB(t, &versioning.Revision{})
	s := versioning.NewStore(db)
	return s, db
}

func streamBody(blocks ...map[string]interface{}) map[string]interface{} {
	items := make([]interface{}, 0, len(blocks))
	for _, b := range blocks {
		items = append(items, b)
	}
	return map[string]interface{}{"items": items}
}

func TestCreateListGetRevision(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()

	data1 := map[string]interface{}{
		"title": "Hello",
		"body":  streamBody(map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "a"}}),
	}
	data2 := map[string]interface{}{"title": "Hello v2", "body": streamBody()}

	if _, err := s.CreateRevision(ctx, ct, 7, data1, 1, "first", "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRevision(ctx, ct, 7, data2, 2, "second", "draft"); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListRevisions(ctx, ct, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Comment != "second" || list[1].Comment != "first" {
		t.Fatalf("ListRevisions = %+v", list)
	}

	rev, err := s.GetRevision(ctx, list[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(rev.Data, &m); err != nil {
		t.Fatal(err)
	}
	if m["title"] != "Hello" {
		t.Errorf("snapshot title = %v", m["title"])
	}

	// Other object IDs are isolated.
	other, err := s.ListRevisions(ctx, ct, 8)
	if err != nil || len(other) != 0 {
		t.Fatalf("other object revisions = %+v, %v", other, err)
	}
}

func TestDiffRevisions(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()

	old := map[string]interface{}{
		"title": "A",
		"body": streamBody(
			map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "one"}},
			map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "two"}},
		),
		"seo": map[string]interface{}{"description": "x"},
	}
	new := map[string]interface{}{
		"title": "B",
		"body": streamBody(
			map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "two"}},
			map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "one"}},
		),
		"author": "jane",
	}

	if _, err := s.CreateRevision(ctx, ct, 1, old, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRevision(ctx, ct, 1, new, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListRevisions(ctx, ct, 1)

	diffs, err := s.DiffRevisions(ctx, list[1].ID, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	var status = map[string]string{}
	for _, d := range diffs {
		status[d.Field] = d.Status
	}
	if status["title"] != versioning.DiffChanged {
		t.Errorf("title diff = %v", status["title"])
	}
	if status["author"] != versioning.DiffAdded {
		t.Errorf("author diff = %v", status["author"])
	}
	if status["seo"] != versioning.DiffRemoved {
		t.Errorf("seo diff = %v", status["seo"])
	}
	// Same blocks, different order -> reordering.
	if status["body"] != versioning.DiffReordered {
		t.Errorf("body diff = %v (full: %+v)", status["body"], diffs)
	}

	// Block-level add/remove.
	new2 := map[string]interface{}{
		"title": "B",
		"body": streamBody(
			map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "one"}},
			map[string]interface{}{"type": "quote", "value": map[string]interface{}{"text": "hi"}},
		),
	}
	if _, err := s.CreateRevision(ctx, ct, 1, new2, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListRevisions(ctx, ct, 1)
	diffs, err = s.DiffRevisions(ctx, list[0].ID, list[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	var added, removed int
	for _, d := range diffs {
		if d.Field == "body" || len(d.Field) > 4 && d.Field[:5] == "body[" {
			if d.Status == versioning.DiffAdded {
				added++
			}
			if d.Status == versioning.DiffRemoved {
				removed++
			}
		}
	}
	if added != 1 || removed != 1 {
		t.Errorf("stream add/remove = %d/%d (full: %+v)", added, removed, diffs)
	}
}

func TestDiffRepeatedBlocks(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	page := func(texts ...string) map[string]interface{} {
		var items []map[string]interface{}
		for _, text := range texts {
			items = append(items, map[string]interface{}{"type": "char", "value": text})
		}
		return map[string]interface{}{"body": streamBody(items...)}
	}
	for i, tc := range []struct {
		old, new []string
		want     string
	}{
		{[]string{"same", "same"}, []string{"same"}, "body[1] removed"},
		{[]string{"same"}, []string{"same", "same", "same"}, "body[1] added, body[2] added"},
		{[]string{"a", "b", "a"}, []string{"a", "a", "b"}, "body blocks_reordered"},
		{[]string{"a", "b", "a"}, []string{"b", "c"}, "body[0] removed, body[2] removed, body[1] added"},
	} {
		id := uint(100 + i)
		for _, texts := range [][]string{tc.old, tc.new} {
			if _, err := s.CreateRevision(ctx, ct, id, page(texts...), 1, "", "draft"); err != nil {
				t.Fatal(err)
			}
		}
		list, _ := s.ListRevisions(ctx, ct, id)
		diffs, err := s.DiffRevisions(ctx, list[1].ID, list[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, d := range diffs {
			got = append(got, d.Field+" "+d.Status)
		}
		if strings.Join(got, ", ") != tc.want {
			t.Errorf("%v to %v: got %v, want %s", tc.old, tc.new, got, tc.want)
		}
	}
}

// The two stored shapes of a single-value block must compare equal.
func TestDiffIgnoresPayloadShape(t *testing.T) {
	streamfield.ResetBlocks()
	blocks.RegisterAll()
	defer streamfield.ResetBlocks()

	s, _ := setup(t)
	ctx := context.Background()

	legacy := map[string]interface{}{
		"body": streamBody(map[string]interface{}{"type": "char", "value": map[string]interface{}{"value": "one"}}),
	}
	bare := map[string]interface{}{
		"body": streamBody(map[string]interface{}{"type": "char", "value": "one"}),
	}
	if _, err := s.CreateRevision(ctx, ct, 5, legacy, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRevision(ctx, ct, 5, bare, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListRevisions(ctx, ct, 5)
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := s.DiffRevisions(ctx, list[1].ID, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 0 {
		t.Errorf("payload shape alone reported as a change: %+v", diffs)
	}
}

func TestRestoreAndCompareWithLive(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()

	var restored map[string]interface{}
	s.SetLiveWriter(func(_ context.Context, ct string, id uint, data map[string]interface{}) error {
		restored = data
		return nil
	})
	live := map[string]interface{}{"title": "Live", "body": streamBody()}
	s.SetLiveReader(func(_ context.Context, _ string, _ uint) (map[string]interface{}, error) {
		return live, nil
	})

	snap := map[string]interface{}{"title": "Old title", "body": streamBody()}
	if _, err := s.CreateRevision(ctx, ct, 5, snap, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListRevisions(ctx, ct, 5)
	revID := list[0].ID

	res, err := s.CompareWithLive(ctx, revID)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasChanges {
		t.Error("expected changes vs live")
	}
	var found bool
	for _, d := range res.Fields {
		if d.Field == "title" && d.Status == versioning.DiffChanged {
			found = true
		}
	}
	if !found {
		t.Errorf("diff fields = %+v", res.Fields)
	}

	if err := s.RestoreRevision(ctx, revID); err != nil {
		t.Fatal(err)
	}
	if restored == nil || restored["title"] != "Old title" {
		t.Errorf("restored = %v", restored)
	}
	if rev, err := s.GetRevision(ctx, revID); err != nil || rev.IsPublished {
		t.Errorf("restoring marked the revision published (error %v)", err)
	}
}

func TestRestoreWithoutWriter(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	if _, err := s.CreateRevision(ctx, ct, 1, map[string]interface{}{"a": 1}, 1, "", "draft"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListRevisions(ctx, ct, 1)
	if err := s.RestoreRevision(ctx, list[0].ID); err == nil {
		t.Error("restore without writer should fail")
	}
}
