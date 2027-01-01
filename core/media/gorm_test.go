package media_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/internal/refusal"
	"gotail.org/internal/testutil"
)

// file is one that has a name, as one of the disk does.
type file struct {
	*bytes.Reader
	name string
}

func (f file) Name() string { return f.name }

func fileOf(name string, content []byte) io.Reader {
	return file{bytes.NewReader(content), filepath.FromSlash("/home/ada/" + name)}
}

// once is a reader that can only be read once, such as the body of a request.
type once struct{ io.Reader }

// stored is what the database has.
func storedImage(t *testing.T, db *gorm.DB, id uint) (img media.Image) {
	t.Helper()
	if err := db.First(&img, id).Error; err != nil {
		t.Fatal(err)
	}
	return img
}

func TestCreateStoresTheFileInUpload(t *testing.T) {
	defer hooks.Reset()
	store, db, dir := newTrashStore(t, nil)
	var heard []string
	hooks.BeforeSave(func(_ context.Context, img *media.Image) error {
		heard = append(heard, fmt.Sprint("before ", img.ID, " ", img.File))
		return nil
	}, &media.Image{})
	hooks.AfterSave(func(_ context.Context, img *media.Image) error {
		var n int64
		db.Model(&media.StoredRendition{}).Where("image_id = ?", img.ID).Count(&n)
		heard = append(heard, fmt.Sprint("after ", img.ID, " ", img.File, " with ", n, " copy"))
		return nil
	}, &media.Image{})

	photo := makeJPEG(t, 80, 40)
	img := media.Image{Title: "The quay", AltText: "Boats", UploadedBy: 3, Upload: fileOf("IMG_1.jpg", photo)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	got := storedImage(t, db, img.ID)
	if img.Upload != nil || img.ID == 0 || got.File != img.File || got.CreatedAt.IsZero() {
		t.Errorf("the image is %+v, and stored as %+v", img, got)
	}
	want := media.Image{ID: img.ID, Title: "The quay", AltText: "Boats", UploadedBy: 3, File: "images/original/the-quay.jpg", Width: 80, Height: 40,
		FileSize: int64(len(photo)), MimeType: "image/jpeg", OriginalFilename: "IMG_1.jpg", CreatedAt: got.CreatedAt, UpdatedAt: got.UpdatedAt}
	if got != want {
		t.Errorf("the image is stored as\n%+v, want\n%+v", got, want)
	}
	if readStored(t, store.Storage(), img.File) != string(photo) {
		t.Error("the file is another one")
	}
	if want := []string{"before 0 images/original/the-quay.jpg", "after 1 images/original/the-quay.jpg with 1 copy"}; !slices.Equal(heard, want) {
		t.Errorf("the signals are %q, want %q", heard, want)
	}

	// The name of the file is the title when there is none.
	for _, c := range []struct {
		img         media.Image
		title, path string
	}{
		{media.Image{Upload: fileOf("old mole.png", rampPNG(t, 4, 4))}, "old mole", "images/original/old-mole.png"},
		{media.Image{Upload: bytes.NewReader(rampPNG(t, 4, 4)), OriginalFilename: `C:\pictures\lamp.png`}, "lamp", "images/original/lamp.png"},
		{media.Image{Upload: fileOf("multipart-123", photo)}, "", "images/original/file.jpg"},
	} {
		if err := db.Create(&c.img).Error; err != nil || c.img.Title != c.title || c.img.File != c.path {
			t.Errorf("the image is %q at %s, %v, want %q at %s", c.img.Title, c.img.File, err, c.title, c.path)
		}
	}

	menu := media.Document{Upload: fileOf("menu.pdf", []byte("%PDF-1.4"))}
	if err := db.Create(&menu).Error; err != nil || menu.Title != "menu" || menu.DownloadFilename != "menu.pdf" || menu.MimeType != "application/pdf" || menu.FileSize != 8 {
		t.Errorf("the document is %+v, %v", menu, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "documents", "menu.pdf")); err != nil {
		t.Error(err)
	}
}

func TestAListOfFiles(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	a, b := makeJPEG(t, 80, 40), rampPNG(t, 20, 10)
	images := []*media.Image{{Title: "a", Upload: bytes.NewReader(a)}, {Title: "by hand", File: "images/original/own.jpg"}, {Title: "b", Upload: once{bytes.NewReader(b)}}}
	if result := db.Create(&images); result.Error != nil || result.RowsAffected != 3 {
		t.Fatal(result.Error, result.RowsAffected)
	}
	if images[0].File != "images/original/a.jpg" || images[1].File != "images/original/own.jpg" || images[2].File != "images/original/b.png" || images[2].Width != 20 {
		t.Errorf("the images are %+v, %+v, %+v", images[0], images[1], images[2])
	}
	images[0].Upload, images[0].AltText = bytes.NewReader(b), "new"
	images = append(images, &media.Image{Title: "c", Upload: bytes.NewReader(a)})
	if err := db.Save(&images).Error; err != nil {
		t.Fatal(err)
	}
	if got := storedImage(t, db, images[0].ID); got.File != images[0].File || got.Width != 20 || got.AltText != "new" || got.File == "images/original/a.jpg" {
		t.Errorf("the first one is stored as %+v", got)
	}
	if got := storedImage(t, db, images[3].ID); got.Title != "c" || readStored(t, store.Storage(), got.File) != string(a) {
		t.Errorf("the new one is stored as %+v", got)
	}
	if former, err := store.FormerFiles(t.Context(), "image", images[0].ID); err != nil || len(former) != 1 || former[0].File != "images/original/a.jpg" {
		t.Errorf("the former files are %+v, %v", former, err)
	}
	images[0].Upload = bytes.NewReader(a)
	if err := db.Save(&images).Error; err != nil || images[0].File == "images/original/a.jpg" {
		t.Errorf("a new file has the old address %s, %v", images[0].File, err)
	}
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"title"})}).
		Create(&media.Image{ID: images[0].ID, Title: "z", Upload: bytes.NewReader(a)}).Error; err == nil || !strings.Contains(err.Error(), "in conflict with") {
		t.Errorf("an update in a Create: %v", err)
	}
	if result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&media.Image{ID: images[0].ID, Title: "z", Upload: bytes.NewReader(a)}); result.Error != nil || result.RowsAffected != 0 {
		t.Errorf("an image that is there: %d rows, %v", result.RowsAffected, result.Error)
	}
	if files := filesIn(t, dir); slices.ContainsFunc(files, func(file string) bool { return strings.HasPrefix(file, "images/original/z") }) {
		t.Errorf("there are %q", files)
	}

	same := bytes.NewReader(a)
	if err := db.Create(&[]media.Image{{Title: "d", Upload: same}, {Title: "e", Upload: same}}).Error; err == nil || !strings.Contains(err.Error(), "read only once") {
		t.Errorf("one file for two images: %v", err)
	}
	if err := db.Model(&media.Image{}).Where("id > 0").Updates(media.Image{Upload: same}).Error; err == nil || !strings.Contains(err.Error(), "read only once") {
		t.Errorf("one file for all images: %v", err)
	}
	var n int64
	if db.Model(&media.Image{}).Count(&n); n != 4 {
		t.Errorf("there are %d images", n)
	}
}

