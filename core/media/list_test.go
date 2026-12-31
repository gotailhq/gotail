package media_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"gotail.org/core/media"
	"gotail.org/internal/testutil"
	"gotail.org/internal/together"
)

// readerStorage tells which files are read, and lets a test hold the reading up or make it fail.
type readerStorage struct {
	media.StorageBackend
	mu   sync.Mutex
	read []string
	get  func(path string)
}

func (s *readerStorage) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	s.mu.Lock()
	s.read = append(s.read, strings.TrimSuffix(path[strings.LastIndex(path, "/")+1:], ".jpg"))
	s.mu.Unlock()
	s.get(path)
	return s.StorageBackend.Get(ctx, path)
}

func (s *readerStorage) names() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.read, " ")
}

// newList is a library with nine pictures, p1 to p9, that one query has brought together. There are eight processors.
func newList(t *testing.T) (*media.Store, *readerStorage, []uint) {
	t.Helper()
	procs := runtime.GOMAXPROCS(8)
	t.Cleanup(func() { runtime.GOMAXPROCS(procs) })
	db := testutil.NewTestDB(t, &media.Image{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{})
	if err := together.Use(db, func(reflect.Type) string { return "" }); err != nil {
		t.Fatal(err)
	}
	storage := &readerStorage{StorageBackend: media.NewLocalBackend(t.TempDir()), get: func(string) {}}
	store := media.NewStore(db, storage)
	var ids []uint
	for i := range 9 {
		img, err := store.UploadImage(t.Context(), media.Image{Title: fmt.Sprint("p", i+1)}, bytes.NewReader(makeJPEG(t, 60, 40)))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, img.ID)
	}
	together.Note(db, media.ImageTable(), ids)
	return store, storage, ids
}

func show(t *testing.T, store *media.Store, id uint, width int) {
	t.Helper()
	p, err := store.Rendition(t.Context(), id, fmt.Sprint("width-", width))
	if err != nil || p.Width != width {
		t.Errorf("picture %d is %+v, %v", id, p, err)
	}
}

func TestThePicturesOfAListAreMadeAtTheSameTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, storage, ids := newList(t)
		show(t, store, ids[0], 30) // a large one, before the list
		store.Wait()
		if got := storage.names(); got != "p1" {
			t.Errorf("for the first picture %s are read, want p1 alone", got)
		}
		show(t, store, ids[1], 20)
		store.Wait()

		open := make(chan struct{})
		storage.get = func(string) { <-open }
		var visitors sync.WaitGroup
		for range 2 {
			visitors.Go(func() { show(t, store, ids[2], 20) })
		}
		time.Sleep(30 * time.Second) // SQLite waits for its lock
		if got := storage.names(); len(strings.Fields(got)) != 2+2 {
			t.Errorf("%s are read, want p1 and p2, and then two at once", got)
		}
		close(open)
		visitors.Wait()
		store.Wait()
		read := storage.names()
		for _, name := range []string{"p3", "p4", "p5", "p6"} {
			if strings.Count(read, name) != 1 {
				t.Errorf("%s are read, want %s once", read, name)
			}
		}
		if len(strings.Fields(read)) != 6 {
			t.Errorf("%s are read, but nobody has asked for the last ones", read)
		}
		for _, id := range ids[3:] {
			show(t, store, id, 20)
		}
	})
}

func TestTheNextPicturesAreMadeAlthoughTheVisitorIsGone(t *testing.T) {
	store, storage, ids := newList(t)
	show(t, store, ids[0], 20)
	ctx, leave := context.WithCancel(t.Context())
	storage.get = func(string) { leave() }
	_, _ = store.Rendition(ctx, ids[1], "width-20")
	store.Wait()
	for _, id := range ids[2:5] {
		show(t, store, id, 20)
	}
	if read := storage.names(); strings.Count(read, "p3") != 1 {
		t.Errorf("%s are read, want p3 once", read)
	}
}

func TestOneBadPictureHurtsNoOther(t *testing.T) {
	store, storage, ids := newList(t)
	storage.get = func(path string) {
		if strings.Contains(path, "/p5.") {
			panic("a decoder that cannot cope with p5")
		}
	}
	for i, id := range ids {
		if i != 4 {
			show(t, store, id, 20)
		} else if p, err := store.Rendition(t.Context(), id, "width-20"); err != nil || p.Width != 60 {
			t.Errorf("the picture itself is %+v, %v, want it in its original size", p, err)
		}
	}
	store.Wait()
	if read := storage.names(); strings.Count(read, "p5") != 2 {
		t.Errorf("%s are read, want p5 once ahead and once when the page asks for it", read)
	}
}
