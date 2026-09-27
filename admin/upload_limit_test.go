package admin_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
	"github.com/gotailhq/gotail/core/media"
)

// uploadStatus posts a file to an upload endpoint as the superuser and returns
// the response, without asserting anything about it.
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

// TestUploadOverTheCeilingIsRefusedWith413 covers the upload cap end to end: a
// file within the limit is stored, and one over it is refused as too large
// rather than as a bad request, because a client has to be able to tell those
// apart to say something useful to whoever is uploading.
//
// The point of the cap is memory: an upload is read whole into memory before it
// is stored, so without it one request decides how much memory the process
// needs.
func TestUploadOverTheCeilingIsRefusedWith413(t *testing.T) {
	env := newEnv(t)

	// 8 KiB is far below the 32 MiB default and far above anything a small test
	// image needs, so the boundary is the limit and not the file.
	const limit = 8 << 10
	env.setMaxUploadSize(limit)

	small := makeJPEG(t, 48, 48) // a real JPEG, comfortably under the limit
	if len(small) >= limit {
		t.Fatalf("test image is %d bytes, which is not under the %d-byte limit", len(small), limit)
	}
	if w := uploadStatus(t, env, "/admin/api/media/upload", "small.jpg", small); w.Code != http.StatusCreated {
		t.Fatalf("upload under the limit: %d %s", w.Code, w.Body.String())
	}

	// A JPEG that is a valid image and simply too big: the last bytes of a JPEG
	// are not part of any segment, so padding keeps it decodable.
	large := append(append([]byte{}, small...), make([]byte, limit)...)
	w := uploadStatus(t, env, "/admin/api/media/upload", "large.jpg", large)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload over the limit: %d %s, want 413", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "too large") {
		t.Errorf("413 body = %s, want it to say the file is too large", body)
	}
}

// TestDocumentUploadOverTheCeilingIsRefusedWith413 is the same for the document
// library, which has its own handler: both routes have to cap the body, or the
// one that does not becomes the way in.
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

// TestFileOfExactlyTheLimitIsAccepted pins the boundary: the cap reads one byte
// past the limit to tell "exactly the limit" from "over it", so a file of
// exactly the limit must be stored rather than truncated or refused. A plain
// io.LimitReader would silently truncate here and store a corrupt file under a
// hash that claims otherwise.
func TestFileOfExactlyTheLimitIsAccepted(t *testing.T) {
	env := newEnv(t)

	small := makeJPEG(t, 32, 32)
	env.setMaxUploadSize(int64(len(small)))

	if w := uploadStatus(t, env, "/admin/api/media/upload", "exact.jpg", small); w.Code != http.StatusCreated {
		t.Fatalf("file of exactly the limit: %d %s, want it accepted", w.Code, w.Body.String())
	}

	// One byte more is refused, so the boundary is where it is claimed to be.
	if w := uploadStatus(t, env, "/admin/api/media/upload", "over.jpg", append(append([]byte{}, small...), 'x')); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("one byte over the limit: %d, want 413", w.Code)
	}
}

// TestStoreRefusesAnOversizedUploadWithoutHTTP covers the ceiling where it
// actually lives. The admin caps the request body as well, which is what stops
// an oversized upload before it is read, but a project importing files through
// the store directly never goes near a request — and the store is what reads
// them into memory.
func TestStoreRefusesAnOversizedUploadWithoutHTTP(t *testing.T) {
	env := newEnv(t)
	env.setMaxUploadSize(64)

	_, err := env.media.Upload(t.Context(), "big.jpg", strings.NewReader(strings.Repeat("x", 100)), 0)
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

// TestASmallerLimitDoesNotHideAlreadyStoredFiles: the ceiling applies to
// uploading, not to serving. Lowering MaxUploadSize on a site that already holds
// larger files must not make those files unreachable — they are still rows with
// paths, and the public media route reads them from disk whatever the limit now
// says. Otherwise tightening the cap would silently break existing content.
func TestASmallerLimitDoesNotHideAlreadyStoredFiles(t *testing.T) {
	env := newEnv(t)

	// Store a file with a generous ceiling, the way it would have been uploaded
	// before the cap was lowered.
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

	// Now tighten the cap below the size of the stored file.
	env.setMaxUploadSize(int64(len(body)) - 1)

	// The stored image must still resolve: the ceiling is not a visibility rule.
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

// TestUploadLimitDefaultsToTheStore keeps the two ceilings in step: a server
// built directly over a store inherits that store's limit, so a project that
// only configures the store does not end up with an uncapped request body.
func TestUploadLimitDefaultsToTheStore(t *testing.T) {
	env := newEnv(t)
	if got, want := env.server.MaxUploadSize(), env.media.MaxUploadSize(); got != want {
		t.Fatalf("server cap = %d, store cap = %d, want them equal", got, want)
	}
	if env.media.MaxUploadSize() != media.DefaultMaxUploadSize {
		t.Errorf("default store cap = %d, want %d", env.media.MaxUploadSize(), media.DefaultMaxUploadSize)
	}
}

// asTooLarge is errors.As for *media.TooLargeError, kept out of the test bodies
// so each one reads as an assertion about behavior.
func asTooLarge(err error, target **media.TooLargeError) bool {
	return errors.As(err, target)
}
