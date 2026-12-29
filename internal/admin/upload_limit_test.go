package admin_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/rbac"
)

// uploadStatus uploads a file as the superuser and returns the response unchecked.
func uploadStatus(t *testing.T, env *testEnv, path, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := makeMultipart(name, data)
	req := httptest.NewRequest("POST", path, body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: env.admin})
	w := httptest.NewRecorder()
	env.server.Handler().ServeHTTP(w, req)
	return w
}

// An upload is read into memory whole, so it needs a limit. The status is 413 so that a
// client can tell this from a bad request.
func TestUploadOverTheCeilingIsRefusedWith413(t *testing.T) {
	env := newEnv(t)

	const limit = 8 << 10
	env.setMaxUploadSize(limit)

	small := makeJPEG(t, 48, 48) // a real JPEG, comfortably under the limit
	if len(small) >= limit {
		t.Fatalf("test image is %d bytes, which is not under the %d-byte limit", len(small), limit)
	}
	if w := uploadStatus(t, env, "/admin/api/media/upload", "small.jpg", small); w.Code != http.StatusCreated {
		t.Fatalf("upload under the limit: %d %s", w.Code, w.Body.String())
	}

	// The bytes after the end of a JPEG are ignored, so this is still a valid image.
	large := append(append([]byte{}, small...), make([]byte, limit)...)
	w := uploadStatus(t, env, "/admin/api/media/upload", "large.jpg", large)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload over the limit: %d %s, want 413", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "too large") {
		t.Errorf("413 body = %s, want it to say the file is too large", body)
	}
}

// Documents have a handler of their own, which needs the limit as much.
func TestDocumentUploadOverTheCeilingIsRefusedWith413(t *testing.T) {
	env := newEnv(t)

	const limit = 4 << 10
	env.setMaxUploadSize(limit)

	small := []byte("a small text document")
	if w := uploadStatus(t, env, "/admin/api/documents/upload", "notes.txt", small); w.Code != http.StatusCreated {
		t.Fatalf("document under the limit: %d %s", w.Code, w.Body.String())
	}

	large := []byte(strings.Repeat("x", limit+1))
	w := uploadStatus(t, env, "/admin/api/documents/upload", "big.txt", large)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("document over the limit: %d %s, want 413", w.Code, w.Body.String())
	}
}

func TestTheMessageNamesTheLimitThatIsSet(t *testing.T) {
	env := newEnv(t)
	env.setMaxUploadSize(1 << 20)
	for _, size := range []int{1<<20 + 1, 3 << 20} { // the form around it has a limit, too
		w := uploadStatus(t, env, "/admin/api/documents/upload", "film.zip", make([]byte, size))
		if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "The limit is 1 MB.") {
			t.Errorf("a file of %d bytes: %d %s", size, w.Code, w.Body)
		}
	}
}

// The store reads one byte past the limit, to refuse a larger file instead of cutting it.
func TestFileOfExactlyTheLimitIsAccepted(t *testing.T) {
	env := newEnv(t)

	small := makeJPEG(t, 32, 32)
	env.setMaxUploadSize(int64(len(small)))

	if w := uploadStatus(t, env, "/admin/api/media/upload", "exact.jpg", small); w.Code != http.StatusCreated {
		t.Fatalf("file of exactly the limit: %d %s, want it accepted", w.Code, w.Body.String())
	}

	if w := uploadStatus(t, env, "/admin/api/media/upload", "over.jpg", append(append([]byte{}, small...), 'x')); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("one byte over the limit: %d, want 413", w.Code)
	}
}

// An import that uses the store directly has no request body to limit.
func TestStoreRefusesAnOversizedUploadWithoutHTTP(t *testing.T) {
	env := newEnv(t)
	env.setMaxUploadSize(64)

	_, err := env.media.UploadImage(t.Context(), media.Image{Title: "big.jpg"}, strings.NewReader(strings.Repeat("x", 100)))
	if err == nil {
		t.Fatal("store accepted an upload over its ceiling")
	}
	var tooLarge *media.TooLargeError
	if !asTooLarge(err, &tooLarge) {
		t.Fatalf("error = %v, want a *media.TooLargeError", err)
	}
	if tooLarge.Limit != 64 {
		t.Errorf("Limit = %d, want 64", tooLarge.Limit)
	}
	if tooLarge.Size <= 64 {
		t.Errorf("Size = %d, want the size that was refused", tooLarge.Size)
	}
}

func TestTheLargestNumberIsNoLimit(t *testing.T) {
	env := newEnv(t)
	env.setMaxUploadSize(math.MaxInt64)
	if w := uploadStatus(t, env, "/admin/api/media/upload", "image.jpg", makeJPEG(t, 48, 48)); w.Code != http.StatusCreated {
		t.Errorf("an image: %d %s", w.Code, w.Body)
	}
	if w := uploadStatus(t, env, "/admin/api/documents/upload", "notes.txt", []byte("notes")); w.Code != http.StatusCreated {
		t.Errorf("a document: %d %s", w.Code, w.Body)
	}
	if _, err := env.media.UploadImage(t.Context(), media.Image{Title: "x"}, bytes.NewReader(makeJPEG(t, 32, 32))); err != nil {
		t.Errorf("an image from code: %v", err)
	}
	if _, me := doJSON(t, env, "GET", "/admin/api/me", env.admin, nil); me["max_upload_size"] != 0.0 {
		t.Errorf("the admin is told a limit of %v", me["max_upload_size"])
	}
}

func TestASmallerLimitDoesNotHideAlreadyStoredFiles(t *testing.T) {
	env := newEnv(t)

	env.setMaxUploadSize(0) // no limit
	body := makeJPEG(t, 64, 64)
	rec := uploadStatus(t, env, "/admin/api/media/upload", "legacy.jpg", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Image struct {
			ID uint `json:"id"`
		} `json:"image"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding upload response: %v", err)
	}

	env.setMaxUploadSize(int64(len(body)) - 1)

	img, err := env.media.ImageByID(t.Context(), out.Image.ID)
	if err != nil {
		t.Fatalf("reading the stored image: %v", err)
	}
	file := img.Base().File
	if file == "" {
		t.Fatal("stored image has no file path")
	}
	if rc, err := env.media.Storage().Get(t.Context(), file); err != nil {
		t.Fatalf("the stored file is no longer readable under the smaller cap: %v", err)
	} else {
		_ = rc.Close()
	}
}

func asTooLarge(err error, target **media.TooLargeError) bool {
	return errors.As(err, target)
}

// Go keeps what a form has beyond 32 MB in files.
func TestALargeUploadLeavesNoFileBehind(t *testing.T) {
	env := newEnv(t)
	env.setMaxUploadSize(64 << 20)
	env.server.HandleExtension("POST import", rbac.PermMediaUpload, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		w.WriteHeader(http.StatusCreated)
	}))
	size := int64(33<<20 + os.Getpid()) // tells ours from the files of other programs, and of this test on another database
	for _, path := range []string{"/admin/api/documents/upload", "/admin/api/ext/import"} {
		if w := uploadStatus(t, env, path, "film.zip", make([]byte, size)); w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		left, err := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range left {
			if info, err := os.Stat(name); err == nil && info.Size() == size {
				t.Errorf("%s leaves %s", path, name)
				_ = os.Remove(name)
			}
		}
	}
}
