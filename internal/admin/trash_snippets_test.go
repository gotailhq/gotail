package admin_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// The code of a project deletes entries and brings them back with GORM, and the admin shows the same trash bin.
func TestTheTrashBinHasWhatCodeHasDeleted(t *testing.T) {
	env := newEnv(t)
	must := func(errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(n int) *book {
		return &book{ISBN: fmt.Sprint(n), Code: new(fmt.Sprint(n)), Shelf: fmt.Sprint(n), Grade: new(1)}
	}
	books := []*book{number(1), number(2), number(3), number(4)}
	must(env.db.Create(&books).Error)
	wants := func(want string) {
		t.Helper()
		if got, _ := trashList(t, env, env.admin, ""); got != want {
			t.Errorf("the trash bin has %q, want %q", got, want)
		}
	}
	there := func() (all []string) {
		t.Helper()
		must(env.db.Model(&book{}).Order("id").Pluck("isbn", &all).Error)
		return all
	}

	entry := throwAway(t, env, env.admin, fmt.Sprint("snippets/test_books/", books[0].ID))
	wants("Books 1 (Admin User)")
	var deleted book
	must(env.db.Unscoped().Where("deleted_at IS NOT NULL").First(&deleted).Error)
	if deleted.ISBN != "1" || len(there()) != 3 {
		t.Errorf("GORM finds %q in the trash bin, and %q beside it", deleted.ISBN, there())
	}
	restore(t, env, env.admin, entry, nil)
	if wants(""); len(there()) != 4 {
		t.Errorf("%q are there", there())
	}
	for range 2 { // and code brings it back, while nobody looks at the trash bin
		throwAway(t, env, env.admin, fmt.Sprint("snippets/test_books/", books[0].ID))
		if n := int64(0); env.db.Model(&trash.Entry{}).Count(&n).Error != nil || n != 1 {
			t.Errorf("one deleted book is %d times in the trash bin", n)
		}
		must(env.db.Unscoped().Model(books[0]).Update("deleted_at", nil).Error)
	}

	must(env.db.Delete(books[1]).Error, env.db.Delete(books[2]).Error)
	wants("Books 3 (<nil>), Books 2 (<nil>)")
	wants("Books 3 (<nil>), Books 2 (<nil>)") // and not twice
	must(env.db.Unscoped().Model(books[1]).Update("deleted_at", nil).Error)
	wants("Books 3 (<nil>)")
	must(env.db.Unscoped().Delete(books[2]).Error)
	wants("")

	entry = throwAway(t, env, env.admin, fmt.Sprint("snippets/test_books/", books[1].ID))
	if _, err := versioning.NewStore(env.db).CreateRevision(t.Context(), "snippet:test_books", books[1].ID, "x", 1, "", ""); err != nil {
		t.Fatal(err)
	}
	must(env.db.Create(&book{ISBN: "9", Code: new("9"), Shelf: "9", Alias: new("Red"), Grade: new(1)}).Error)
	if w, out := doJSON(t, env, "DELETE", entry, env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, out)
	}
	var rows, revisions int64
	must(env.db.Unscoped().Model(&book{}).Where("id = ?", books[1].ID).Count(&rows).Error,
		env.db.Model(&versioning.Revision{}).Where("object_id = ? AND content_type = ?", books[1].ID, "snippet:test_books").Count(&revisions).Error)
	if rows+revisions != 0 {
		t.Errorf("deleted for good, and %d rows and %d revisions are left", rows, revisions)
	}
}

