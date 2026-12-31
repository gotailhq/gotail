package site_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/site"
	"gotail.org/internal/testutil"
)

func newMediaEnv(t *testing.T, storage media.StorageBackend) (*gorm.DB, *media.Store, func(path string, header ...string) *httptest.ResponseRecorder) {
	t.Helper()
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{})
	store := media.NewStore(db, storage)
	mux := http.NewServeMux()
	site.New(site.Options{DB: db, Pages: page.NewStore(db), Media: store, StaticDir: t.TempDir()}).RegisterAssets(mux)
	return db, store, func(path string, header ...string) *httptest.ResponseRecorder {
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
	db, store, get := newMediaEnv(t, media.NewLocalBackend(dir))
	ctx := context.Background()

	img := testutil.Stored(t, db, media.Image{Title: "pic", Upload: bytes.NewReader(makeJPEG(t, 8, 8))})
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
	again := testutil.Stored(t, db, media.Image{Title: "pic", Upload: bytes.NewReader(other)})
	if again.File != img.File {
		t.Fatalf("the name was not reused: %q, %q", img.File, again.File)
	}
	if w := get(img.File, "If-None-Match", etag); w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), other) {
		t.Errorf("the new file answers %d with %d bytes, want 200 with %d", w.Code, w.Body.Len(), len(other))
	}
}

func TestALargePictureInATextIsSmaller(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{})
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
		img := testutil.Stored(t, db, media.Image{Title: c.title, Upload: bytes.NewReader(c.data)})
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
	db, store, get := newMediaEnv(t, media.NewLocalBackend(dir))
	img := testutil.Stored(t, db, media.Image{Title: "pic", Upload: bytes.NewReader(makeJPEG(t, 80, 40))})
	img.FocalPointX, img.FocalPointY = new(70), new(10)
	if err := db.Save(img).Error; err != nil {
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

// Somebody has a link to a picture or to a document, and its file is replaced.
func TestAnOldAddressGivesTheFileOfToday(t *testing.T) {
	db, store, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	img := testutil.Stored(t, db, media.Image{Title: "pic", Upload: bytes.NewReader(makeJPEG(t, 80, 40))})
	doc := testutil.Stored(t, db, media.Document{Title: "Menu", Upload: strings.NewReader("Fish"), DownloadFilename: "menu.txt"})
	old, oldDoc := img.File, doc.File
	oldCopy, err := store.MakeRendition(t.Context(), img.ID, "width-20")
	if err != nil {
		t.Fatal(err)
	}
	var drawn bytes.Buffer
	if err := png.Encode(&drawn, image.NewGray(image.Rect(0, 0, 60, 60))); err != nil {
		t.Fatal(err)
	}
	picture := slices.Clone(drawn.Bytes())
	img.Upload, doc.Upload, doc.DownloadFilename = &drawn, strings.NewReader("Salad"), "summer.txt"
	if err := errors.Join(db.Save(img).Error, db.Save(doc).Error); err != nil {
		t.Fatal(err)
	}
	newCopy, err := store.MakeRendition(t.Context(), img.ID, "width-20")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{old: string(picture), oldCopy.File: get(newCopy.File).Body.String()} {
		if w := get(path); w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s answers %d with %d bytes of %s", path, w.Code, w.Body.Len(), w.Header().Get("Content-Type"))
		}
	}
	if w := get(oldDoc); w.Code != http.StatusOK || w.Body.String() != "Salad" || w.Header().Get("Content-Disposition") != `attachment; filename=summer.txt` {
		t.Errorf("%s answers %d %q, %q", oldDoc, w.Code, w.Body, w.Header().Get("Content-Disposition"))
	}
	if w := get("images/original/other.jpg"); w.Code != http.StatusNotFound {
		t.Errorf("an address that never was answers %d", w.Code)
	}
}

func TestMediaAnswersARange(t *testing.T) {
	db, _, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	doc := testutil.Stored(t, db, media.Document{Title: "a", DownloadFilename: "a.txt", Upload: strings.NewReader("0123456789")})
	if w := get(doc.File, "Range", "bytes=2-4"); w.Code != http.StatusPartialContent || w.Body.String() != "234" {
		t.Errorf("range answers %d %q", w.Code, w.Body.String())
	}
}

func TestAMediaDirectoryIsNotAFile(t *testing.T) {
	db, _, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	testutil.Stored(t, db, media.Document{Title: "a", DownloadFilename: "a.txt", Upload: strings.NewReader("a")})
	if w := get("documents"); w.Code != http.StatusNotFound {
		t.Errorf("a directory answers %d, want 404", w.Code)
	}
}

