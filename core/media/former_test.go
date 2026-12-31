package media_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/internal/cleancommit"
	"gotail.org/internal/logs"
	"gotail.org/internal/refusal"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// now is what somebody gets at an address: the file there, or the one that it leads to.
func now(t *testing.T, store *media.Store, path string) string {
	t.Helper()
	if there, err := store.Storage().Exists(t.Context(), path); err != nil {
		t.Fatal(err)
	} else if !there {
		if path, err = store.NowAt(t.Context(), path); err != nil {
			return err.Error()
		}
	}
	return readStored(t, store.Storage(), path)
}

func TestAnOldAddressLeadsToTheNewFile(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := t.Context()
	photos := []string{string(makeJPEG(t, 80, 40)), string(rampPNG(t, 60, 20)), string(makeJPEG(t, 30, 30))}
	img := media.Image{Title: "Quay", Upload: strings.NewReader(photos[0])}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	var originals, copies []string
	for i, photo := range photos {
		if i > 0 {
			img.Upload = strings.NewReader(photo)
			if err := db.Save(&img).Error; err != nil {
				t.Fatal(err)
			}
		}
		rd, err := store.MakeRendition(ctx, img.ID, "fill-10x10|format-png")
		if err != nil || rd.Source != img.File {
			t.Fatal(rd, err)
		}
		originals, copies = append(originals, img.File), append(copies, rd.File)
		for _, old := range originals {
			if now(t, store, old) != photo {
				t.Errorf("%s does not lead to photo %d", old, i)
			}
		}
		for _, old := range copies {
			if now(t, store, old) != readStored(t, store.Storage(), rd.File) {
				t.Errorf("%s does not lead to the copy of photo %d", old, i)
			}
		}
		thumbs, err := store.Thumbnails(ctx, []uint{img.ID})
		if err != nil || thumbs[img.ID] == nil || thumbs[img.ID].Source != img.File {
			t.Errorf("photo %d has the thumbnail %+v, %v", i, thumbs[img.ID], err)
		}
	}
	if slices.Sort(originals); len(slices.Compact(originals)) != 3 {
		t.Errorf("the addresses are %q", originals)
	}
	// Only the last one is online, with its two copies. Each of the others is kept with a thumbnail.
	if files := filesIn(t, dir); len(files) != 3+4 || !slices.Equal(files[3:], []string{"trash/*", "trash/*.webp", "trash/*", "trash/*.webp"}) {
		t.Errorf("there are %q", files)
	}

	doc := media.Document{Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	old := doc.File
	doc.Upload = fileOf("menu.txt", []byte("Salad"))
	if err := db.Save(&doc).Error; err != nil || doc.File == old || now(t, store, old) != "Salad" {
		t.Errorf("the old address %s leads to %q, %v", old, now(t, store, old), err)
	}
	if got := now(t, store, "documents/nobody.txt"); got != gorm.ErrRecordNotFound.Error() {
		t.Errorf("an address that never was: %q", got)
	}

	// Nobody else gets one of the old addresses.
	for _, title := range []string{"Quay", "Menu"} {
		again := media.Image{Title: title, Upload: strings.NewReader(photos[0])}
		if err := db.Create(&again).Error; err != nil || slices.Contains(originals, again.File) {
			t.Errorf("a new image is at %s, %v", again.File, err)
		}
	}
	again := media.Document{Upload: fileOf("menu.txt", []byte("Cake"))}
	if err := db.Create(&again).Error; err != nil || again.File == old || readStored(t, store.Storage(), again.File) != "Cake" {
		t.Errorf("a new document is at %s, %v", again.File, err)
	}
	if there, _ := store.Storage().Exists(ctx, old); there {
		t.Errorf("there is a file at %s again", old)
	}
}

// A program may have read an image long before it saves it, and somebody has replaced the file meanwhile.
func TestAPlainSaveBringsNoFormerFileBack(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	x := 7
	img := media.Image{Title: "Quay", OriginalFilename: "a.jpg", FocalPointX: &x, FocalPointY: &x, Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	other := media.Image{Title: "Mole", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := errors.Join(db.Create(&img).Error, db.Create(&other).Error); err != nil {
		t.Fatal(err)
	}
	read := storedImage(t, db, img.ID)
	img.Upload, img.OriginalFilename = bytes.NewReader(rampPNG(t, 20, 10)), "b.png"
	if err := db.Save(&img).Error; err != nil {
		t.Fatal(err)
	}
	check := func(name string, result *gorm.DB, alt string) {
		t.Helper()
		got := storedImage(t, db, img.ID)
		if result.Error != nil || got.AltText != alt || got.File != img.File || got.Width != 20 || got.Height != 10 || got.FileSize != img.FileSize || got.MimeType != "image/png" ||
			got.OriginalFilename != "b.png" || got.FocalPointX != nil || got.FocalPointY != nil {
			t.Errorf("%s: %v, the image is stored as %+v", name, result.Error, got)
		}
	}
	read.AltText = "one"
	check("Save", db.Save(&read), "one")
	read.AltText = "two"
	check("Updates", db.Model(&media.Image{ID: img.ID}).Updates(read), "two")
	read.AltText = "three"
	list := []media.Image{read, other}
	list[1].AltText = "the other one"
	check("Save with a list", db.Save(&list), "three")
	foreign := anotherProgram(t, db)
	read.AltText = "another program"
	check("Save of another program", foreign.Save(&read), "another program")
	list[0].AltText = "its list"
	check("its Save with a list", foreign.Save(&list), "its list")
	if got := storedImage(t, db, other.ID); got.AltText != "the other one" || got.File != other.File {
		t.Errorf("the other image is stored as %+v", got)
	}
	read.AltText = "four"
	tx := db.Model(&media.Image{ID: img.ID}).Updates(read)
	check("a statement that goes on", tx.Updates(media.Image{AltText: "five"}), "five")

	// But code can still say where a file is, and change what belongs to the one of today.
	now := storedImage(t, db, img.ID)
	now.File, now.FocalPointX = "images/original/own.png", &x
	if err := db.Save(&now).Error; err != nil || storedImage(t, db, img.ID).File != "images/original/own.png" || storedImage(t, db, img.ID).FocalPointX == nil {
		t.Errorf("a file that code has put there: %v, the image is stored as %+v", err, storedImage(t, db, img.ID))
	}
	if former, err := store.FormerFiles(t.Context(), "image", img.ID); err != nil || len(former) != 1 {
		t.Errorf("the former files are %+v, %v", former, err)
	}
}

// Code saves a picture at the moment when somebody replaces its file, and has to wait until that is stored.
func TestASaveThatWaitsBringsNoFormerFileBack(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	for name, save := range map[string]func(read *media.Image) error{
		"Save":             func(read *media.Image) error { return db.Save(read).Error },
		"Save with a list": func(read *media.Image) error { return db.Save(&[]*media.Image{read}).Error },
		"another program":  func(read *media.Image) error { return anotherProgram(t, db).Save(read).Error },
	} {
		img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
		if err := db.Create(&img).Error; err != nil {
			t.Fatal(err)
		}
		read, saved := img, make(chan error)
		read.AltText = "Boats"
		err := db.Transaction(func(tx *gorm.DB) error {
			img.Upload = bytes.NewReader(rampPNG(t, 20, 10))
			err := tx.Save(&img).Error
			go func() { saved <- save(&read) }()
			time.Sleep(200 * time.Millisecond)
			return err
		})
		if err := errors.Join(err, <-saved); err != nil {
			t.Fatal(name, err)
		}
		if got := storedImage(t, db, img.ID); got.File != img.File || got.Width != 20 || got.AltText != "Boats" {
			t.Errorf("%s: the image is stored as %+v", name, got)
		}
	}
}

// Code can store the address of a former file with SQL of its own. The file is not there, and the only copy is the one that is kept.
func TestTheLastCopyIsNotLost(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	a := string(makeJPEG(t, 80, 40))
	img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	old := img.File
	img.Upload = bytes.NewReader(rampPNG(t, 20, 10))
	if err := errors.Join(db.Save(&img).Error, db.Exec("UPDATE gotail_images SET file = ? WHERE id = ?", old, img.ID).Error); err != nil {
		t.Fatal(err)
	}
	former, err := store.FormerFiles(t.Context(), "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatal(former, err)
	}
	if err := store.UseAgain(t.Context(), former[0].ID); err != nil || readStored(t, store.Storage(), old) != a || storedImage(t, db, img.ID).Width != 80 {
		t.Errorf("the image is %+v, %v", storedImage(t, db, img.ID), err)
	}
}

func TestATransactionOfTheProjectDecides(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := t.Context()
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := store.MakeRendition(ctx, img.ID, "width-20"); err != nil {
		t.Fatal(err)
	}
	old, files := img.File, filesIn(t, dir)
	thinksAgain := errors.New("no")
	err := db.Transaction(func(tx *gorm.DB) error {
		changed := img
		changed.Upload = strings.NewReader(b)
		if err := tx.Save(&changed).Error; err != nil || changed.File == old {
			t.Errorf("the image is %+v, %v", changed, err)
		}
		return thinksAgain
	})
	if !errors.Is(err, thinksAgain) || storedImage(t, db, img.ID).File != old || readStored(t, store.Storage(), old) != a {
		t.Errorf("the image is %+v, %v", storedImage(t, db, img.ID), err)
	}
	if err := store.FinishDeleting(ctx); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !slices.Contains(filesIn(t, dir), file) {
			t.Errorf("%s is gone", file)
		}
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		img.Upload = strings.NewReader(b)
		return tx.Save(&img).Error
	}); err != nil || readStored(t, store.Storage(), old) != a {
		t.Errorf("the file is gone before anybody knows whether the transaction ends well: %v", err)
	}
	if err := store.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	former, err := store.FormerFiles(ctx, "image", img.ID)
	if err != nil || len(former) != 1 || now(t, store, old) != b {
		t.Errorf("the former files are %+v, %v", former, err)
	}
	if file, mime, err := store.OpenFormer(ctx, &former[0], false); err != nil || mime != "image/jpeg" || readAll(t, file) != a {
		t.Errorf("the former file is another one, %s, %v", mime, err)
	}
	if file, mime, err := store.OpenFormer(ctx, &former[0], true); err != nil || mime != "image/webp" || !strings.HasPrefix(readAll(t, file), "RIFF") {
		t.Errorf("its thumbnail is %s, %v", mime, err)
	}
}

func readAll(t *testing.T, file io.ReadCloser) string {
	t.Helper()
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAFormerFileIsUsedAgain(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := t.Context()
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	x, y := 60, 20
	img := media.Image{Title: "Quay", OriginalFilename: "a.jpg", FocalPointX: &x, FocalPointY: &y, Upload: strings.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	first := img.File
	img.Title, img.AltText, img.OriginalFilename, img.Upload = "The quay", "Boats", "b.png", strings.NewReader(b)
	if err := db.Save(&img).Error; err != nil {
		t.Fatal(err)
	}
	second := img.File
	for i := range 4 { // back, and forth again
		former, err := store.FormerFiles(ctx, "image", img.ID)
		if err != nil || len(former) != 1 {
			t.Fatalf("the former files are %+v, %v", former, err)
		}
		if err := store.UseAgain(ctx, former[0].ID); err != nil {
			t.Fatal(err)
		}
		got, isFirst := storedImage(t, db, img.ID), i%2 == 0
		if got.Title != "The quay" || got.AltText != "Boats" {
			t.Errorf("the image is %+v", got)
		}
		if isFirst && (got.File != first || got.Width != 80 || got.OriginalFilename != "a.jpg" || got.FocalPointX == nil || *got.FocalPointX != 60 || *got.FocalPointY != 20 || now(t, store, second) != a) ||
			!isFirst && (got.File != second || got.Width != 20 || got.OriginalFilename != "b.png" || got.FocalPointX != nil || now(t, store, first) != b) {
			t.Errorf("round %d: the image is %+v", i, got)
		}
		if readStored(t, store.Storage(), got.File) != map[bool]string{true: a, false: b}[isFirst] {
			t.Errorf("round %d: the file is another one", i)
		}
		if _, err := store.MakeRendition(ctx, img.ID, "width-10"); err != nil {
			t.Fatal(err)
		}
		if files := filesIn(t, dir); len(files) > 5 { // the file with its copies, and the other one with its thumbnail
			t.Errorf("round %d: there are %q", i, files)
		}
	}

	// Two people have the same idea. The second one does not change it back.
	former, err := store.FormerFiles(ctx, "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatalf("the former files are %+v, %v", former, err)
	}
	wanted, answers := former[0], make(chan error, 2)
	for range 2 {
		go func() { answers <- store.UseAgain(ctx, wanted.ID) }()
	}
	one, two := <-answers, <-answers
	if (one == nil) == (two == nil) || !errors.Is(cmp.Or(one, two), gorm.ErrRecordNotFound) || storedImage(t, db, img.ID).File != wanted.File {
		t.Errorf("used again twice: %v, %v, and the image is %+v", one, two, storedImage(t, db, img.ID))
	}

	if _, err := store.DropFormer(ctx, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	former, err = store.FormerFiles(ctx, "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatalf("what was replaced just now is gone: %+v, %v", former, err)
	}
	if n, err := store.DropFormer(ctx, time.Now().Add(time.Second)); n != 1 || err != nil {
		t.Errorf("%d files are deleted, %v", n, err)
	}
	var why *refusal.Error
	if err := store.UseAgain(ctx, former[0].ID); !errors.As(err, &why) || why.Error() != "This file is not kept any more." {
		t.Errorf("a file that is gone: %v", err)
	}
	if left, err := store.FormerFiles(ctx, "image", img.ID); err != nil || len(left) != 0 || now(t, store, former[0].File) != readStored(t, store.Storage(), storedImage(t, db, img.ID).File) {
		t.Errorf("the former files are %+v, %v", left, err)
	}
	if files := filesIn(t, dir); slices.ContainsFunc(files, func(file string) bool { return strings.HasPrefix(file, "trash/") }) {
		t.Errorf("there are %q", files)
	}
}

// bucketWithAddresses gives out its files itself, as S3 does, so nobody asks GoTail for one that is not there.
type bucketWithAddresses struct{ media.StorageBackend }

func (bucketWithAddresses) URL(path string) string { return "https://files.example/" + path }

func TestCopiesAreMadeAgainForAStorageWithAddressesOfItsOwn(t *testing.T) {
	store, db, _ := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { return bucketWithAddresses{b} })
	media.UseDefaultStore(store)
	defer media.UseDefaultStore(nil)
	ctx := t.Context()
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	look := func(when string) {
		t.Helper()
		now := storedImage(t, db, img.ID)
		shown, err := store.Rendition(ctx, img.ID, "width-20")
		sizes, errSizes := now.Renditions(ctx, "width-20", "width-10")
		thumbs, errThumbs := store.Thumbnails(ctx, []uint{img.ID})
		if err := errors.Join(err, errSizes, errThumbs); err != nil {
			t.Fatal(err)
		}
		addresses := []string{shown.URL, sizes[0].URL, sizes[1].URL}
		if thumb := thumbs[img.ID]; thumb != nil {
			addresses = append(addresses, store.FileURL(thumb.File))
		}
		for _, address := range addresses {
			if there, err := store.Storage().Exists(ctx, strings.TrimPrefix(address, "https://files.example/")); err != nil || !there {
				t.Errorf("%s: a page has %s, and there is nothing, %v", when, address, err)
			}
		}
	}
	if _, err := media.NewStore(db, nil).MakeRendition(ctx, img.ID, "width-20"); err != nil {
		t.Fatal(err)
	}
	look("planned by another program")
	if err := errors.Join(db.Delete(&img).Error, db.Unscoped().Model(&img).Update("deleted_at", nil).Error); err != nil {
		t.Fatal(err)
	}
	look("back from the trash bin")
	img.Upload = bytes.NewReader(rampPNG(t, 60, 30))
	if err := db.Save(&img).Error; err != nil {
		t.Fatal(err)
	}
	look("with another file")
	former, err := store.FormerFiles(ctx, "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatal(former, err)
	}
	if err := store.UseAgain(ctx, former[0].ID); err != nil {
		t.Fatal(err)
	}
	look("with the first file again")
}

// Its file is on the way home then, and must not become a former one a second time.
func TestAFileIsUsedAgainWhileThePictureComesBack(t *testing.T) {
	defer hooks.Reset()
	store, db, _ := newTrashStore(t, nil)
	foreign := anotherProgram(t, db)
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	first := img.File
	img.Upload = strings.NewReader(b)
	if err := db.Save(&img).Error; err != nil {
		t.Fatal(err)
	}
	second := img.File
	former, err := store.FormerFiles(t.Context(), "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatal(former, err)
	}
	hooks.BeforeSave(func(context.Context, *media.Image) error { // while this one is at work
		return errors.Join(db.Delete(&media.Image{ID: img.ID}).Error, foreign.Unscoped().Model(&media.Image{ID: img.ID}).Update("deleted_at", nil).Error)
	}, &media.Image{})
	if err := errors.Join(store.UseAgain(t.Context(), former[0].ID), store.Settle(t.Context())); err != nil {
		t.Fatal(err)
	}
	if readStored(t, store.Storage(), first) != a || now(t, store, second) != a {
		t.Errorf("the image is %+v", storedImage(t, db, img.ID))
	}
	if former, err = store.FormerFiles(t.Context(), "image", img.ID); err != nil || len(former) != 1 || former[0].File != second {
		t.Errorf("the former files are %+v, %v", former, err)
	}
}

// Whatever several people do with one picture at the same moment: in the end every file is where the database says.
func TestACrowdAtOnePicture(t *testing.T) {
	logs.UseDefault(slog.New(slog.DiscardHandler)) // Windows does not delete a file that somebody else has just opened, and the next one does it
	defer logs.UseDefault(nil)
	store, db, dir := newTrashStore(t, nil)
	cleancommit.Use(db)
	foreign, ctx := anotherProgram(t, db), t.Context()
	script := anotherProgram(t, db) // which has the files as well
	cleancommit.Use(script)
	media.NewStore(script, media.NewLocalBackend(dir))
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(rampPNG(t, 20, 8))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	var width atomic.Int32
	width.Store(20)
	steps := []func(db *gorm.DB, one *media.Image) error{
		func(db *gorm.DB, one *media.Image) error {
			return db.Model(one).Updates(media.Image{Upload: bytes.NewReader(rampPNG(t, int(width.Add(1)), 8))}).Error
		},
		func(db *gorm.DB, one *media.Image) error { return db.Delete(one).Error },
		func(db *gorm.DB, one *media.Image) error {
			return db.Unscoped().Model(one).Update("deleted_at", nil).Error
		},
		func(_ *gorm.DB, one *media.Image) error {
			former, err := store.FormerFiles(ctx, "image", img.ID)
			if err != nil || len(former) == 0 {
				return err
			}
			return store.UseAgain(ctx, former[len(former)/2].ID)
		},
		func(_ *gorm.DB, one *media.Image) error { return foreign.Delete(one).Error },
		func(_ *gorm.DB, one *media.Image) error {
			return foreign.Unscoped().Model(one).Update("deleted_at", nil).Error
		},
		func(*gorm.DB, *media.Image) error { return store.Settle(ctx) },
	}
	var people sync.WaitGroup
	for person := range 5 {
		people.Go(func() {
			for i := range 60 {
				err := steps[(i*(person+1)+person)%len(steps)]([]*gorm.DB{db, script}[person%2], &media.Image{ID: img.ID})
				if err == nil || errors.As(err, new(*fs.PathError)) || errors.Is(err, gorm.ErrRecordNotFound) || strings.Contains(err.Error(), "SQLITE_BUSY") {
					continue // the next one does the rest
				}
				t.Errorf("step %d: %v", i, err)
			}
		})
	}
	people.Wait()
	if err := errors.Join(store.FinishDeleting(ctx), db.Unscoped().Model(&img).Update("deleted_at", nil).Error); err != nil {
		t.Fatal(err)
	}
	got := storedImage(t, db, img.ID)
	if readStored(t, store.Storage(), got.File) != string(rampPNG(t, got.Width, 8)) {
		t.Errorf("the image has another picture: %+v", got)
	}
	former, err := store.FormerFiles(ctx, "image", img.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range former {
		if file, _, err := store.OpenFormer(ctx, &f, false); err != nil || readAll(t, file) != string(rampPNG(t, f.Width, 8)) {
			t.Errorf("a former file has another picture: %+v, %v", f, err)
		}
	}
	if files := filesIn(t, filepath.Join(dir, "images", "original")); len(files) != 1 {
		t.Errorf("%q are online, and the image has %s", files, got.File)
	}
}

func TestFormerFilesGoAlongWithTheirImage(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	ctx := t.Context()
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	doc := media.Document{Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := errors.Join(db.Create(&img).Error, db.Create(&doc).Error); err != nil {
		t.Fatal(err)
	}
	old := img.File
	img.Upload, doc.Upload = bytes.NewReader(rampPNG(t, 20, 10)), fileOf("menu.txt", []byte("Salad"))
	if err := errors.Join(db.Save(&img).Error, db.Save(&doc).Error, store.Delete(ctx, img.ID), store.DeleteDocument(ctx, doc.ID)); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishDeleting(ctx); err != nil {
		t.Fatal(err)
	}
	if got := now(t, store, old); got != gorm.ErrRecordNotFound.Error() {
		t.Errorf("the old address of an image in the trash bin gives %q", got)
	}
	var entries []trash.Entry
	if err := db.Order("id").Find(&entries).Error; err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	if err := store.Restore(ctx, entries[0].ID); err != nil {
		t.Fatal(err)
	}
	former, err := store.FormerFiles(ctx, "image", img.ID)
	if err != nil || len(former) != 1 || store.UseAgain(ctx, former[0].ID) != nil || storedImage(t, db, img.ID).File != old {
		t.Errorf("the image has come back as %+v, with %+v, %v", storedImage(t, db, img.ID), former, err)
	}
	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := emptyTrash(ctx, store, db); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	var rows int64
	if db.Model(&media.FormerFile{}).Count(&rows); rows != 0 || len(filesIn(t, dir)) != 0 {
		t.Errorf("there are %d former files, and %q", rows, filesIn(t, dir))
	}
}

func TestWithoutATrashBinNothingIsKept(t *testing.T) {
	_, db, dir := newTrashStore(t, nil)
	trash.UseDefault(false)
	store := media.NewStore(db, media.NewLocalBackend(dir))
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	old, b := img.File, string(rampPNG(t, 20, 10))
	img.Upload = strings.NewReader(b)
	if err := db.Save(&img).Error; err != nil || now(t, store, old) != b {
		t.Errorf("the old address leads elsewhere, %v", err)
	}
	if former, err := store.FormerFiles(t.Context(), "image", img.ID); err != nil || len(former) != 0 || len(filesIn(t, dir)) != 2 {
		t.Errorf("the former files are %+v, %v, and there are %q", former, err, filesIn(t, dir))
	}
	if err := store.Delete(t.Context(), img.ID); err != nil {
		t.Fatal(err)
	}
	var rows int64
	if db.Model(&media.FormerFile{}).Count(&rows); rows != 0 || len(filesIn(t, dir)) != 0 {
		t.Errorf("there are %d former files, and %q", rows, filesIn(t, dir))
	}
}

// meanwhile does something when a file is read for the first time.
type meanwhile struct {
	media.StorageBackend
	do func()
}

func (m *meanwhile) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	file, err := m.StorageBackend.Get(ctx, path)
	if do := m.do; do != nil && strings.HasPrefix(path, "images/original") {
		m.do = nil
		data, _ := io.ReadAll(file)
		file.Close()
		do()
		return io.NopCloser(bytes.NewReader(data)), err
	}
	return file, err
}

// Another server makes a copy while somebody replaces the file. It has read the old one.
func TestACopyOfAFormerFileIsNotKept(t *testing.T) {
	slow := &meanwhile{}
	store, db, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { slow.StorageBackend = b; return b })
	other := media.NewStore(db, slow)
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	slow.do = func() {
		changed := img
		changed.Upload = bytes.NewReader(rampPNG(t, 60, 30))
		if err := db.Save(&changed).Error; err != nil {
			t.Error(err)
		}
	}
	rd, err := other.MakeRendition(t.Context(), img.ID, "width-10")
	if err != nil || rd.Source != storedImage(t, db, img.ID).File || !strings.HasSuffix(rd.File, ".png") {
		t.Errorf("the copy is %+v, %v", rd, err)
	}
	if files := filesIn(t, dir); len(files) != 5 { // the file, the copy and the thumbnail, and the old file with its thumbnail
		t.Errorf("there are %q", files)
	}
	if again, err := store.MakeRendition(t.Context(), img.ID, "width-10"); err != nil || again.ID != rd.ID {
		t.Errorf("the copy is %+v, %v", again, err)
	}
}

// Somebody deletes an image while its file is being replaced.
func TestAnImageIsDeletedWithTheFileThatItHas(t *testing.T) {
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	for _, hasTrash := range []bool{true, false} {
		_, db, dir := newTrashStore(t, nil)
		trash.UseDefault(hasTrash)
		store := media.NewStore(db, media.NewLocalBackend(dir))
		for range 20 {
			img := media.Image{Title: "Quay", Upload: strings.NewReader(a)}
			if err := db.Create(&img).Error; err != nil {
				t.Fatal(err)
			}
			replaced := make(chan error)
			go func() {
				changed := img
				changed.Upload = strings.NewReader(b)
				replaced <- db.Model(&changed).Updates(changed).Error
			}()
			err := store.Delete(t.Context(), img.ID)
			if late := <-replaced; err != nil || late != nil && !errors.Is(late, gorm.ErrRecordNotFound) {
				t.Fatal(err, late)
			}
			if !hasTrash {
				continue
			}
			if files := filesIn(t, filepath.Join(dir, "images", "original")); len(files) != 0 {
				t.Errorf("%q are online", files)
			}
			if err := store.Restore(t.Context(), lastTrashed(t, db).ID); err != nil {
				t.Fatal(err)
			}
			got := storedImage(t, db, img.ID)
			if readStored(t, store.Storage(), got.File) != map[int]string{80: a, 20: b}[got.Width] {
				t.Errorf("the image has come back as %+v", got)
			}
			if err := db.Unscoped().Delete(&got).Error; err != nil {
				t.Fatal(err)
			}
		}
		if files := filesIn(t, dir); len(files) != 0 {
			t.Errorf("there are %q", files)
		}
	}
}

// The program can end at every moment of a replacement.
func TestACrashLosesNoFile(t *testing.T) {
	a, b := string(makeJPEG(t, 80, 40)), string(rampPNG(t, 20, 10))
	pictures := map[int]string{80: a, 20: b} // by their width
	ctx := context.Background()
	replace := func(db *gorm.DB, id uint, with string) error {
		var img media.Image
		if err := db.First(&img, id).Error; err != nil {
			return err
		}
		img.Upload = strings.NewReader(with)
		return db.Save(&img).Error
	}
	upload := func(store *media.Store) uint {
		img, err := store.UploadImage(ctx, media.Image{Title: "Quay"}, strings.NewReader(a))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.MakeRendition(ctx, img.ID, "width-10"); err != nil {
			t.Fatal(err)
		}
		return img.ID
	}
	look := func(s scene) {
		if s.isLate { // somebody is faster than the job at the next start
			if err := errors.Join(replace(s.db, s.id, a), replace(s.db, s.id, b)); err != nil {
				t.Fatal(err)
			}
			if err := s.store.FinishDeleting(ctx); err != nil {
				t.Fatal(err)
			}
		}
		img := storedImage(t, s.db, s.id)
		if readStored(t, s.store.Storage(), img.File) != pictures[img.Width] {
			t.Errorf("%s the image has another picture", s.moment)
		}
		var former []media.FormerFile
		var copies []string
		if err := errors.Join(s.db.Find(&former).Error, s.db.Model(&media.StoredRendition{}).Where("source <> ?", img.File).Pluck("file", &copies).Error); err != nil {
			t.Fatal(err)
		}
		var kept []string
		for _, f := range former {
			file, _, err := s.store.OpenFormer(ctx, &f, false)
			if err != nil || readAll(t, file) != pictures[f.Width] {
				t.Errorf("%s the former file %+v is lost, %v", s.moment, f, err)
			}
			copies, kept = append(copies, f.File), append(kept, f.Kept)
		}
		for _, file := range copies {
			if there, _ := s.store.Storage().Exists(ctx, file); there {
				t.Errorf("%s %s is still online", s.moment, file)
			}
		}
		files, _ := filepath.Glob(filepath.Join(s.dir, "trash", "*"))
		for _, file := range files {
			if !slices.Contains(kept, "trash/"+strings.TrimSuffix(filepath.Base(file), ".webp")) {
				t.Errorf("%s %s is left", s.moment, file)
			}
		}
	}
	t.Run("while it is replaced", func(t *testing.T) {
		crashes(t, upload, func(_ *media.Store, db *gorm.DB, id uint) error { return replace(db, id, b) }, look)
	})
	t.Run("while it is used again", func(t *testing.T) {
		replaced := func(store *media.Store) uint {
			id := upload(store)
			if err := replace(store.DB(), id, b); err != nil {
				t.Fatal(err)
			}
			return id
		}
		crashes(t, replaced, func(store *media.Store, db *gorm.DB, _ uint) error {
			var f media.FormerFile
			return errors.Join(db.Last(&f).Error, store.UseAgain(ctx, f.ID))
		}, look)
	})
}

// Code can delete a row with SQL of its own, and a table of the project may have columns with the names that former files have.
// The program has ended while it stored the thumbnail of a file that somebody else was replacing again.
func TestTheDailyJobTakesTheCopiesOfAFormerFileOffline(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	ctx := t.Context()
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	var thumb media.StoredRendition
	if err := db.Where("source = ?", img.File).Take(&thumb).Error; err != nil {
		t.Fatal(err)
	}
	img.Upload = bytes.NewReader(rampPNG(t, 60, 20))
	err := errors.Join(db.Save(&img).Error, store.Storage().Save(ctx, thumb.File, strings.NewReader("the old picture")), db.Model(&thumb).Update("is_empty", false).Error)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FinishDeleting(ctx); err != nil {
		t.Fatal(err)
	}
	today, err := store.Thumbnail(ctx, img.ID)
	if err != nil || today.Source != img.File || today.IsEmpty {
		t.Fatal(today, err)
	}
	if got := now(t, store, thumb.File); got != readStored(t, store.Storage(), today.File) {
		t.Errorf("%s leads to %q", thumb.File, got)
	}
}

func TestTheDailyJobForgetsWhatIsGone(t *testing.T) {
	media.RegisterImageModel(&photoWithKind{})
	defer media.RegisterImageModel(nil)
	trash.UseDefault(true)
	defer trash.UseDefault(false)
	dir, db := t.TempDir(), testutil.NewTestDB(t, &photoWithKind{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{}, &trash.Entry{})
	store := media.NewStore(db, media.NewLocalBackend(dir))
	rows := func() (images, documents int64) {
		db.Model(&media.FormerFile{}).Where("kind = ? AND is_kept", trash.Image).Count(&images)
		db.Model(&media.FormerFile{}).Where("kind = ? AND is_kept", trash.Document).Count(&documents)
		return images, documents
	}
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	doc := media.Document{Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := errors.Join(db.Create(&img).Error, db.Create(&doc).Error); err != nil {
		t.Fatal(err)
	}
	img.Upload, doc.Upload = bytes.NewReader(rampPNG(t, 20, 10)), fileOf("menu.txt", []byte("Salad"))
	if err := errors.Join(db.Save(&img).Error, db.Save(&doc).Error); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		without           string
		images, documents int64
	}{{"gotail_trash", 1, 1}, {"photos_with_kind", 0, 1}, {"gotail_documents", 0, 0}} {
		if err := errors.Join(db.Exec("DELETE FROM "+c.without).Error, store.FinishDeleting(t.Context())); err != nil {
			t.Fatal(err)
		}
		if images, documents := rows(); images != c.images || documents != c.documents {
			t.Errorf("with nothing in %s there are the former files of %d images and %d documents, want %d and %d", c.without, images, documents, c.images, c.documents)
		}
	}
	if files := filesIn(t, dir); slices.ContainsFunc(files, func(file string) bool { return strings.HasPrefix(file, "trash/") }) {
		t.Errorf("there are %q", files)
	}
}

type photoWithKind struct {
	media.Image
	Kind     string
	ObjectID uint
}

func (photoWithKind) TableName() string { return "photos_with_kind" }
