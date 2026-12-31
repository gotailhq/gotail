package media_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/internal/logs"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// binOf lists the trash bin as the admin has it: the kind and the title of each entry.
func binOf(t *testing.T, db *gorm.DB) (all []string) {
	t.Helper()
	var entries []trash.Entry
	if err := db.Order("kind, title").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		all = append(all, e.Kind+" "+e.Title)
	}
	return all
}

func formerRows(t *testing.T, db *gorm.DB) (all []media.FormerFile) {
	t.Helper()
	if err := db.Order("id").Find(&all).Error; err != nil {
		t.Fatal(err)
	}
	return all
}

func TestGORMPutsFilesIntoTheTrashBinAndBringsThemBack(t *testing.T) {
	defer hooks.Reset()
	store, db, dir := newTrashStore(t, nil)
	a := string(makeJPEG(t, 80, 40))
	photo := media.Image{Title: "The quay", Upload: strings.NewReader(a)}
	menu := media.Document{Title: "Menu", Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := errors.Join(db.Create(&photo).Error, db.Create(&menu).Error); err != nil {
		t.Fatal(err)
	}
	var heard []string
	hooks.AfterDelete(func(_ context.Context, img *media.Image) error {
		heard = append(heard, fmt.Sprint("deleted ", img.Title, " ", img.DeletedAt.Valid))
		return nil
	}, &media.Image{})
	hooks.AfterSave(func(_ context.Context, img *media.Image) error {
		heard = append(heard, "saved "+img.Title+" with "+fmt.Sprint(len(readStored(t, store.Storage(), img.File))))
		return nil
	}, &media.Image{})

	for _, row := range []any{&photo, &menu} {
		if result := db.Delete(row); result.Error != nil || result.RowsAffected != 1 {
			t.Fatal(result.Error, result.RowsAffected)
		}
	}
	if !photo.DeletedAt.Valid || !menu.DeletedAt.Valid {
		t.Errorf("the structs do not say so: %v, %v", photo.DeletedAt, menu.DeletedAt)
	}
	var trashed []media.Image
	if err := db.Unscoped().Where("deleted_at IS NOT NULL").Find(&trashed).Error; err != nil || len(trashed) != 1 || trashed[0].Title != "The quay" || trashed[0].File != photo.File {
		t.Errorf("in the trash bin are %+v, %v", trashed, err)
	}
	if err := db.First(&media.Image{}, photo.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("GORM still finds the image: %v", err)
	}
	if got := binOf(t, db); !slices.Equal(got, []string{"document Menu", "image The quay"}) {
		t.Errorf("the trash bin has %q", got)
	}
	if files := filesIn(t, dir); slices.ContainsFunc(files, func(f string) bool { return !strings.HasPrefix(f, "trash/") }) {
		t.Errorf("there are %q", files)
	}
	if result := db.Delete(&media.Image{ID: photo.ID}); result.Error != nil || result.RowsAffected != 0 {
		t.Errorf("deleting it again: %v, %d rows", result.Error, result.RowsAffected)
	}

	if result := db.Unscoped().Model(&photo).Update("deleted_at", nil); result.Error != nil || result.RowsAffected != 1 || photo.DeletedAt.Valid {
		t.Errorf("bringing it back: %v, %d rows, %v", result.Error, result.RowsAffected, photo.DeletedAt)
	}
	menu.DeletedAt, menu.Title = gorm.DeletedAt{}, "New menu"
	if err := db.Unscoped().Save(&menu).Error; err != nil {
		t.Fatal(err)
	}
	var doc media.Document
	if err := db.First(&doc, menu.ID).Error; err != nil || doc.Title != "New menu" || readStored(t, store.Storage(), doc.File) != "Fish" {
		t.Errorf("the document is %+v, %v", doc, err)
	}
	if got := storedImage(t, db, photo.ID); got.File != "images/original/the-quay.jpg" || readStored(t, store.Storage(), got.File) != a {
		t.Errorf("the image is %+v", got)
	}
	if bin, former := binOf(t, db), formerRows(t, db); len(bin)+len(former) != 0 || !slices.Equal(filesIn(t, dir), []string{"documents/menu.txt", "images/original/the-quay.jpg"}) {
		t.Errorf("the trash bin has %q, there are %+v and %q", bin, former, filesIn(t, dir))
	}
	if _, err := store.Thumbnail(t.Context(), photo.ID); err != nil {
		t.Error(err)
	}

	// For good: one that is in the library, and one that is in the trash bin.
	if err := errors.Join(db.Unscoped().Delete(&photo).Error, db.Delete(&menu).Error, db.Unscoped().Delete(&menu).Error); err != nil {
		t.Fatal(err)
	}
	var left, copies int64
	err := errors.Join(db.Unscoped().Model(&media.Image{}).Count(&left).Error, db.Model(&media.StoredRendition{}).Count(&copies).Error)
	if bin, former := binOf(t, db), formerRows(t, db); err != nil || left+copies != 0 || len(bin)+len(former) != 0 || len(filesIn(t, dir)) != 0 {
		t.Errorf("%d images and %d copies are left, %q, %+v and %q, %v", left, copies, bin, former, filesIn(t, dir), err)
	}
	if want := []string{"deleted The quay true", "saved The quay with " + fmt.Sprint(len(a)), "deleted The quay false"}; !slices.Equal(heard, want) {
		t.Errorf("the signals are %q, want %q", heard, want)
	}
}

func TestGORMDeletesAndRestoresManyFiles(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	var images []media.Image
	for i := range 30 {
		images = append(images, media.Image{Title: fmt.Sprintf("old %02d", i), Upload: bytes.NewReader(rampPNG(t, 4+i, 4))})
	}
	images = append(images, media.Image{Title: "new", Upload: bytes.NewReader(rampPNG(t, 9, 9))})
	if err := db.Create(&images).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&images[3]).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&media.Image{}).Error; !errors.Is(err, gorm.ErrMissingWhereClause) {
		t.Errorf("deleting all without a condition: %v", err)
	}
	if result := db.Where("title LIKE ?", "old%").Delete(&media.Image{}); result.Error != nil || result.RowsAffected != 29 {
		t.Errorf("deleting many: %v, %d rows", result.Error, result.RowsAffected)
	}
	if bin := binOf(t, db); len(bin) != 30 || !slices.Equal(filesIn(t, dir)[:2], []string{"images/original/new.png", "images/renditions/new.max-400x400.format-webp.webp"}) {
		t.Errorf("the trash bin has %q, and there are %q", bin, filesIn(t, dir)[:2])
	}
	result := db.Unscoped().Model(&media.Image{}).Where("title LIKE ?", "old%").Updates(map[string]any{"DeletedAt": nil, "alt_text": "back again"})
	if result.Error != nil || result.RowsAffected != 30 || len(binOf(t, db)) != 0 {
		t.Errorf("restoring many: %v, %d rows, the trash bin has %q", result.Error, result.RowsAffected, binOf(t, db))
	}
	for i, img := range images[:30] {
		if got := storedImage(t, db, img.ID); got.AltText != "back again" || got.File != img.File || readStored(t, store.Storage(), got.File) != string(rampPNG(t, 4+i, 4)) {
			t.Errorf("image %d is %+v", i, got)
		}
	}
	if result := db.Delete(&images); result.Error != nil || result.RowsAffected != 31 || !images[30].DeletedAt.Valid {
		t.Errorf("deleting a list: %v, %d rows", result.Error, result.RowsAffected)
	}
	if result := db.Unscoped().Where("1 = 1").Delete(&media.Image{}); result.Error != nil || result.RowsAffected != 31 || len(filesIn(t, dir)) != 0 {
		t.Errorf("deleting all for good: %v, %d rows, there are %q", result.Error, result.RowsAffected, filesIn(t, dir))
	}
}

