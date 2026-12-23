package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/internal/testutil"
)

// fakeStorage is a storage backend in memory, with its own public URLs.
type fakeStorage struct {
	mu    sync.Mutex
	files map[string][]byte
	saved []string
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{files: map[string][]byte{}}
}

func (f *fakeStorage) Save(_ context.Context, path string, reader io.Reader) error {
	data, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = data
	f.saved = append(f.saved, path)
	return nil
}

func (f *fakeStorage) Get(_ context.Context, path string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.files[path]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (f *fakeStorage) Delete(_ context.Context, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, path)
	return nil
}

func (f *fakeStorage) URL(path string) string { return "https://files.example/" + path }

func (f *fakeStorage) Exists(_ context.Context, path string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[path]
	return ok, nil
}

func (f *fakeStorage) savedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saved)
}

func TestCustomStorageBackendIsUsed(t *testing.T) {
	storage := newFakeStorage()
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: storage})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		// The backend is process-wide: reset it for the next test.
		media.UseDefaultStorage(nil)
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	if got := (media.Image{File: "images/original/pic.png"}).URL(); got != "https://files.example/images/original/pic.png" {
		t.Errorf("image URL = %q, want the backend's", got)
	}

	cookie := signIn(t, app, "admin@test.dev", "pw-admin-1")
	uploaded := uploadImage(t, app, cookie)
	if storage.savedCount() == 0 {
		t.Fatal("the upload did not reach the configured backend")
	}
	if !strings.HasPrefix(uploaded, "https://files.example/") {
		t.Errorf("the uploaded image's URL = %q, want the backend's", uploaded)
	}
}

func TestMediaDirRootsTheDefaultStorage(t *testing.T) {
	dir := t.TempDir()
	app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		media.UseDefaultStorage(nil) // process-wide: reset it for the next test
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	cookie := signIn(t, app, "admin@test.dev", "pw-admin-1")
	fileURL := uploadImage(t, app, cookie)
	if !strings.HasPrefix(fileURL, "/media/") {
		t.Fatalf("the upload's URL = %q, want the disk backend's /media URL", fileURL)
	}

	stored := filepath.FromSlash(strings.TrimPrefix(fileURL, "/media/"))
	path := filepath.Join(dir, stored)
	if info, err := os.Stat(path); err != nil {
		t.Errorf("the upload is not under MediaDir: %v", err)
	} else if info.IsDir() {
		t.Errorf("the upload is a directory, not a file: %s", path)
	}
}

// uploadImage posts a small PNG through the admin API and returns its public URL.
func uploadImage(t *testing.T, app *gotail.App, cookie string) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", "pic.png")
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			img.Set(x, y, color.RGBA{R: 10, G: 120, B: 200, A: 255})
		}
	}
	if err := png.Encode(part, img); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/media/upload", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Image struct {
			FileURL string `json:"file_url"`
		} `json:"image"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("upload answer: %v (%s)", err, w.Body.String())
	}
	if out.Image.FileURL == "" {
		t.Fatalf("no file_url in %s", w.Body.String())
	}
	return out.Image.FileURL
}
