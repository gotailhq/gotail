package tests

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/internal/testutil"
)

type withDB interface{ DB() *gorm.DB }

// pagesOf is what the admin of an app works with. Code of a project uses GORM.
func pagesOf(app withDB) *page.Store { return page.NewStore(app.DB()) }

// mediaOf is the same for images and documents.
func mediaOf(app withDB) *media.Store { return media.LibraryOf(app.DB()) }

// searchOf is what the search box of the admin asks. Code of a project uses search.For.
func searchOf(app withDB) *search.Indexer { return search.IndexerOf(app.DB()) }

func newSuperuser(app withDB, email, password, firstName, lastName string) (*auth.User, error) {
	u := auth.User{Email: email, Password: password, FirstName: firstName, LastName: lastName, IsSuperuser: true, IsActive: true}
	return &u, app.DB().Create(&u).Error
}

// frontOf returns the default site, and its page at "/".
func frontOf(ctx context.Context, app withDB) (*page.Site, *page.BasePage, error) {
	var site page.Site
	if err := app.DB().WithContext(ctx).Where("is_default_site").First(&site).Error; err != nil {
		return nil, nil, err
	}
	root, err := pagesOf(app).GetPage(ctx, site.RootPageID)
	return &site, root, err
}

func TestAProjectOpensTheFilesOfItsLibrary(t *testing.T) {
	p := newProject(t, gotail.Config{}, nil, &section{})
	menu := testutil.Stored(t, p.DB(), media.Document{Title: "Menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")})
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	quay := testutil.Stored(t, p.DB(), media.Image{Title: "Quay", Upload: bytes.NewReader(picture.Bytes())})

	read := func(open func() (io.ReadCloser, error)) string {
		t.Helper()
		file, err := open()
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		content, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	if got := read(menu.Open); got != "Fish" {
		t.Errorf("the document has %q", got)
	}
	if got := read(quay.Open); got != picture.String() {
		t.Errorf("the image has %d bytes, and not the %d that were uploaded", len(got), picture.Len())
	}
	for name, open := range map[string]func() (io.ReadCloser, error){
		"an image that is not stored": media.Image{}.Open, "a file that is gone": media.Document{File: "documents/gone.pdf"}.Open, "a file outside": media.Image{File: "../gotail.db"}.Open,
	} {
		if file, err := open(); err == nil {
			file.Close()
			t.Errorf("%s was opened", name)
		}
	}
}
