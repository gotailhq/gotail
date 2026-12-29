package site_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/site"
	"gotail.org/internal/testutil"
)

func newMediaEnv(t *testing.T, storage media.StorageBackend) (*media.Store, func(path string, header ...string) *httptest.ResponseRecorder) {
	t.Helper()
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	store := media.NewStore(db, storage)
	mux := http.NewServeMux()
	site.New(site.Options{DB: db, Pages: page.NewStore(db), Media: store, StaticDir: t.TempDir()}).RegisterAssets(mux)
	return store, func(path string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/media/"+path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
}

// A deleted file's name is free again, so the same URL can come to mean another file.
func TestMediaIsRevalidatedWhenItsNameIsReused(t *testing.T) {
	dir := t.TempDir()
	store, get := newMediaEnv(t, media.NewLocalBackend(dir))
	ctx := context.Background()

	img, err := store.UploadImage(ctx, media.Image{Title: "pic"}, bytes.NewReader(makeJPEG(t, 8, 8)))
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, img.File), before, before); err != nil {
		t.Fatal(err)
	}
	first := get(img.File)
	if cc := first.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
		t.Errorf("Cache-Control = %q, which never looks again", cc)
	}
	etag := first.Header().Get("ETag")
	if w := get(img.File, "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Errorf("an unchanged file answers %d, want 304", w.Code)
	}
	if err := store.Delete(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	other := makeJPEG(t, 16, 16)
	again, err := store.UploadImage(ctx, media.Image{Title: "pic"}, bytes.NewReader(other))
	if err != nil {
		t.Fatal(err)
	}
	if again.File != img.File {
		t.Fatalf("the name was not reused: %q, %q", img.File, again.File)
	}
	if w := get(img.File, "If-None-Match", etag); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), other) {
		t.Errorf("the new file answers %d with %d bytes, want 200 with %d", w.Code, w.Body.Len(), len(other))
	}
}

func TestALargePictureInATextIsSmaller(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.Document{})
	store := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	handler := site.New(site.Options{DB: db, Pages: page.NewStore(db), Media: store, StaticDir: t.TempDir()})
	ctx := streamfield.WithResolvers(context.Background(), handler.Resolvers())
	var moves bytes.Buffer
	if err := gif.Encode(&moves, image.NewPaletted(image.Rect(0, 0, 1800, 2), color.Palette{color.Black}), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		title string
		data  []byte
		want  string
	}{
		{"photo", makeJPEG(t, 2000, 1000), `<img src="/media/images/renditions/photo.max-1600x1600.format-webp.webp" alt="" width="1600" height="800">`},
		{"small", makeJPEG(t, 1600, 20), `<img src="/media/images/original/small.jpg" alt="" width="1600" height="20">`},
		{"portrait", makeJPEG(t, 1700, 1800), `<img src="/media/images/renditions/portrait.max-1600x16383.format-webp.webp" alt="" width="1600" height="1694">`},
		{"chat", makeJPEG(t, 200, 3000), `<img src="/media/images/renditions/chat.max-1600x16383.format-webp.webp" alt="" width="200" height="3000">`},
		{"longest", makeJPEG(t, 10, 16384), `<img src="/media/images/renditions/longest.max-1600x16383.format-webp.webp" alt="" width="10" height="16383">`},
		{"moves", moves.Bytes(), `<img src="/media/images/original/moves.gif" alt="" width="1800" height="2">`},
	} {
		img, err := store.UploadImage(ctx, media.Image{Title: c.title}, bytes.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := richtext.HTML(ctx, fmt.Sprintf(`<img src="image:%d">`, img.ID)); err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", c.title, err, got, c.want)
		}
		block, err := blocks.ImageChooserBlock{ImageID: img.ID}.RenderPublic(ctx)
		if src := c.want[:strings.Index(c.want, " alt")]; err != nil || !strings.Contains(string(block), src[5:]) {
			t.Errorf("the block of %s: %v\n%s", c.title, err, block)
		}
	}
}

