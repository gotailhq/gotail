package media

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/internal/testutil"
)

// TestShortHashCollisionLengthensTheName forces the collision path with an
// artificially short hash, because at production length it is unreachable: it
// would take about four billion files before two shared eight hex characters.
//
// What it pins is that a collision lengthens the name instead of overwriting the
// file already there. Silent replacement would be the worst outcome — one
// uploader's file disappearing because another's happened to hash the same.
func TestShortHashCollisionLengthensTheName(t *testing.T) {
	db := testutil.NewTestDB(t, &Image{}, &Rendition{}, &Document{})
	store := NewStore(db, NewLocalBackend(t.TempDir()))
	// One character: collisions are certain among a handful of files.
	store.hashLen = 1
	ctx := context.Background()

	// Two sets of bytes that differ but need not collide at one character yet.
	first := []byte("the first document, long enough to be its own file")
	second := []byte("a different document that is also long enough")

	d1, err := store.UploadDocument(ctx, "first", "first.txt", bytes.NewReader(first), 0)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := store.UploadDocument(ctx, "second", "second.txt", bytes.NewReader(second), 0)
	if err != nil {
		t.Fatal(err)
	}

	// Whether or not these two collided at one character, each must be readable
	// and must hold its own bytes: a collision must never have cost a file.
	for _, tc := range []struct {
		path string
		want []byte
	}{{d1.File, first}, {d2.File, second}} {
		rc, err := store.Storage().Get(ctx, tc.path)
		if err != nil {
			t.Fatalf("reading %s: %v", tc.path, err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		if !bytes.Equal(buf.Bytes(), tc.want) {
			t.Errorf("%s holds %q, want %q", tc.path, buf.String(), string(tc.want))
		}
	}

	// The same bytes again must reuse the file rather than lengthen the name:
	// deduplication is the point of addressing by content.
	again, err := store.UploadDocument(ctx, "first again", "first.txt", bytes.NewReader(first), 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.File != d1.File {
		t.Errorf("re-uploading identical bytes stored a second copy: %q vs %q", again.File, d1.File)
	}
}

// TestShortHashCollisionIsResolvedNotGuessed checks the lengthening directly: with
// a one-character hash, several distinct files want the same name, and the later
// arrivals must get names of their own rather than replacing what is there.
//
// The names it produces are deliberately shorter than a real hash, so they are
// not valid media URLs — minHashLen exists to refuse exactly that. What is
// checked here is that no two files share a name, and that every file still holds
// its own bytes.
func TestShortHashCollisionIsResolvedNotGuessed(t *testing.T) {
	db := testutil.NewTestDB(t, &Image{}, &Rendition{}, &Document{})
	store := NewStore(db, NewLocalBackend(t.TempDir()))
	store.hashLen = 1
	ctx := context.Background()

	seen := map[string]int{}
	var lengthened int
	for i := 0; i < 12; i++ {
		body := []byte("document number " + strings.Repeat("x", i) + " with unique contents")
		d, err := store.UploadDocument(ctx, "doc", "doc.txt", bytes.NewReader(body), 0)
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
		if prev, clash := seen[d.File]; clash {
			t.Fatalf("upload %d shares the name %q with upload %d", i, d.File, prev)
		}
		seen[d.File] = i
		if len(d.File) > len("documents/")+1+len(".txt") {
			lengthened++
		}

		// Whatever the name, it holds this upload's own bytes.
		rc, err := store.Storage().Get(ctx, d.File)
		if err != nil {
			t.Fatalf("reading %s: %v", d.File, err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		if !bytes.Equal(buf.Bytes(), body) {
			t.Errorf("%s holds %q, want %q", d.File, buf.String(), string(body))
		}
	}

	if lengthened == 0 {
		t.Error("no name was ever lengthened, so the collision path was not exercised")
	}
}