// PostgreSQL gives every statement the rows in an order of its own. Then each of two could have what the other one waits for.
func TestTwoStatementsAboutTheSameFilesDoNotWaitForEachOther(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	if db.Dialector.Name() != "postgres" {
		t.Skip("SQLite lets only one write at a time")
	}
	for _, id := range []uint{3, 2, 1} { // whoever reads the whole table finds the last one first
		testutil.Stored(t, db, media.Document{ID: id, Title: "Menu", File: fmt.Sprint(id)})
	}
	somebody := db.Begin()
	if err := somebody.Exec("SELECT 1 FROM gotail_documents WHERE id = 2 FOR UPDATE").Error; err != nil {
		t.Fatal(err)
	}
	both := make(chan error, 2)
	go func() { both <- db.Where("title = 'Menu'").Delete(&media.Document{}).Error }()
	go func() {
		both <- db.Connection(func(tx *gorm.DB) error {
			return errors.Join(tx.Exec("SET enable_seqscan = off").Error, tx.Exec("SET enable_bitmapscan = off").Error, tx.Delete(&media.Document{}, []uint{1, 2, 3}).Error)
		})
	}()
	const waiting = "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'"
	for n, end := 0, time.Now().Add(10*time.Second); n < 2 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if err := db.Raw(waiting).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(somebody.Rollback().Error, <-both, <-both); err != nil {
		t.Error(err)
	}
}