func TestDownloadNames(t *testing.T) {
	db, _, get := newMediaEnv(t, media.NewLocalBackend(t.TempDir()))
	for _, tc := range []struct{ title, filename, want string }{
		{"Report", "Annual Report.pdf", "Annual Report.pdf"},
		{"Report", "Annual Report.PDF", "Annual Report.PDF"},
		{"Звіт", "Звіт 2025.pdf", "Звіт 2025.pdf"},
		{"Read me", "README", "README"},
		{"Say \"hi\"", "", "Say \"hi\""},
	} {
		doc := testutil.Stored(t, db, media.Document{Title: tc.title, DownloadFilename: tc.filename, Upload: strings.NewReader("x")})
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
	db, _, get := newMediaEnv(t, streamStorage{media.NewLocalBackend(t.TempDir())})
	doc := testutil.Stored(t, db, media.Document{Title: "a", DownloadFilename: "a.txt", Upload: strings.NewReader("streamed")})
	if w := get(doc.File); w.Code != http.StatusOK || w.Body.String() != "streamed" {
		t.Errorf("answers %d %q", w.Code, w.Body.String())
	}
}

// remoteStorage is somewhere else, and can be out of reach or break off in the middle of a file.
type remoteStorage struct {
	media.StorageBackend
	isAway     bool
	misses     int   // so many times Get does not find a file, as if somebody stored it right after that
	leaves     int   // so many times Exists finds a file, as if somebody took it away right after that
	breaksOff  int64 // after so many bytes, unless it is 0
	isSeekable bool
}

var errAway = errors.New("no route to the storage")

func (s *remoteStorage) Exists(ctx context.Context, path string) (bool, error) {
	if s.isAway {
		return false, errAway
	}
	if s.leaves > 0 {
		s.leaves--
		return true, nil
	}
	return s.StorageBackend.Exists(ctx, path)
}

func (s *remoteStorage) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	if s.isAway {
		return nil, errAway
	}
	if s.misses > 0 {
		s.misses--
		return nil, fs.ErrNotExist
	}
	file, err := s.StorageBackend.Get(ctx, path)
	if err != nil || s.breaksOff == 0 {
		return file, err
	}
	part := io.MultiReader(io.LimitReader(file, s.breaksOff), iotest.ErrReader(errAway))
	if s.isSeekable {
		return struct {
			io.Reader
			io.Seeker
			io.Closer
		}{part, file.(io.Seeker), file}, nil
	}
	return struct {
		io.Reader
		io.Closer
	}{part, file}, nil
}

func TestAFileOfAStorageThatDoesNotAnswerIsNotMissing(t *testing.T) {
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(old)
	storage := &remoteStorage{StorageBackend: media.NewLocalBackend(t.TempDir())}
	db, _, get := newMediaEnv(t, storage)
	doc := testutil.Stored(t, db, media.Document{Title: "a", DownloadFilename: "a.txt", Upload: strings.NewReader("a")})
	for _, isAway := range []bool{true, false} {
		storage.isAway = isAway
		for _, path := range []string{"documents/b.txt", "documents/" + strings.Repeat("b", 300), "documents%5C..%5C..%5Cb", "documents"} {
			if w := get(path); w.Code != http.StatusNotFound {
				t.Errorf("away %v: %.30s answers %d, want 404", isAway, path, w.Code)
			}
		}
	}
	storage.misses = 1
	if w := get(doc.File); w.Code != http.StatusOK || w.Body.String() != "a" {
		t.Errorf("a file that has come in the meantime answers %d with %q", w.Code, w.Body)
	}
	menu := testutil.Stored(t, db, media.Document{Title: "menu", DownloadFilename: "menu.txt", Upload: strings.NewReader("Fish")})
	was := menu.File
	menu.Upload = strings.NewReader("Salad")
	if err := db.Save(menu).Error; err != nil {
		t.Fatal(err)
	}
	storage.leaves = 1
	if w := get(was); w.Code != http.StatusOK || w.Body.String() != "Salad" {
		t.Errorf("a file that is replaced in the meantime answers %d with %q", w.Code, w.Body)
	}
	if logged.Len() > 0 {
		t.Errorf("files that nobody has uploaded, or that have just come or gone, are in the log: %s", &logged)
	}
	storage.isAway = true
	if w := get(doc.File); w.Code != http.StatusServiceUnavailable || !strings.Contains(logged.String(), errAway.Error()) {
		t.Errorf("a file of the library answers %d, want 503, and the log says %q", w.Code, &logged)
	}
	storage.isAway = false
	if err := storage.Delete(t.Context(), doc.File); err != nil {
		t.Fatal(err)
	}
	if w := get(doc.File); w.Code != http.StatusNotFound {
		t.Errorf("a file that is lost answers %d, want 404", w.Code)
	}
}

func TestADownloadThatBreaksOffDoesNotLookComplete(t *testing.T) {
	for _, isSeekable := range []bool{false, true} {
		var logged bytes.Buffer
		storage := &remoteStorage{StorageBackend: media.NewLocalBackend(t.TempDir()), isSeekable: isSeekable}
		db := testutil.NewTestDB(t, &page.BasePage{}, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{})
		store, mux := media.NewStore(db, storage), http.NewServeMux()
		log := slog.New(slog.NewTextHandler(&logged, nil))
		site.New(site.Options{DB: db, Pages: page.NewStore(db), Media: store, StaticDir: t.TempDir(), Logger: log}).RegisterAssets(mux)
		doc := testutil.Stored(t, db, media.Document{Title: "film", DownloadFilename: "film.bin", Upload: bytes.NewReader(make([]byte, 100_000))})
		calm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // Gin does the same
			defer func() { _ = recover() }()
			mux.ServeHTTP(w, r)
		})
		late := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 0)
			defer cancel()
			mux.ServeHTTP(w, r.WithContext(ctx))
		})
		for name, router := range map[string]http.Handler{"net/http": mux, "a router that goes on after a panic": calm, "a router whose time limit is over": late} {
			server := httptest.NewServer(router)
			defer server.Close()
			for _, after := range []int64{0, 50_000} {
				storage.breaksOff = after
				logged.Reset()
				answer, err := http.Get(server.URL + "/media/" + doc.File)
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(answer.Body)
				answer.Body.Close()
				if isWhole := after == 0; isWhole != (err == nil) || isWhole != (len(got) == 100_000) || isWhole != (logged.Len() == 0) {
					t.Errorf("%s, seekable %v, broken off after %d: the browser gets %d bytes and %v, the log says %q", name, isSeekable, after, len(got), err, &logged)
				}
			}
		}
	}
}