// Not everybody copies the folder with the copies, because they can be made again.
func TestACopyWhoseFileIsGoneIsMadeAgain(t *testing.T) {
	dir := t.TempDir()
	store, get := newMediaEnv(t, media.NewLocalBackend(dir))
	img, err := store.UploadImage(t.Context(), media.Image{Title: "pic"}, bytes.NewReader(makeJPEG(t, 80, 40)))
	if err != nil {
		t.Fatal(err)
	}
	img.FocalPointX, img.FocalPointY = new(70), new(10)
	if err := store.SaveImage(t.Context(), img); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, filter := range []string{"width-20", "fill-20x20"} {
		made, err := store.MakeRendition(t.Context(), img.ID, filter)
		if err != nil {
			t.Fatal(err)
		}
		before[made.File] = get(made.File).Body.Bytes()
	}
	if err := os.RemoveAll(filepath.Join(dir, "images", "renditions")); err != nil {
		t.Fatal(err)
	}
	var visitors sync.WaitGroup
	for file, want := range before {
		for range 5 {
			visitors.Go(func() {
				if w := get(file); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), want) {
					t.Errorf("%s answers %d with %d bytes, want 200 with %d", file, w.Code, w.Body.Len(), len(want))
				}
			})
		}
	}
	visitors.Wait()
	if w := get("images/renditions/pic.width-21.jpg"); w.Code != http.StatusNotFound {
		t.Errorf("a size that nobody has made answers %d, want 404", w.Code)
	}
	if files, err := os.ReadDir(filepath.Join(dir, "images", "renditions")); err != nil || len(files) != len(before) {
		t.Errorf("there are %d files (%v), want %d", len(files), err, len(before))
	}
}

func TestMediaAnswersARange(t *testing.T) {
	store, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	doc, err := store.UploadDocument(context.Background(), media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	if w := get(doc.File, "Range", "bytes=2-4"); w.Code != http.StatusPartialContent || w.Body.String() != "234" {
		t.Errorf("range answers %d %q", w.Code, w.Body.String())
	}
}

func TestAMediaDirectoryIsNotAFile(t *testing.T) {
	store, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	if _, err := store.UploadDocument(context.Background(), media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	if w := get("documents"); w.Code != http.StatusNotFound {
		t.Errorf("a directory answers %d, want 404", w.Code)
	}
}

func TestDownloadNames(t *testing.T) {
	store, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	ctx := context.Background()
	for _, tc := range []struct{ title, filename, want string }{
		{"Report", "Annual Report.pdf", "Annual Report.pdf"},
		{"Report", "Annual Report.PDF", "Annual Report.PDF"},
		{"Звіт", "Звіт 2025.pdf", "Звіт 2025.pdf"},
		{"Read me", "README", "README"},
		{"Say \"hi\"", "", "Say \"hi\""},
	} {
		doc, err := store.UploadDocument(ctx, media.Document{Title: tc.title, DownloadFilename: tc.filename}, strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		header := get(doc.File).Header().Get("Content-Disposition")
		kind, params, err := mime.ParseMediaType(header)
		if err != nil || kind != "attachment" || params["filename"] != tc.want {
			t.Errorf("%q: Content-Disposition = %s (%v), want the name %q", tc.filename, header, err, tc.want)
		}
	}
}

// streamStorage is a backend whose files cannot be rewound, as with most object stores.
type streamStorage struct{ media.StorageBackend }

func (s streamStorage) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	rc, err := s.StorageBackend.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{rc, rc}, nil
}

func TestMediaFromABackendThatOnlyStreams(t *testing.T) {
	store, get := newMediaEnv(t, streamStorage{media.NewLocalBackend(t.TempDir())})
	doc, err := store.UploadDocument(context.Background(), media.Document{Title: "a", DownloadFilename: "a.txt"}, strings.NewReader("streamed"))
	if err != nil {
		t.Fatal(err)
	}
	if w := get(doc.File); w.Code != http.StatusOK || w.Body.String() != "streamed" {
		t.Errorf("answers %d %q", w.Code, w.Body.String())
	}
}