// They go with their history. One that a table of the project needs stays, and so does one that code brings back at the same moment.
func TestManyEntriesLeaveTheTrashBinAtOnce(t *testing.T) {
	env := newEnv(t)
	testutil.KeepForeignKeys(t, env.db)
	var books []*book
	for i := range 6 {
		books = append(books, &book{ISBN: fmt.Sprint(i), Shelf: fmt.Sprint(i), Grade: new(1)})
	}
	if err := errors.Join(env.db.Create(&books).Error, env.db.Delete(&books).Error, env.db.Exec("CREATE TABLE loans (book_id bigint REFERENCES test_books (id))").Error,
		env.db.Exec("INSERT INTO loans VALUES (?)", books[2].ID).Error); err != nil {
		t.Fatal(err)
	}
	for _, b := range books {
		if _, err := versioning.NewStore(env.db).CreateRevision(t.Context(), "snippet:test_books", b.ID, "x", 1, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	n, err := env.server.EmptyTrash(t.Context(), func(q *gorm.DB) *gorm.DB {
		if err := env.db.Unscoped().Model(books[4]).Update("deleted_at", nil).Error; err != nil {
			t.Error(err)
		}
		return q
	})
	if n != 5 || err == nil || !strings.HasPrefix(err.Error(), "“2” stays in the trash bin: ") || strings.Count(err.Error(), "stays") != 1 {
		t.Errorf("%d are gone, %v", n, err)
	}
	var left, there []string
	var versions []uint
	if err := errors.Join(env.db.Unscoped().Model(&book{}).Order("id").Pluck("isbn", &left).Error, env.db.Model(&book{}).Pluck("isbn", &there).Error,
		env.db.Model(&versioning.Revision{}).Where("content_type = 'snippet:test_books'").Order("object_id").Pluck("object_id", &versions).Error); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(left, there, versions) != fmt.Sprint([]string{"2", "4"}, []string{"4"}, []uint{books[2].ID, books[4].ID}) {
		t.Errorf("left are %v, of which %v are not deleted, and the history has %v", left, there, versions)
	}
	if got, _ := trashList(t, env, env.admin, ""); got != "Books 2 (<nil>)" {
		t.Errorf("the trash bin has %q", got)
	}
}

// Without a DeletedAt it is the same as with GORM: the row is gone.
func TestAnEntryWithoutADeletedAtIsGoneRightAway(t *testing.T) {
	env := newEnv(t)
	hasTrash := map[string]any{}
	for _, one := range ask(t, env, "GET", "/admin/api/snippet-types", nil)["types"].([]any) {
		one := one.(map[string]any)
		hasTrash[one["table"].(string)] = one["has_trash"]
	}
	if hasTrash["test_authors"] != true || hasTrash["test_books"] != true || hasTrash["test_shelves"] != nil {
		t.Errorf("the trash bin is there for %v", hasTrash)
	}
	made := ask(t, env, "POST", "/admin/api/snippets/test_shelves", map[string]string{"name": "Sea"})
	path := fmt.Sprint("/admin/api/snippets/test_shelves/", made["id"])
	ask(t, env, "PUT", path, map[string]string{"name": "The sea"})
	if w, out := doJSON(t, env, "DELETE", path, env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("deleting it: %d %v", w.Code, out)
	}
	var rows, versions int64
	if err := errors.Join(env.db.Table("test_shelves").Count(&rows).Error, env.db.Model(&versioning.Revision{}).Where("content_type = ?", "snippet:test_shelves").Count(&versions).Error); err != nil || rows+versions != 0 {
		t.Errorf("%d rows and %d versions are left, %v", rows, versions, err)
	}
	if got, out := trashList(t, env, env.admin, ""); got != "" || strings.Contains(fmt.Sprint(out["kinds"]), "test_shelves") || !strings.Contains(fmt.Sprint(out["kinds"]), "test_authors") {
		t.Errorf("the trash bin has %q, for the kinds %v", got, out["kinds"])
	}
	if w, _ := doJSON(t, env, "DELETE", path, env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleting it again: %d", w.Code)
	}
}

func TestAnEntryWhoseValueIsTakenStaysInTheTrashBin(t *testing.T) {
	env := newEnv(t)
	red := &book{ISBN: "1", Shelf: "1", Alias: new("Red"), Grade: new(1)}
	if err := env.db.Create(red).Error; err != nil {
		t.Fatal(err)
	}
	entry := throwAway(t, env, env.admin, fmt.Sprint("snippets/test_books/", red.ID))
	// The database lets an alias go when its book is deleted, and the number not.
	if w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_books", env.admin, map[string]string{"isbn": "1", "shelf": "2", "place": "1", "grade": "1"}); w.Code != http.StatusConflict ||
		out["error"] != "ISBN is already taken by “1”, which is in the trash bin." {
		t.Errorf("%d %v", w.Code, out)
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_books", env.admin, map[string]string{"isbn": "2", "shelf": "2", "place": "1", "grade": "1", "alias": "Red"}); w.Code != http.StatusCreated {
		t.Fatal(w.Code, out)
	}
	if w, out := doJSON(t, env, "POST", entry+"/restore", env.admin, map[string]any{}); w.Code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "Alias is already taken by another entry.") {
		t.Errorf("%d %v", w.Code, out)
	}
	if got, _ := trashList(t, env, env.admin, ""); got != "Books 1 (Admin User)" {
		t.Errorf("the trash bin has %q", got)
	}
}

// A project may have deleted rows for years before it had GoTail, and not to lose them. What it deleted lately gets the whole time that
// something stays in the trash bin.
func TestWhatWasDeletedLongAgoStays(t *testing.T) {
	for _, days := range []int{30, -1} { // by default, and without an end
		t.Run(fmt.Sprint(days), func(t *testing.T) {
			env := newEnv(t)
			env.server.TrashDays = days
			now := time.Now()
			for i, at := range []time.Time{now.AddDate(-2, 0, 0), now.AddDate(0, 0, -10), now.Add(-time.Hour)} {
				one := &book{ISBN: fmt.Sprint(i), Shelf: fmt.Sprint(i), Grade: new(1)}
				if err := errors.Join(env.db.Create(one).Error, env.db.Unscoped().Model(one).Update("deleted_at", at).Error); err != nil {
					t.Fatal(err)
				}
			}
			tooOld := func(q *gorm.DB) *gorm.DB { return q.Where("deleted_at < ?", time.Now().UTC().AddDate(0, 0, -30)) }
			left := func() string {
				var isbns []string
				if err := env.db.Unscoped().Model(&book{}).Order("isbn").Pluck("isbn", &isbns).Error; err != nil {
					t.Fatal(err)
				}
				return fmt.Sprint(isbns)
			}
			if n, err := env.server.EmptyTrash(t.Context(), tooOld); err != nil || n != 0 || left() != "[0 1 2]" {
				t.Errorf("%d rows are gone, %v", n, err)
			}
			var entries []trash.Entry
			if err := env.db.Order("object_id").Find(&entries).Error; err != nil || len(entries) != 2 {
				t.Fatalf("%+v, %v", entries, err)
			}
			if first, second := time.Since(entries[0].DeletedAt), time.Since(entries[1].DeletedAt); first > time.Minute || second < 50*time.Minute || second > 70*time.Minute {
				t.Errorf("they were deleted %v and %v ago", first, second)
			}
			everything := func(q *gorm.DB) *gorm.DB { return q }
			if n, err := env.server.EmptyTrash(t.Context(), everything); err != nil || n != 2 || left() != "[0]" {
				t.Errorf("%d rows are gone, and %s are left, %v", n, left(), err)
			}
		})
	}
}
