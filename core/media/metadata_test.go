package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"gotail.org/internal/testutil"
)

// profileFor is an ICC profile, as far as anything here looks into it: 150 KB of noise, which
// takes several parts in a JPEG.
func profileFor(space, description string) []byte {
	profile := make([]byte, 150_000)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range profile {
		profile[i] = byte(r.Uint32())
	}
	copy(profile[16:], space)
	copy(profile[200:], description)
	return profile
}

func TestACopyHasTheColoursOfItsOriginal(t *testing.T) {
	db := testutil.NewTestDB(t, &Image{}, &StoredRendition{}, &FormerFile{})
	s := NewStore(db, NewLocalBackend(t.TempDir()))
	picture := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for i := range picture.Pix {
		picture.Pix[i] = 200
	}
	formats := []string{"jpeg", "png", "webp"}
	for description, profile := range map[string][]byte{
		"a phone":     profileFor("RGB ", "Display P3"),
		"the web":     profileFor("RGB ", "sRGB IEC61966-2.1"),
		"a print":     profileFor("CMYK", "Coated FOGRA39"),
		"no profile":  nil,
		"a short one": []byte("RGB "),
	} {
		var want []byte
		if description == "a phone" {
			want = profile
		}
		for _, from := range formats {
			original, err := encodeImage(picture, from, 90, profile)
			if err != nil {
				t.Fatal(err)
			}
			img, err := s.UploadImage(t.Context(), Image{Title: from}, bytes.NewReader(original))
			if err != nil {
				t.Fatalf("%s from %s: %v", from, description, err)
			}
			for _, to := range formats {
				rd, err := s.MakeRendition(t.Context(), img.ID, "width-20|format-"+to)
				if err != nil {
					t.Fatal(err)
				}
				stored, err := s.readFile(t.Context(), rd.File)
				if err != nil {
					t.Fatal(err)
				}
				if got := colorProfile(stored, to); !bytes.Equal(got, want) {
					t.Errorf("the %s of a %s from %s has a profile of %d bytes, want %d", to, from, description, len(got), len(want))
				}
				if _, err := decodeImage(stored); err != nil {
					t.Errorf("the %s of a %s from %s: %v", to, from, description, err)
				}
			}
		}
	}
}

func TestAPNGThatIsTurnedStandsUpright(t *testing.T) {
	picture := image.NewRGBA(image.Rect(0, 0, 40, 20))
	picture.Set(0, 0, color.White)
	data, err := encodeImage(picture, "png", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	exif := "eXIf" + "MM\x00\x2a\x00\x00\x00\x08" + "\x00\x01" + "\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00" + "\x00\x00\x00\x00"
	chunk := append(binary.BigEndian.AppendUint32(nil, uint32(len(exif)-4)), exif...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE([]byte(exif)))
	photo, err := decodeImage(slices.Insert(data, 33, chunk...))
	if err != nil {
		t.Fatal(err)
	}
	upright, err := applyFilters(photo, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := upright.At(19, 0).RGBA(); upright.Bounds().Max != image.Pt(20, 40) || r == 0 {
		t.Errorf("the picture is %v, and its first pixel is not in the corner on the right", upright.Bounds())
	}
}

func TestDamagedMetadataIsIgnored(t *testing.T) {
	picture, profile := image.NewRGBA(image.Rect(0, 0, 4, 4)), profileFor("RGB ", "Display P3")[:300]
	for _, format := range []string{"jpeg", "png", "webp"} {
		whole, err := encodeImage(picture, format, 90, profile)
		if err != nil {
			t.Fatal(err)
		}
		start := map[string]int{"png": 8, "webp": 12}[format]
		for i := start; i < len(whole); i++ {
			// Any answer will do, as long as it is one.
			colorProfile(whole[:i], format)
			for _, b := range []byte{0x00, 0x7F, 0xFF} {
				damaged := bytes.Clone(whole)
				damaged[i] = b
				colorProfile(damaged, format)
			}
		}
	}
	if colorProfile([]byte(strings.Repeat("\xff", 40)), "gif") != nil {
		t.Error("a GIF has no profile")
	}
}

func TestAProfileTooLargeForAJPEGIsLeftOut(t *testing.T) {
	const most = 0xFFFF - 16
	encoded := []byte{0xFF, 0xD8, 0xFF, 0xD9}
	// 256 parts would wrap the one-byte part count to zero.
	if got := withProfile(encoded, "jpeg", make([]byte, 256*most)); !bytes.Equal(got, encoded) {
		t.Errorf("a profile of 256 parts was written into the JPEG: %d bytes", len(got))
	}
	// The largest profile that fits still goes in.
	if got := withProfile(encoded, "jpeg", make([]byte, 255*most)); len(got) <= len(encoded) {
		t.Error("a profile of 255 parts was left out")
	}
}
