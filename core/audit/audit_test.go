package audit

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gotailhq/gotail/internal/testutil"
)

func newStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	db := testutil.NewTestDB(t)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	return NewStore(db), context.Background()
}

func TestRecordAssignsTimestampAndID(t *testing.T) {
	sto, ctx := newStore(t)
	user := uint(7)
	if err := sto.Record(ctx, Entry{UserID: &user, Action: "page.publish", ObjectType: "page", Status: 200}); err != nil {
		t.Fatal(err)
	}
	entries, total, err := sto.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(entries) != 1 {
		t.Fatalf("stored %d entries (total %d), want 1", len(entries), total)
	}
	e := entries[0]
	if e.ID == 0 {
		t.Error("no id assigned")
	}
	if e.CreatedAt.IsZero() {
		t.Error("no timestamp assigned")
	}
	if e.UserID == nil || *e.UserID != 7 || e.Action != "page.publish" {
		t.Errorf("stored entry = %+v", e)
	}
}

func TestRecordRequiresAction(t *testing.T) {
	sto, ctx := newStore(t)
	if err := sto.Record(ctx, Entry{Action: ""}); err == nil {
		t.Error("an entry without an action was accepted")
	}
}

// TestSecretsAreNeverStored: an audit log is readable by anyone with
// audit:view, so a password that reaches Details must not survive.
func TestSecretsAreNeverStored(t *testing.T) {
	sto, ctx := newStore(t)
	err := sto.Record(ctx, Entry{
		Action:  "user.update",
		Details: `{"summary":"Changed account","password":"hunter2","password_hash":"$2a$10$abcdef"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, _, err := sto.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	got := entries[0].Details
	if strings.Contains(got, "hunter2") || strings.Contains(got, "$2a$10$") {
		t.Errorf("a secret was stored: %s", got)
	}
	if !strings.Contains(got, "redacted") {
		t.Errorf("the entry was not marked as redacted: %s", got)
	}

	// An innocuous details value is kept as written.
	if err := sto.Record(ctx, Entry{Action: "page.update", Details: `{"summary":"Saved “Home”"}`}); err != nil {
		t.Fatal(err)
	}
	entries, _, _ = sto.List(ctx, Filter{Action: "page.update"})
	if len(entries) != 1 || !strings.Contains(entries[0].Details, "Saved") {
		t.Errorf("innocuous details were altered: %+v", entries)
	}
}

func TestDetailsAreBounded(t *testing.T) {
	sto, ctx := newStore(t)
	long := `{"summary":"` + strings.Repeat("x", 5000) + `"}`
	if err := sto.Record(ctx, Entry{Action: "page.update", Details: long}); err != nil {
		t.Fatal(err)
	}
	entries, _, _ := sto.List(ctx, Filter{})
	if n := len(entries[0].Details); n > 2000 {
		t.Errorf("details kept %d characters, want at most 2000", n)
	}
}

func TestListFiltersAndPaging(t *testing.T) {
	sto, ctx := newStore(t)
	alice, bob := uint(1), uint(2)
	seed := []Entry{
		{UserID: &alice, Action: "page.publish", ObjectType: "page", Status: 200, Details: `{"summary":"Published “Home”"}`},
		{UserID: &alice, Action: "page.delete", ObjectType: "page", Status: 204},
		{UserID: &bob, Action: "user.create", ObjectType: "user", Status: 201, IPAddress: "10.0.0.9"},
		{Action: ActionLoginFailed, ObjectType: "user", Status: 401, Details: `{"summary":"Failed sign-in for a@b.test","email":"a@b.test"}`},
		{UserID: &bob, Action: ActionViewForbidden, ObjectType: "permission", Status: 403, Details: `{"summary":"Refused user:manage on PUT /admin/api/users/2"}`},
	}
	for _, e := range seed {
		if err := sto.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name   string
		filter Filter
		want   int
	}{
		{"no filter", Filter{}, 5},
		{"by action", Filter{Action: "page.publish"}, 1},
		{"by object type", Filter{ObjectType: "user"}, 2}, // user.create + login.failed
		{"by user", Filter{UserID: 2}, 2},                 // user.create + access.denied
		{"refusals only", Filter{FailedOnly: true}, 2},    // login.failed + access.denied
		{"search in details", Filter{Query: "Failed sign-in"}, 1},
		{"search in action", Filter{Query: "page."}, 2},
		{"search in ip", Filter{Query: "10.0.0.9"}, 1},
		{"search with a wildcard", Filter{Query: "%"}, 0},
		// Word by word: every word must match somewhere, the order does not matter,
		// and the words may land in different columns.
		{"search two words of an action", Filter{Query: "page delete"}, 1},
		{"search two words in the other order", Filter{Query: "delete page"}, 1},
		{"search a word of the action and one of the details", Filter{Query: "page Published"}, 1},
		{"search a repeated word", Filter{Query: "page page"}, 2},
		{"search a word that matches nothing", Filter{Query: "page nowhere"}, 0},
		// A word may also match the account that acted, resolved by the caller.
		{"search a word naming the actor", Filter{Query: "anna", ActorsByWord: map[string][]uint{"anna": {2}}}, 2},
		{"search the actor and a word of the action", Filter{Query: "anna page.delete", ActorsByWord: map[string][]uint{"anna": {2}}}, 0},
		{"search the actor and a word they wrote", Filter{Query: "anna permission", ActorsByWord: map[string][]uint{"anna": {2}}}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries, total, err := sto.List(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			if int(total) != tc.want || len(entries) != tc.want {
				t.Errorf("got %d entries (total %d), want %d", len(entries), total, tc.want)
			}
		})
	}

	// Paging: newest first, two per page.
	page1, total, err := sto.List(ctx, Filter{Page: 1, PerPage: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(page1) != 2 {
		t.Fatalf("page 1 = %d entries (total %d), want 2 of 5", len(page1), total)
	}
	page3, _, err := sto.List(ctx, Filter{Page: 3, PerPage: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page3) != 1 {
		t.Errorf("page 3 = %d entries, want 1", len(page3))
	}
	// The newest entry (the refused attempt) comes first.
	if page1[0].Action != ActionViewForbidden {
		t.Errorf("newest first is not respected: %v", page1[0].Action)
	}
}

func TestActionsListsDistinctValues(t *testing.T) {
	sto, ctx := newStore(t)
	for _, a := range []string{"page.publish", "page.publish", "user.create"} {
		if err := sto.Record(ctx, Entry{Action: a}); err != nil {
			t.Fatal(err)
		}
	}
	actions, err := sto.Actions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 2 || actions[0] != "page.publish" || actions[1] != "user.create" {
		t.Errorf("actions = %v, want two sorted distinct values", actions)
	}
}

func TestPurgeBefore(t *testing.T) {
	sto, ctx := newStore(t)
	old := time.Now().UTC().AddDate(0, 0, -100)
	recent := time.Now().UTC()
	if err := sto.Record(ctx, Entry{Action: "page.publish", CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := sto.Record(ctx, Entry{Action: "page.update", CreatedAt: recent}); err != nil {
		t.Fatal(err)
	}
	n, err := sto.PurgeBefore(ctx, time.Now().UTC().AddDate(0, 0, -90))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("purged %d entries, want 1", n)
	}
	entries, total, _ := sto.List(ctx, Filter{})
	if total != 1 || entries[0].Action != "page.update" {
		t.Errorf("after the purge: %d entries, %+v", total, entries)
	}
}

func TestStoreWithoutDatabase(t *testing.T) {
	var sto *Store
	if err := sto.Record(context.Background(), Entry{Action: "x"}); err == nil {
		t.Error("a nil store accepted a record")
	}
	if _, _, err := sto.List(context.Background(), Filter{}); err == nil {
		t.Error("a nil store accepted a list")
	}
}
