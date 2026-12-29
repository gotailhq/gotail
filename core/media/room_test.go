package media

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Otherwise the first visitors after a new design take all the memory of a small server.
func TestFewCopiesAreMadeAtOnce(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	for name, tc := range map[string]struct{ width, height, want int }{
		"as many as there are processors": {60, 60, 4},
		"two photos of a phone":           {4032, 3024, 2},
		"one of a good camera":            {8000, 6000, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			s, atWork, most := NewStore(nil, nil), 0, 0
			var mu sync.Mutex
			count := func(n int) {
				mu.Lock()
				defer mu.Unlock()
				atWork += n
				most = max(most, atWork)
			}
			for range 9 {
				go func() {
					leave, err := s.room(t.Context(), tc.width, tc.height)
					if err != nil {
						t.Error(err)
						return
					}
					count(1)
					time.Sleep(time.Second)
					count(-1)
					leave()
				}()
			}
			time.Sleep(time.Minute)
			if most != tc.want || atWork != 0 {
				t.Errorf("%s: %d at once, want %d, and %d are left", name, most, tc.want, atWork)
			}
		})
	}
}

// After a new design there may be a queue of some minutes, although the storage answers at once.
func TestAPictureWaitsForItsTurnAsLongAsItTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, "quay.png"), pngOf(t, 60, 60), 0o600); err != nil {
			t.Fatal(err)
		}
		s := NewStore(nil, NewLocalBackend(folder))
		for range cap(s.originals) {
			s.originals <- struct{}{}
			time.AfterFunc(5*time.Minute, func() { <-s.originals })
		}
		copies, err := s.newCopies(t.Context(), &Image{File: "quay.png", Width: 60, Height: 60}, []string{"width-20"}, make([]*StoredRendition, 1))
		if err != nil || len(copies) != 1 || copies[0] == nil {
			t.Errorf("%v, %v", copies, err)
		}
	})
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