func TestSaveReplacesTheFile(t *testing.T) {
	defer hooks.Reset()
	store, db, _ := newTrashStore(t, nil)
	a, b := makeJPEG(t, 80, 40), rampPNG(t, 20, 10)
	x, y := 60, 20
	img := media.Image{Title: "Quay", AltText: "Boats", FocalPointX: &x, FocalPointY: &y, UploadedBy: 3, Upload: fileOf("quay.jpg", a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	first := img
	var heard []string
	hooks.AfterSave(func(_ context.Context, img *media.Image) error {
		heard = append(heard, img.File)
		return nil
	}, &media.Image{})
	img.Title, img.Upload = "The quay", fileOf("quay in spring.png", b)
	if err := db.Save(&img).Error; err != nil {
		t.Fatal(err)
	}
	got := storedImage(t, db, img.ID)
	if got != (media.Image{ID: first.ID, Title: "The quay", AltText: "Boats", File: img.File, Width: 20, Height: 10, FileSize: int64(len(b)), MimeType: "image/png",
		OriginalFilename: "quay in spring.png", UploadedBy: 3, CreatedAt: got.CreatedAt, UpdatedAt: got.UpdatedAt}) || !got.UpdatedAt.After(first.UpdatedAt) || got.CreatedAt.Sub(first.CreatedAt).Abs() > time.Millisecond { // PostgreSQL keeps fewer digits
		t.Errorf("the image is stored as %+v", got)
	}
	if img.File != "images/original/the-quay.png" || img.Upload != nil || img.FocalPointX != nil {
		t.Errorf("the image is %+v", img)
	}
	if !slices.Equal(heard, []string{img.File}) {
		t.Errorf("the signals are about %q", heard)
	}
	former, err := store.FormerFiles(t.Context(), "image", img.ID)
	if err != nil || len(former) != 1 {
		t.Fatalf("the former files are %+v, %v", former, err)
	}
	if f := former[0]; f.File != first.File || f.Width != 80 || f.Height != 40 || f.FileSize != int64(len(a)) || f.MimeType != "image/jpeg" || f.OriginalFilename != "quay.jpg" || *f.FocalPointX != 60 || *f.FocalPointY != 20 {
		t.Errorf("the former file is %+v", f)
	}

	// Code may say where the focal point is, and what the file is called.
	x2, y2 := 5, 6
	img.FocalPointX, img.FocalPointY, img.OriginalFilename, img.Upload = &x2, &y2, "own.jpg", fileOf("other.jpg", a)
	if err := db.Save(&img).Error; err != nil || *img.FocalPointX != 5 || img.OriginalFilename != "own.jpg" {
		t.Errorf("the image is %+v, %v", img, err)
	}
	// And a point that is as before has to be said without a Save.
	if err := db.Model(&img).Updates(media.Image{Upload: bytes.NewReader(b), FocalPointX: &x2, FocalPointY: &y2}).Error; err != nil || img.FocalPointX == nil || *img.FocalPointX != 5 || img.OriginalFilename != "" {
		t.Errorf("the image is %+v, %v", img, err)
	}
}

func TestADocumentIsReplaced(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	doc := media.Document{Title: "Menu", Upload: fileOf("menu spring.txt", []byte("Fish"))}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	// Its name follows the file, until somebody chooses another one.
	doc.Upload = fileOf("menu summer.txt", []byte("Salad"))
	if err := db.Save(&doc).Error; err != nil || doc.DownloadFilename != "menu summer.txt" || doc.File != "documents/menu-summer.txt" || doc.FileSize != 5 {
		t.Errorf("the document is %+v, %v", doc, err)
	}
	doc.Upload = fileOf("menu autumn.txt", []byte("Soup"))
	if err := db.Save(&doc).Error; err != nil || doc.DownloadFilename != "menu autumn.txt" {
		t.Errorf("the document is %+v, %v", doc, err)
	}
	doc.DownloadFilename = "Our menu.txt"
	if err := db.Save(&doc).Error; err != nil {
		t.Fatal(err)
	}
	doc.Upload = fileOf("menu winter.txt", []byte("Stew"))
	if err := db.Save(&doc).Error; err != nil || doc.DownloadFilename != "Our menu.txt" || readStored(t, store.Storage(), doc.File) != "Stew" {
		t.Errorf("the document is %+v, %v", doc, err)
	}
	// Without a name it is what it was. However many files come after that, the chosen name stays.
	for _, file := range []io.Reader{strings.NewReader("Stew again"), fileOf("menu spring.txt", []byte("Fish")), strings.NewReader("Fish"), fileOf("menu summer.txt", []byte("Salad"))} {
		doc.Upload = file
		if err := db.Save(&doc).Error; err != nil || filepath.Ext(doc.File) != ".txt" || doc.MimeType != "text/plain" || doc.DownloadFilename != "Our menu.txt" || strings.Contains(doc.File, "our-menu") {
			t.Errorf("the document is %+v, %v", doc, err)
		}
	}
	for _, f := range []string{"menu.pdf", "menu"} {
		doc.Upload = fileOf(f, []byte("Stew"))
		if err := db.Save(&doc).Error; err == nil {
			t.Errorf("%s has taken the place of a text", f)
		}
	}
	notes := media.Document{Upload: fileOf("README", []byte("Read me"))}
	if err := db.Create(&notes).Error; err != nil || notes.Title != "README" || notes.File != "documents/readme" || notes.DownloadFilename != "README" {
		t.Errorf("the document is %+v, %v", notes, err)
	}
}

func TestUpdatesReplacesTheFile(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	a, b := makeJPEG(t, 80, 40), rampPNG(t, 20, 10)
	img := media.Image{Title: "Quay", AltText: "Boats", Upload: bytes.NewReader(a)}
	other := media.Image{Title: "Mole", Upload: bytes.NewReader(a)}
	if err := errors.Join(db.Create(&img).Error, db.Create(&other).Error); err != nil {
		t.Fatal(err)
	}
	for name, update := range map[string]func() *gorm.DB{
		"Updates with a struct": func() *gorm.DB {
			return db.Model(&img).Updates(media.Image{AltText: "new", Upload: bytes.NewReader(b)})
		},
		"Updates with a pointer": func() *gorm.DB {
			return db.Model(&img).Updates(&media.Image{AltText: "new", Upload: bytes.NewReader(b)})
		},
		"Updates with a map": func() *gorm.DB {
			return db.Model(&img).Updates(map[string]any{"alt_text": "new", "Upload": bytes.NewReader(b)})
		},
		"UpdateColumns": func() *gorm.DB {
			return db.Model(&img).UpdateColumns(media.Image{AltText: "new", Upload: bytes.NewReader(b)})
		},
		"Select": func() *gorm.DB {
			return db.Model(&img).Select("AltText", "Upload").Updates(media.Image{Title: "no", AltText: "new", Upload: bytes.NewReader(b)})
		},
		"Save with Omit": func() *gorm.DB {
			own := img
			own.Title, own.AltText, own.Upload = "no", "new", bytes.NewReader(b)
			return db.Omit("title").Save(&own)
		},
		"a condition": func() *gorm.DB {
			return db.Model(&media.Image{}).Where("title = ?", "Quay").Updates(media.Image{AltText: "new", Upload: bytes.NewReader(b)})
		},
		"a list as the model": func() *gorm.DB {
			return db.Model(&[]media.Image{img}).Updates(media.Image{AltText: "new", Upload: bytes.NewReader(b)})
		},
	} {
		if err := db.Model(&img).Updates(media.Image{AltText: "Boats", Upload: bytes.NewReader(a)}).Error; err != nil {
			t.Fatal(err)
		}
		result := update()
		got := storedImage(t, db, img.ID)
		if result.Error != nil || result.RowsAffected != 1 || got.Width != 20 || got.Title != "Quay" || got.AltText != "new" || readStored(t, store.Storage(), got.File) != string(b) {
			t.Errorf("%s: %d rows, %v, the image is stored as %+v", name, result.RowsAffected, result.Error, got)
		}
		img = got
	}
	if err := db.Model(&img).Update("Upload", bytes.NewReader(a)).Error; err != nil || img.Width != 80 || img.File != storedImage(t, db, img.ID).File {
		t.Errorf("Update: the image is %+v, %v", img, err)
	}
	if got := storedImage(t, db, other.ID); got.File != other.File || got.Width != 80 {
		t.Errorf("the other image is %+v", got)
	}

	// Nothing happens to a file that the statement leaves out, or that no row is for.
	before := storedImage(t, db, img.ID)
	img.Upload = bytes.NewReader(b)
	for name, result := range map[string]*gorm.DB{
		"another column": db.Model(&img).Update("alt_text", "Fog"),
		"no such image":  db.Model(&media.Image{}).Where("title = ?", "Nobody").Updates(media.Image{Upload: bytes.NewReader(b)}),
	} {
		if result.Error != nil {
			t.Errorf("%s: %v", name, result.Error)
		}
	}
	if got := storedImage(t, db, img.ID); got.File != before.File || got.AltText != "Fog" || img.Upload == nil {
		t.Errorf("the image is stored as %+v", got)
	}
	if err := db.Model(&img).Updates(map[string]any{"Upload": "quay.jpg"}).Error; err == nil || !strings.Contains(err.Error(), "needs an io.Reader") {
		t.Errorf("a name in place of a file: %v", err)
	}
	if err := db.Model(&img).Updates(map[string]any{"title": gorm.Expr("title || '!'"), "Upload": bytes.NewReader(b)}).Error; err == nil || !strings.Contains(err.Error(), "calculates") {
		t.Errorf("an expression beside a file: %v", err)
	}
}

func TestAModelOfTheProjectHasAnUpload(t *testing.T) {
	registerMediaModels(t)
	defer hooks.Reset()
	var heard []string
	hooks.BeforeSave(func(_ context.Context, img *projectImage) error {
		credit := cmpOr(img.Credit, "from the signal")
		img.Credit = &credit
		heard = append(heard, img.Title)
		return nil
	}, &projectImage{})
	db := testutil.NewTestDB(t, media.ImagePrototype(), &media.StoredRendition{}, &media.FormerFile{}, media.DocumentPrototype())
	store := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	a, b, credit := makeJPEG(t, 80, 40), rampPNG(t, 20, 10), "Ada"
	of := func(id uint) (img projectImage) {
		if err := db.First(&img, id).Error; err != nil {
			t.Fatal(err)
		}
		return img
	}

	own := projectImage{Image: media.Image{Title: "own", Upload: bytes.NewReader(a)}, Credit: &credit}
	if err := db.Create(&own).Error; err != nil || own.Width != 80 || *of(own.ID).Credit != "Ada" {
		t.Errorf("the image is %+v, %v", own, err)
	}
	own.Upload = bytes.NewReader(b)
	if err := db.Save(&own).Error; err != nil || of(own.ID).Width != 20 || *of(own.ID).Credit != "Ada" {
		t.Errorf("the image is %+v, %v", own, err)
	}
	// Code that knows only media.Image makes one of the project's own, with the table and the signals of that.
	plain := media.Image{Title: "plain", Upload: bytes.NewReader(a)}
	if err := db.Create(&plain).Error; err != nil || plain.ID == own.ID || *of(plain.ID).Credit != "from the signal" {
		t.Fatalf("the image is %+v, %v", plain, err)
	}
	if err := db.Model(&projectImage{}).Where("id = ?", plain.ID).Update("credit", "Tomas").Error; err != nil {
		t.Fatal(err)
	}
	plain.Title, plain.Upload = "still plain", bytes.NewReader(b)
	if err := db.Save(&plain).Error; err != nil || of(plain.ID).Width != 20 || of(plain.ID).Title != "still plain" || *of(plain.ID).Credit != "Tomas" {
		t.Errorf("the image is %+v, %v", of(plain.ID), err)
	}
	if err := db.Model(&own).Updates(media.Image{Upload: bytes.NewReader(a)}).Error; err != nil || own.Width != 80 || of(own.ID).File != own.File {
		t.Errorf("the image is %+v, %v", own, err)
	}
	if want := []string{"own", "own", "plain", "still plain", "own"}; !slices.Equal(heard, want) {
		t.Errorf("the signals are about %q, want %q", heard, want)
	}
	if former, err := store.FormerFiles(t.Context(), "image", own.ID); err != nil || len(former) != 0 { // there is no trash bin
		t.Errorf("the former files are %+v, %v", former, err)
	}

	media.RegisterImageModel(nil)
	if err := db.Create(&projectImage{Image: media.Image{Upload: bytes.NewReader(a)}}).Error; err == nil || !strings.Contains(err.Error(), "ImageModel") {
		t.Errorf("a model that GoTail does not know: %v", err)
	}
}

func cmpOr(s *string, other string) string {
	if s == nil {
		return other
	}
	return *s
}

// The project tries again with the same struct, and finds everything as it was.
func TestAFailedStatementLeavesNoFile(t *testing.T) {
	defer hooks.Reset()
	store, db, dir := newTrashStore(t, nil)
	a, b := makeJPEG(t, 80, 40), rampPNG(t, 20, 10)
	img := media.Image{Title: "Quay", OriginalFilename: "quay.jpg", Upload: bytes.NewReader(a)}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	files := filesIn(t, dir)
	refused := false
	hooks.BeforeSave(func(_ context.Context, img *media.Image) error {
		if refused = !refused; refused {
			img.Title = "changed by the signal"
			return errors.New("not now")
		}
		return nil
	}, &media.Image{})
	for name, reader := range map[string]func() io.Reader{
		"a file": func() io.Reader { return fileOf("new.png", b) }, "a stream": func() io.Reader { return once{bytes.NewReader(b)} },
	} {
		created := media.Image{Title: "Mole", Upload: reader()}
		if err := db.Create(&created).Error; err == nil || created.Title != "Mole" || created.ID != 0 || created.File != "" || created.Upload == nil {
			t.Errorf("%s: the image is %+v, %v", name, created, err)
		}
		if got := filesIn(t, dir); !slices.Equal(got, files) {
			t.Errorf("%s: there are %q, want %q", name, got, files)
		}
		if err := db.Create(&created).Error; err != nil || created.Width != 20 {
			t.Errorf("%s: the next try: %+v, %v", name, created, err)
		}
		if err := store.Delete(t.Context(), created.ID); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(db.Exec("DELETE FROM gotail_trash").Error, os.RemoveAll(filepath.Join(dir, "trash"))); err != nil {
			t.Fatal(err)
		}

		img.Upload = reader()
		before := img
		if err := db.Save(&img).Error; err == nil || img.File != before.File || img.Title != "Quay" || img.Upload == nil {
			t.Errorf("%s: the image is %+v, %v", name, img, err)
		}
		if got := filesIn(t, dir); !slices.Equal(got, files) {
			t.Errorf("%s: there are %q, want %q", name, got, files)
		}
		if err := db.Save(&img).Error; err != nil || img.Width != 20 {
			t.Errorf("%s: the next try: %+v, %v", name, img, err)
		}
		var former media.FormerFile
		if err := errors.Join(db.Last(&former).Error, store.UseAgain(t.Context(), former.ID)); err == nil { // the signal refuses this one
			t.Errorf("%s: used again", name)
		}
		if err := store.UseAgain(t.Context(), former.ID); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(db.Exec("DELETE FROM gotail_former_files").Error, os.RemoveAll(filepath.Join(dir, "trash")), db.First(&img, img.ID).Error); err != nil {
			t.Fatal(err)
		}
		files = filesIn(t, dir)
	}

	// Something after the statement can fail as well, such as a method of GORM.
	refused = true
	if err := db.Callback().Create().After("gorm:after_create").Register("fails", func(tx *gorm.DB) {
		if tx.Statement.Table == "gotail_images" {
			_ = tx.AddError(errors.New("too late"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	created := media.Image{Title: "Mole", Upload: bytes.NewReader(b)}
	if err := db.Create(&created).Error; err == nil || created.ID != 0 || created.Upload == nil {
		t.Errorf("the image is %+v, %v", created, err)
	}
	if got := filesIn(t, dir); !slices.Equal(got, files) {
		t.Errorf("there are %q, want %q", got, files)
	}
}

// A project may allow only a few connections to SQLite. Each upload has one, and must not wait for another one that the others have.
func TestUploadsDoNotWaitForEachOthersConnection(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(3)
	ctx, stop := context.WithTimeout(t.Context(), time.Minute) // a busy computer needs some seconds
	defer stop()
	photo, over, people := makeJPEG(t, 400, 200), make(chan struct{}), sync.WaitGroup{}
	stands := func(err error) bool { return err != nil && !strings.Contains(err.Error(), "SQLITE_BUSY") } // or a busy computer has taken more than five seconds
	for range 6 {
		people.Go(func() {
			for range 4 {
				if err := db.WithContext(ctx).Create(&media.Image{Title: "Quay", Upload: bytes.NewReader(photo)}).Error; stands(err) {
					t.Error(err)
				}
			}
		})
	}
	var other sync.WaitGroup
	other.Go(func() {
		for {
			select {
			case <-over:
				return
			default:
				if err := db.WithContext(ctx).Create(&media.Document{Title: "Menu", File: "own.pdf"}).Error; stands(err) {
					t.Error("somebody else saves: ", err)
				}
			}
		}
	})
	people.Wait()
	close(over)
	other.Wait()
}

// impatient is a storage that somebody waits for, and then leaves.
type impatient struct {
	media.StorageBackend
	leave func()
}

func (s *impatient) Save(ctx context.Context, path string, r io.Reader) error {
	err := s.StorageBackend.Save(ctx, path, r)
	if s.leave != nil {
		s.leave()
	}
	return err
}

func TestNoFileStaysWhenSomebodyLeaves(t *testing.T) {
	storage := &impatient{}
	_, db, dir := newTrashStore(t, func(b media.StorageBackend) media.StorageBackend { storage.StorageBackend = b; return storage })
	img := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	if err := db.Create(&img).Error; err != nil {
		t.Fatal(err)
	}
	files := filesIn(t, dir)
	img.Upload = bytes.NewReader(rampPNG(t, 20, 10))
	for name, store := range map[string]func(db *gorm.DB) error{
		"a new one": func(db *gorm.DB) error {
			return db.Create(&media.Image{Title: "Mole", Upload: bytes.NewReader(rampPNG(t, 20, 10))}).Error
		},
		"a document": func(db *gorm.DB) error {
			return db.Create(&media.Document{Title: "Menu", Upload: strings.NewReader("Fish")}).Error
		},
		"another": func(db *gorm.DB) error { return db.Save(&img).Error },
	} {
		ctx, leave := context.WithCancel(t.Context())
		storage.leave = leave
		if err := store(db.WithContext(ctx)); err == nil {
			t.Errorf("%s: it is stored", name)
		}
		if got := filesIn(t, dir); !slices.Equal(got, files) {
			t.Errorf("%s: there are %q, want %q", name, got, files)
		}
	}
}

// lastMoment is a connection over which nobody hears that the database has stored something, because the browser is closed right then.
type lastMoment struct {
	*sql.DB
	leave func()
}

func (c lastMoment) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := c.DB.BeginTx(context.WithoutCancel(ctx), opts)
	return &leftTx{tx, c.leave}, err
}

type leftTx struct {
	*sql.Tx
	leave func()
}

func (t *leftTx) Commit() error {
	err := t.Tx.Commit()
	t.leave()
	return errors.Join(err, context.Canceled)
}

func TestAFileStaysWhenItsRowIsStoredAfterAll(t *testing.T) {
	store, db, _ := newTrashStore(t, nil)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	for _, isSkipped := range []bool{false, true} { // GORM's own transaction, which a project can do without
		ctx, leave := context.WithCancel(t.Context())
		handle := db.Session(&gorm.Session{Context: ctx, SkipDefaultTransaction: isSkipped})
		handle.Statement.ConnPool = lastMoment{pool, leave}
		if err := handle.Create(&media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}).Error; !errors.Is(err, context.Canceled) {
			t.Fatalf("SkipDefaultTransaction %v: %v", isSkipped, err)
		}
		var img media.Image
		if err := db.Last(&img).Error; err != nil {
			t.Fatal(err)
		}
		if isThere, err := store.Storage().Exists(t.Context(), img.File); !isThere || err != nil {
			t.Errorf("SkipDefaultTransaction %v: %s is not there, %v", isSkipped, img.File, err)
		}
	}
}

func TestWhatIsNotTakenAsAFile(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	photo, logo := media.Image{Title: "photo", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}, media.Image{Title: "logo", Upload: bytes.NewReader(svg)}
	menu := media.Document{Title: "menu", Upload: fileOf("menu.pdf", []byte("%PDF"))}
	if err := errors.Join(db.Create(&photo).Error, db.Create(&logo).Error, db.Create(&menu).Error); err != nil {
		t.Fatal(err)
	}
	files := filesIn(t, dir)
	for _, c := range []struct {
		row  any
		file io.Reader
		want string
	}{
		{&photo, bytes.NewReader(svg), "An SVG cannot take the place of a photo."},
		{&logo, bytes.NewReader(makeJPEG(t, 80, 40)), "Only another SVG can take the place of this one."},
		{&photo, strings.NewReader("hello"), "This is not a JPEG, PNG, GIF, WebP or SVG image."},
		{&menu, fileOf("menu.docx", []byte("PK")), "Only another PDF file can take the place of this one."},
		{&menu, fileOf("menu.pdf", makeJPEG(t, 80, 40)), "This file is an image. Upload it under Images."},
	} {
		err := db.Model(c.row).Updates(map[string]any{"Upload": c.file}).Error
		if why := new(refusal.Error); !errors.As(err, &why) || why.Error() != c.want {
			t.Errorf("%T: %v, want %q", c.row, err, c.want)
		}
	}
	store.SetMaxUploadSize(100)
	var tooLarge *media.TooLargeError
	if err := db.Model(&photo).Updates(media.Image{Upload: bytes.NewReader(makeJPEG(t, 80, 40))}).Error; !errors.As(err, &tooLarge) {
		t.Errorf("a file that is too large: %v", err)
	}
	if got := filesIn(t, dir); !slices.Equal(got, files) {
		t.Errorf("there are %q, want %q", got, files)
	}
}

func TestUploadNeedsTheLibrary(t *testing.T) {
	store, db, dir := newTrashStore(t, nil)
	photo := makeJPEG(t, 80, 40)
	none := func(name string, result *gorm.DB) {
		t.Helper()
		var n int64
		if db.Model(&media.Image{}).Count(&n); result.Error == nil || !strings.Contains(result.Error.Error(), "Upload") || n != 0 {
			t.Errorf("%s: %v, and there are %d images", name, result.Error, n)
		}
	}
	// These statements ask no field whether it takes part.
	none("Unscoped", db.Unscoped().Create(&media.Image{Title: "a", Upload: bytes.NewReader(photo)}))
	if err := db.Exec("CREATE TABLE elsewhere AS SELECT * FROM gotail_images").Error; err != nil {
		t.Fatal(err)
	}
	none("another table", db.Table("elsewhere").Create(&media.Image{Title: "a", Upload: bytes.NewReader(photo)}))
	if err := db.Create(media.Image{Title: "a", Upload: bytes.NewReader(photo)}).Error; err == nil || !strings.Contains(err.Error(), "needs a pointer") {
		t.Errorf("a struct without a pointer: %v", err)
	}
	if n := len(filesIn(t, dir)); n != 0 {
		t.Errorf("there are %d files", n)
	}
	if err := db.Session(&gorm.Session{DryRun: true}).Create(&media.Image{Title: "a", Upload: bytes.NewReader(photo)}).Error; err != nil {
		t.Errorf("DryRun: %v", err)
	}

	// The project may have a handle of its own on the same database.
	foreign := anotherProgram(t, db)
	img := media.Image{Title: "a", Upload: bytes.NewReader(photo)}
	none("a program without gotail.New", foreign.Create(&img))
	media.UseDefaultStore(store)
	defer media.UseDefaultStore(nil)
	if err := foreign.Create(&img).Error; err != nil || img.File != "images/original/a.jpg" {
		t.Errorf("the image is %+v, %v", img, err)
	}
}

// Nobody could show it. GORM leaves out what is in Attrs and has no column, and says nothing.
func TestAnImageNeedsAFile(t *testing.T) {
	_, db, _ := newTrashStore(t, nil)
	file := func() *bytes.Reader { return bytes.NewReader(makeJPEG(t, 80, 40)) }
	for what, err := range map[string]error{
		"nothing":    db.Create(&media.Image{Title: "Quay"}).Error,
		"Attrs":      db.Where("title = ?", "Quay").Attrs(media.Image{Upload: file()}).FirstOrCreate(&media.Image{Title: "Quay"}).Error,
		"one of two": db.Create(&[]media.Image{{Title: "Quay", File: "images/original/quay.jpg"}, {Title: "Pier"}}).Error,
		"a document": db.Create(&media.Document{Title: "Menu"}).Error,
	} {
		if err == nil || !strings.Contains(err.Error(), "has no file: put one into Upload") {
			t.Errorf("%s: %v", what, err)
		}
	}
	quay := media.Image{Title: "Quay", Upload: file()}
	if err := db.Where("title = ?", "Quay").FirstOrCreate(&quay).Error; err != nil || quay.File == "" {
		t.Errorf("%+v, %v", quay, err)
	}
	if err := db.Create(&media.Image{Title: "Pier", File: "images/original/pier.jpg"}).Error; err != nil { // which an import has put there
		t.Error(err)
	}
}

// GORM saves along what a row of the project refers to. That may be nothing but an ID, and the image itself stays as it is.
func TestATableRefersToAnImageByItsID(t *testing.T) {
	type poster struct {
		ID         uint
		ImageID    uint
		Image      media.Image
		DocumentID uint
		Document   *media.Document
		Others     []media.Image `gorm:"many2many:poster_images"`
	}
	_, db, _ := newTrashStore(t, nil)
	if err := db.AutoMigrate(&poster{}); err != nil {
		t.Fatal(err)
	}
	quay := media.Image{Title: "Quay", Upload: bytes.NewReader(makeJPEG(t, 80, 40))}
	menu := media.Document{Title: "Menu", Upload: fileOf("menu.txt", []byte("Fish"))}
	if err := errors.Join(db.Create(&quay).Error, db.Create(&menu).Error); err != nil {
		t.Fatal(err)
	}
	p := poster{Image: media.Image{ID: quay.ID}, Document: &media.Document{ID: menu.ID}, Others: []media.Image{{ID: quay.ID}}}
	if err := errors.Join(db.Create(&p).Error, db.Save(&p).Error, db.Model(&p).Association("Others").Append(&media.Image{ID: quay.ID})); err != nil {
		t.Fatal(err)
	}
	var got poster
	if err := db.Preload("Image").Preload("Document").Preload("Others").First(&got).Error; err != nil || got.Image.File != quay.File || got.Document.Title != "Menu" ||
		len(got.Others) != 1 || got.Others[0].Title != "Quay" {
		t.Errorf("the poster is %+v, %v", got, err)
	}
	if err := db.Session(&gorm.Session{FullSaveAssociations: true}).Save(&poster{ID: p.ID, Image: media.Image{ID: quay.ID}}).Error; err == nil {
		t.Error("the image is overwritten with an empty one")
	}
}

// filedPhoto is an image that belongs to a folder of the project.
type filedPhoto struct {
	media.Image
	Credit   string
	FolderID *uint
}

func TestAFolderOfTheProjectHasPhotos(t *testing.T) {
	type folder struct {
		ID     uint
		Photos []filedPhoto `gorm:"foreignKey:FolderID"`
	}
	media.RegisterImageModel(&filedPhoto{})
	defer media.RegisterImageModel(nil)
	db := testutil.NewTestDB(t, &folder{}, &filedPhoto{}, &media.StoredRendition{}, &media.FormerFile{})
	store := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	photo := func(title string) filedPhoto {
		return filedPhoto{Image: media.Image{Title: title, Upload: bytes.NewReader(rampPNG(t, 20, 10))}, Credit: "Ada"}
	}
	pier := photo("Pier")
	if err := db.Create(&pier).Error; err != nil {
		t.Fatal(err)
	}
	summer := folder{Photos: []filedPhoto{photo("Quay"), {Image: media.Image{ID: pier.ID}}}} // of which GORM changes the FolderID alone
	if err := db.Create(&summer).Error; err != nil {
		t.Fatal(err)
	}
	boat := photo("Boat")
	if err := db.Model(&summer).Association("Photos").Append(&boat); err != nil {
		t.Fatal(err)
	}
	var got folder
	if err := db.Preload("Photos", func(tx *gorm.DB) *gorm.DB { return tx.Order("title") }).First(&got).Error; err != nil || len(got.Photos) != 3 {
		t.Fatalf("the folder is %+v, %v", got, err)
	}
	for i, title := range []string{"Boat", "Pier", "Quay"} {
		p := got.Photos[i]
		if isThere, err := store.Storage().Exists(t.Context(), p.File); p.Title != title || p.Credit != "Ada" || !isThere || err != nil {
			t.Errorf("a photo is %+v, and its file is there: %v, %v", p, isThere, err)
		}
	}
	for what, conflict := range map[string]clause.OnConflict{ // which is not about the ID, so the row that is there would get no file
		"another column": {Columns: []clause.Column{{Name: "title"}}, DoUpdates: clause.AssignmentColumns([]string{"credit"})},
		"nothing":        {DoUpdates: clause.AssignmentColumns([]string{"credit"})},
		"a constraint":   {OnConstraint: "titles", UpdateAll: true},
	} {
		if err := db.Clauses(conflict).Create(&filedPhoto{Image: photo("Quay").Image}).Error; err == nil || !strings.Contains(err.Error(), "what it is in conflict with") {
			t.Errorf("a conflict with %s: %v", what, err)
		}
	}
	boat.Upload = bytes.NewReader(rampPNG(t, 30, 10)) // which nobody could tell from the change of the folder
	if err := db.Model(&folder{ID: summer.ID}).Association("Photos").Append(&boat); err == nil || !strings.Contains(err.Error(), "set its Upload and save it") {
		t.Errorf("another file for one that is there: %v", err)
	}
}

type countedImage struct{ media.Image }

var saves int

func (*countedImage) AfterSave(*gorm.DB) error { saves++; return nil }

// Whether a statement is about the model of the project or about a media.Image.
func TestTheMethodsOfAModelAreCalledOnce(t *testing.T) {
	media.RegisterImageModel(&countedImage{})
	defer media.RegisterImageModel(nil)
	db := testutil.NewTestDB(t, &countedImage{}, &media.StoredRendition{}, &media.FormerFile{})
	media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	photo := func() media.Image { return media.Image{Upload: bytes.NewReader(rampPNG(t, 20, 10))} }
	own, plain := countedImage{photo()}, photo()
	for _, change := range []struct {
		name string
		do   func() error
	}{
		{"Create", func() error { return db.Create(&own).Error }},
		{"Create with a media.Image", func() error { return db.Create(&plain).Error }},
		{"Save", func() error { own.Upload = photo().Upload; return db.Save(&own).Error }},
		{"Save with a media.Image", func() error { plain.Upload = photo().Upload; return db.Save(&plain).Error }},
		{"Updates", func() error { return db.Model(&own).Updates(countedImage{photo()}).Error }},
		{"Updates with a media.Image", func() error { return db.Model(&own).Updates(photo()).Error }},
		{"Updates of a media.Image", func() error { return db.Model(&plain).Updates(photo()).Error }},
	} {
		if saves = 0; change.do() != nil || saves != 1 {
			t.Errorf("%s: AfterSave is called %d times", change.name, saves)
		}
	}
}
