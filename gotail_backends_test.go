package gotail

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
	"strings"
	"sync"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/internal/testutil"
	"gorm.io/gorm"
)

// fakeSearch is a search backend of a project's own: it records what it was asked
// to do and answers from memory, so a test can tell whether the app used it rather
// than the built-in one.
type fakeSearch struct {
	mu       sync.Mutex
	indexed  map[string]string // "type/id" -> body
	rebuilt  bool
	queries  []string
	answered []search.SearchResult
}

func newFakeSearch(hits ...search.SearchResult) *fakeSearch {
	return &fakeSearch{indexed: map[string]string{}, answered: hits}
}

func (f *fakeSearch) Index(_ context.Context, contentType string, id uint, data map[string]interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indexed[contentType+"/"+itoa(id)] = str(data["body_text"])
	return nil
}

func (f *fakeSearch) Remove(_ context.Context, contentType string, id uint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.indexed, contentType+"/"+itoa(id))
	return nil
}

func (f *fakeSearch) Search(_ context.Context, query string, _ search.SearchOptions) ([]search.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	return f.answered, nil
}

func (f *fakeSearch) RebuildIndex(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebuilt = true
	return nil
}

func (f *fakeSearch) indexedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.indexed)
}

// fakeStorage is a storage backend of a project's own: files are held in memory,
// and their public URLs point somewhere the backend decides rather than at the
// site's own /media path.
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

// TestCustomSearchBackendIsUsed: a project's own backend answers the search and
// does the indexing, and the built-in one is not built at all.
func TestCustomSearchBackendIsUsed(t *testing.T) {
	fake := newFakeSearch(search.SearchResult{ContentType: "e2e.E2EPage", ID: 9, Title: "From the backend"})
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Setup()

	if app.Search() != search.SearchBackend(fake) {
		t.Fatal("the app does not answer with the configured search backend")
	}
	if !fake.rebuilt {
		t.Error("Setup did not rebuild through the configured backend")
	}
	// Setup indexes the content that already exists — the site's home page — so the
	// backend is what the startup pass wrote to.
	before := fake.indexedCount()
	if before == 0 {
		t.Error("Setup indexed nothing through the configured backend")
	}

	// Indexing goes to the backend, not to a table of its own.
	if err := app.SearchIndexer().Index(context.Background(), search.Entry{
		Type: "e2e.E2EPage", ID: 9, Title: "From a page", Body: "the body text",
	}); err != nil {
		t.Fatal(err)
	}
	if fake.indexedCount() != before+1 || fake.indexed["e2e.E2EPage/9"] != "the body text" {
		t.Errorf("the backend holds %d entries (%v), want one more", fake.indexedCount(), fake.indexed)
	}

	// And a query reaches it.
	hits, err := app.Search().Search(context.Background(), "anything", search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.queries) != 1 || len(hits) != 1 || hits[0].Title != "From the backend" {
		t.Errorf("queries = %v, hits = %+v", fake.queries, hits)
	}
}

// TestCustomStorageBackendIsUsed: an upload is written through the configured
// backend, and the URL a record reports comes from that backend rather than from
// the site's own /media path.
func TestCustomStorageBackendIsUsed(t *testing.T) {
	storage := newFakeStorage()
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, Storage: storage})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		// The installed backend is process-wide, like the page defaults: put the
		// convention back for whatever runs next.
		media.UseDefaultStorage(nil)
	}()
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin-1", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	app.Setup()

	// A record on its own asks the installed backend for its URL.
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

// TestMediaDirIsTheDefaultStorage: without a backend the disk one is used, rooted
// where Config says, and its URLs keep the /media prefix.
func TestMediaDirIsTheDefaultStorage(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{MediaDir: dir}
	if cfg.MediaStorage() == nil {
		t.Fatal("MediaStorage returned nothing")
	}
	app, err := New(Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, MediaDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		app.Close()
		media.UseDefaultStorage(nil) // back to the convention for the next test
	}()

	if got := (media.Image{File: "images/original/pic.png"}).URL(); got != "/media/images/original/pic.png" {
		t.Errorf("image URL = %q, want the local one", got)
	}
}

// signIn returns the session cookie for an account.
func signIn(t *testing.T, app *App, email, password string) string {
	t.Helper()
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/login", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c.Value
		}
	}
	t.Fatalf("no session cookie in %v", w.Result().Cookies())
	return ""
}

// uploadImage posts a small PNG through the admin API and returns the row's
// public URL.
func uploadImage(t *testing.T, app *App, cookie string) string {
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

// itoa keeps the fake backends' keys simple without pulling in fmt.
func itoa(id uint) string {
	if id == 0 {
		return "0"
	}
	var digits []byte
	for id > 0 {
		digits = append([]byte{byte('0' + id%10)}, digits...)
		id /= 10
	}
	return string(digits)
}

// str reads a string out of the data map the indexer hands a backend.
func str(v any) string {
	s, _ := v.(string)
	return s
}