// All sizes of a picture go along, however many there are of all pictures together.
func TestTheSizesOfManyPicturesAreDeletedForGood(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	var images []media.Image
	for i := range 6 {
		images = append(images, media.Image{Title: fmt.Sprint("Quay ", i), Upload: bytes.NewReader(rampPNG(t, 20+i, 10))})
	}
	if err := db.Create(&images).Error; err != nil {
		t.Fatal(err)
	}
	var sizes []media.StoredRendition
	for _, img := range images {
		for n := range 200 {
			sizes = append(sizes, media.StoredRendition{ImageID: img.ID, FilterSpec: fmt.Sprint("width-", n+1), Source: img.File, File: fmt.Sprintf("images/renditions/%d-%d.png", img.ID, n)})
		}
	}
	if err := errors.Join(db.CreateInBatches(&sizes, 200).Error, db.Delete(&images).Error, db.Unscoped().Delete(&images).Error); err != nil {
		t.Fatal(err)
	}
	var left int64
	if err := db.Model(&media.StoredRendition{}).Count(&left).Error; err != nil || left != 0 {
		t.Errorf("%d sizes are left, %v", left, err)
	}
}

// Code counts or reads some images first, and goes on with the same handle.
func TestAHandleThatHasReadDeletesImagesToo(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	var n int64
	var one media.Image
	var some []media.Image
	for what, do := range map[string]func(q *gorm.DB) *gorm.DB{
		"Count, Delete": func(q *gorm.DB) *gorm.DB {
			q = q.Model(&media.Image{}).Where("title = 'Old'")
			q.Count(&n)
			return q.Delete(&media.Image{})
		},
		"Find, Delete":  func(q *gorm.DB) *gorm.DB { return q.Where("title = 'Old'").Find(&some).Delete(&some) },
		"First, Delete": func(q *gorm.DB) *gorm.DB { return q.Order("id DESC").First(&one).Delete(&one) },
	} {
		for _, db := range []*gorm.DB{db, db.Session(&gorm.Session{SkipDefaultTransaction: true})} {
			one, some = media.Image{}, nil
			img := media.Image{Title: "New", Upload: bytes.NewReader(rampPNG(t, 9, 9))}
			old := media.Image{Title: "Old", Upload: bytes.NewReader(rampPNG(t, 9, 9))}
			if err := errors.Join(db.Create(&img).Error, db.Create(&old).Error); err != nil {
				t.Fatal(err)
			}
			if done := do(db); done.Error != nil || done.RowsAffected != 1 || storedImage(t, db, img.ID).Title != "New" || !slices.Equal(binOf(t, db), []string{"image Old"}) {
				t.Errorf("%s: %d rows, %v, and the trash bin has %q", what, done.RowsAffected, done.Error, binOf(t, db))
			}
			all := db.Model(&media.Image{})
			all.Count(&n)
			if err := all.Delete(&media.Image{}).Error; !errors.Is(err, gorm.ErrMissingWhereClause) || storedImage(t, db, img.ID).Title != "New" {
				t.Errorf("without a condition: %v", err)
			}
			if err := db.Unscoped().Where("1 = 1").Delete(&media.Image{}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Nobody knows when a transaction of the project ends, or whether it does. The files follow afterwards.
func TestFilesFollowATransactionOfTheProject(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	address, thinksAgain := img.File, errors.New("no")
	settle := func() {
		t.Helper()
		if err := store.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	isOnline := func() bool {
		t.Helper()
		there, err := store.Storage().Exists(t.Context(), address)
		if err != nil {
			t.Fatal(err)
		}
		return there
	}
	remove := func(tx *gorm.DB) error { return tx.Delete(&media.Image{ID: img.ID}).Error }
	restore := func(tx *gorm.DB) error {
		return tx.Unscoped().Model(&media.Image{ID: img.ID}).Update("deleted_at", nil).Error
	}
	in := func(steps ...func(tx *gorm.DB) error) {
		t.Helper()
		err := db.Transaction(func(tx *gorm.DB) error {
			for _, step := range steps {
				if err := step(tx); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil && !errors.Is(err, thinksAgain) {
			t.Fatal(err)
		}
	}
	giveUp := func(*gorm.DB) error { return thinksAgain }

	in(remove, giveUp)
	if settle(); !isOnline() || len(binOf(t, db)) != 0 || storedImage(t, db, img.ID).File != address {
		t.Error("a deletion that did not happen has left something")
	}
	in(remove)
	if !isOnline() {
		t.Error("the file is gone before anybody knows how the transaction ends")
	}
	if settle(); isOnline() || len(binOf(t, db)) != 1 {
		t.Error("the file is still online")
	}
	in(restore, giveUp)
	if settle(); isOnline() || len(binOf(t, db)) != 1 {
		t.Error("a restore that did not happen has left something")
	}

	in(restore)
	if isOnline() {
		t.Error("the file is back before anybody knows how the transaction ends")
	}
	if now(t, store, address) != a || !isOnline() || len(formerRows(t, db)) != 0 { // a visitor does not wait
		t.Error("the file is not back")
	}
	in(remove)
	settle()
	in(restore)
	if rd, err := store.MakeRendition(t.Context(), img.ID, "width-20"); err != nil || rd.Width != 20 || !isOnline() {
		t.Errorf("no copy of a file that is on its way back: %+v, %v", rd, err)
	}

	in(remove, restore)
	if settle(); !isOnline() || len(formerRows(t, db))+len(binOf(t, db)) != 0 {
		t.Errorf("deleted and restored at once: there are %+v", formerRows(t, db))
	}
	in(remove)
	settle()
	in(restore, remove)
	if settle(); isOnline() || len(formerRows(t, db)) != 1 || len(binOf(t, db)) != 1 {
		t.Errorf("restored and deleted at once: there are %+v", formerRows(t, db))
	}
	replace := func(tx *gorm.DB) error {
		var now media.Image
		if err := tx.First(&now, img.ID).Error; err != nil {
			return err
		}
		now.Upload = strings.NewReader(b)
		return tx.Save(&now).Error
	}
	in(restore, replace)
	settle()
	got := storedImage(t, db, img.ID)
	former, err := store.FormerFiles(t.Context(), "image", img.ID)
	if err != nil || len(former) != 1 || former[0].File != address || got.Width != 20 || readStored(t, store.Storage(), got.File) != b || now(t, store, address) != b {
		t.Errorf("restored and replaced at once: the image is %+v, and it had %+v, %v", got, former, err)
	}
	if err := store.UseAgain(t.Context(), former[0].ID); err != nil || readStored(t, store.Storage(), address) != a {
		t.Errorf("the file from before is lost, %v", err)
	}
	in(func(tx *gorm.DB) error { return tx.Unscoped().Delete(&media.Image{ID: img.ID}).Error })
	if err := store.FinishDeleting(t.Context()); err != nil || len(filesIn(t, dir)) != 0 || len(formerRows(t, db)) != 0 {
		t.Errorf("there are %q and %+v, %v", filesIn(t, dir), formerRows(t, db), err)
	}
}

// A step may have moved a file before its transaction has failed. Then the row is wrong about where the file is.
func TestNoFileIsLostAfterAStepThatIsNotStored(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	a := string(makeJPEG(t, 80, 40))
	img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
	if err := errors.Join(db.Create(&img).Error, db.Delete(&img).Error); err != nil {
		t.Fatal(err)
	}
	kept := keptFile(t, db, trash.Image, img.ID)
	for name, c := range map[string]struct {
		row    map[string]any
		online string // what is at the address
		kept   string
	}{
		"it is home already":          {map[string]any{"is_back": true, "is_deleted": false, "is_online": true, "is_kept": true}, a, ""},
		"half of it is home":          {map[string]any{"is_back": true, "is_deleted": false, "is_online": false, "is_kept": true}, a[:len(a)/2], a},
		"it has gone already":         {map[string]any{"is_back": true, "is_deleted": false, "is_online": true, "is_kept": true}, "", a},
		"half of the second copy":     {map[string]any{"is_back": false, "is_deleted": true, "is_online": true, "is_kept": false}, a, a[:len(a)/2]},
		"the second copy is not kept": {map[string]any{"is_back": false, "is_deleted": true, "is_online": true, "is_kept": true}, a, ""},
	} {
		for _, next := range []string{"nothing", "deleted", "restored"} {
			storage := store.Storage()
			for path, content := range map[string]string{img.File: c.online, kept: c.kept} {
				err := storage.Delete(t.Context(), path)
				if err == nil && content != "" {
					err = storage.Save(t.Context(), path, strings.NewReader(content))
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			row := media.FormerFile{File: img.File, Kind: trash.Image, ObjectID: img.ID, Kept: kept, ReplacedAt: time.Now()}
			at := any(nil)
			if c.row["is_deleted"] == true {
				at = time.Now()
			}
			if err := errors.Join(db.Exec("DELETE FROM gotail_former_files").Error, db.Create(&row).Error, db.Model(&row).UpdateColumns(c.row).Error,
				db.Exec("UPDATE gotail_images SET deleted_at = ? WHERE id = ?", at, img.ID).Error); err != nil {
				t.Fatal(err)
			}
			err := error(nil)
			switch next {
			case "deleted":
				err = db.Delete(&media.Image{ID: img.ID}).Error
			case "restored":
				err = db.Unscoped().Model(&media.Image{ID: img.ID}).Update("deleted_at", nil).Error
			}
			if err := errors.Join(err, store.Settle(t.Context()), store.FinishDeleting(t.Context())); err != nil {
				t.Errorf("%s, then %s: %v", name, next, err)
			}
			if got, want := len(filesIn(t, dir)), 1; got != want {
				t.Errorf("%s, then %s: there are %q", name, next, filesIn(t, dir))
			}
			if err := db.Unscoped().Model(&media.Image{ID: img.ID}).Update("deleted_at", nil).Error; err != nil || readStored(t, storage, img.File) != a || len(formerRows(t, db)) != 0 {
				t.Errorf("%s, then %s: it does not come back, %v", name, next, err)
			}
		}
	}
}

// Its file would stay where it is.
func TestNothingGoesIntoTheTrashBinOrOutOfItByHand(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	live := media.Image{Title: "Mole", Upload: bytes.NewReader(rampPNG(t, 20, 10))}
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := errors.Join(db.Create(&live).Error, db.Create(&img).Error); err != nil {
		t.Fatal(err)
	}
	stale := img
	if err := db.Delete(&img).Error; err != nil {
		t.Fatal(err)
	}
	at := gorm.DeletedAt{Time: time.Now(), Valid: true}
	withFile := stale
	withFile.Upload = bytes.NewReader(rampPNG(t, 30, 10))
	stale.AltText = "Boats"
	const byHand, inTrash = "GoTail sets deleted_at itself", "“Quay” is in the trash bin"
	for name, c := range map[string]struct {
		do   func() *gorm.DB
		want string
	}{
		"Update":           {func() *gorm.DB { return db.Model(&live).Update("deleted_at", time.Now()) }, byHand},
		"Updates":          {func() *gorm.DB { return db.Model(&live).Updates(map[string]any{"DeletedAt": at}) }, byHand},
		"Create":           {func() *gorm.DB { return db.Create(&media.Image{Title: "x", File: "x.png", DeletedAt: at}) }, byHand},
		"Save":             {func() *gorm.DB { return db.Save(&stale) }, inTrash},
		"Save with a list": {func() *gorm.DB { return db.Save(&[]media.Image{live, stale}) }, inTrash},
		"Save with a file": {func() *gorm.DB { return db.Save(&withFile) }, inTrash},
		"with Unscoped":    {func() *gorm.DB { return db.Unscoped().Save(&withFile) }, inTrash},
		"a file in a map": {func() *gorm.DB {
			return db.Unscoped().Model(&stale).Updates(map[string]any{"Upload": bytes.NewReader(rampPNG(t, 5, 5))})
		}, inTrash},
		"a list with files": {func() *gorm.DB { return db.Save(&[]media.Image{withFile}) }, inTrash},
	} {
		if err := c.do().Error; err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// What says nothing about it is stored, and nothing else changes.
	img.AltText, live.DeletedAt, live.AltText = "Boats", at, "Stones"
	if err := errors.Join(db.Unscoped().Save(&img).Error, db.Unscoped().Save(&live).Error); err != nil {
		t.Fatal(err)
	}
	var got media.Image
	if err := db.Unscoped().First(&got, img.ID).Error; err != nil || !got.DeletedAt.Valid || got.AltText != "Boats" {
		t.Errorf("the image in the trash bin is %+v, %v", got, err)
	}
	if got := storedImage(t, db, live.ID); got.AltText != "Stones" || readStored(t, store.Storage(), got.File) != string(rampPNG(t, 20, 10)) {
		t.Errorf("the other one is %+v", got)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"images/original/mole.png", "images/renditions/mole.max-400x400.format-webp.webp", "trash/*", "trash/*.webp"}) || len(binOf(t, db)) != 1 {
		t.Errorf("there are %q, and the trash bin has %q", files, binOf(t, db))
	}
}

// Another program of the project knows the database, and not where the files are.
func TestFilesFollowAProgramThatDoesNotHaveThem(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	foreign := anotherProgram(t, db)
	doc := media.Document{Title: "Menu", Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	check := func(what string, result *gorm.DB, bin int, files ...string) {
		t.Helper()
		if err := store.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := filesIn(t, dir); result.Error != nil || result.RowsAffected != 1 || !slices.Equal(got, files) || len(binOf(t, db)) != bin {
			t.Errorf("%s: %v, %d rows, there are %q, and the trash bin has %q", what, result.Error, result.RowsAffected, got, binOf(t, db))
		}
	}
	check("deleting", foreign.Delete(&media.Document{ID: doc.ID}), 1, "trash/*")
	check("restoring", foreign.Unscoped().Model(&media.Document{ID: doc.ID}).Update("deleted_at", nil), 0, "documents/menu.txt")
	check("deleting again", foreign.Delete(&media.Document{ID: doc.ID}), 1, "trash/*")

	// It cannot know that the file is gone. The log says so once.
	var log strings.Builder
	logs.UseDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer logs.UseDefault(nil)
	if err := store.Storage().Delete(t.Context(), keptFile(t, db, trash.Document, doc.ID)); err != nil {
		t.Fatal(err)
	}
	check("restoring without a file", foreign.Unscoped().Model(&media.Document{ID: doc.ID}).Update("deleted_at", nil), 0)
	if err := store.Settle(t.Context()); err != nil || strings.Count(log.String(), "document 1 has come back from the trash bin without its file") != 1 {
		t.Errorf("the log says %q, %v", log.String(), err)
	}
	check("deleting it once more", foreign.Delete(&media.Document{ID: doc.ID}), 1)
	gone := foreign.Unscoped().Delete(&media.Document{ID: doc.ID})
	if err := store.FinishDeleting(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("deleting for good", gone, 0)
	if former := formerRows(t, db); len(former) != 0 {
		t.Errorf("there are %+v", former)
	}
}

// watchedImage has methods that GORM calls.
type watchedImage struct {
	media.Image
	Number string `gorm:"uniqueIndex"`
}

var watchedCalls []string

func (w *watchedImage) BeforeDelete(*gorm.DB) error {
	watchedCalls = append(watchedCalls, "before "+w.Title)
	if w.Title == "keep" {
		return errors.New("this one stays")
	}
	return nil
}

func TestAModelOfTheProjectGoesIntoTheTrashBin(t *testing.T) {
	defer media.RegisterImageModel(nil)
	media.RegisterImageModel(&watchedImage{})
	trash.UseDefault(true)
	defer trash.UseDefault(false)
	dir, db := t.TempDir(), testutil.NewTestDB(t, &watchedImage{}, &media.StoredRendition{}, &media.FormerFile{}, &trash.Entry{})
	store := media.NewStore(db, media.NewLocalBackend(dir))
	ctx := t.Context()
	create := func(title, number string) *watchedImage {
		t.Helper()
		img := &watchedImage{Image: media.Image{Title: title, Upload: bytes.NewReader(rampPNG(t, 20, 10))}, Number: number}
		if err := db.Create(img).Error; err != nil {
			t.Fatal(err)
		}
		return img
	}
	keep, quay := create("keep", "1"), create("quay", "2")
	if err := store.Delete(ctx, keep.ID); err == nil || !strings.Contains(err.Error(), "this one stays") {
		t.Errorf("BeforeDelete is not asked: %v", err)
	}
	if err := store.Delete(ctx, quay.ID); err != nil {
		t.Fatal(err)
	}
	err := db.Create(&watchedImage{Image: media.Image{Title: "new", Upload: bytes.NewReader(rampPNG(t, 20, 10))}, Number: "2"}).Error
	if err == nil || err.Error() != "Number is already taken by “quay”, which is in the trash bin." {
		t.Errorf("a number that is taken: %v", err)
	}
	e := lastTrashed(t, db)
	if err := store.Restore(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	var got watchedImage
	if err := db.First(&got, quay.ID).Error; err != nil || got.Number != "2" {
		t.Errorf("the image is %+v, %v", got, err)
	}
	// Code that knows only media.Image is about the same rows.
	if err := db.Delete(&media.Image{ID: quay.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := emptyTrash(ctx, store, db); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if want := []string{"before keep", "before quay"}; !slices.Equal(watchedCalls, want) {
		t.Errorf("BeforeDelete is called %q, want %q", watchedCalls, want)
	}
	if files := filesIn(t, dir); !slices.Equal(files, []string{"images/original/keep.png", "images/renditions/keep.max-400x400.format-webp.webp"}) {
		t.Errorf("there are %q", files)
	}
}

type ownDeletedAt struct {
	media.Image
	DeletedAt gorm.DeletedAt
}

func TestAModelHasNoDeletedAtOfItsOwn(t *testing.T) {
	defer media.RegisterImageModel(nil)
	defer func() {
		if v := recover(); !strings.Contains(fmt.Sprint(v), "ownDeletedAt cannot have a DeletedAt of its own") {
			t.Errorf("it says %v", v)
		}
	}()
	media.RegisterImageModel(&ownDeletedAt{})
}

// Another table may refer to a picture, and GORM saves that along.
func TestAnAssociationLeavesTheTrashBinAlone(t *testing.T) {
	type poster struct {
		ID      uint
		ImageID uint
		Image   media.Image
	}
	_, db, _ := newTrashStore(t, nil)
	if err := db.AutoMigrate(&poster{}); err != nil {
		t.Fatal(err)
	}
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(rampPNG(t, 20, 10))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	p := poster{Image: img}
	if err := errors.Join(db.Create(&p).Error, db.Delete(&img).Error); err != nil || p.ImageID != img.ID {
		t.Fatal(p, err)
	}
	if err := db.Save(&p).Error; err != nil || len(binOf(t, db)) != 1 {
		t.Errorf("saving the poster: %v, the trash bin has %q", err, binOf(t, db))
	}
	var got poster
	if err := db.Preload(clause.Associations).First(&got).Error; err != nil || got.ImageID != img.ID || got.Image.ID != 0 {
		t.Errorf("the poster is %+v, %v", got, err)
	}
	if err := db.Session(&gorm.Session{FullSaveAssociations: true}).Save(&p).Error; err == nil || !strings.Contains(err.Error(), "“Quay” is in the trash bin") {
		t.Errorf("saving the image along: %v", err)
	}
}
