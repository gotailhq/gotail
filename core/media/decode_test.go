package media_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/deepteams/webp"
	"github.com/deepteams/webp/animation"

	"gotail.org/core/media"
	"gotail.org/internal/refusal"
)

// turnedJPEG is a 40x20 JPEG, red in its stored top left quarter, that asks to be shown in
// the given EXIF orientation.
func turnedJPEG(t *testing.T, order binary.AppendByteOrder, orientation uint16) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{B: 255, A: 255}
			if x < 20 && y < 10 {
				c = color.RGBA{R: 255, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("MM\x00\x2a")
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		tiff = []byte("II\x2a\x00")
	}
	tiff = order.AppendUint32(tiff, 8) // where the entries start
	tiff = order.AppendUint16(tiff, 1) // how many there are
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	exif := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, buf.Bytes()[:2]...)
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(exif)+2))
	out = append(out, exif...)
	return append(out, buf.Bytes()[2:]...)
}

func TestRenditionsOfATurnedPhotoStandUpright(t *testing.T) {
	store, storage := newURLStore(t)
	ctx := context.Background()
	for o, want := range map[uint16]struct {
		turned   bool
		redRight bool
		redDown  bool
	}{
		1: {false, false, false}, 2: {false, true, false}, 3: {false, true, true}, 4: {false, false, true},
		5: {true, false, false}, 6: {true, true, false}, 7: {true, true, true}, 8: {true, false, true},
	} {
		var order binary.AppendByteOrder = binary.BigEndian
		if o%2 == 0 {
			order = binary.LittleEndian
		}
		img, err := store.UploadImage(ctx, media.Image{Title: "photo"}, bytes.NewReader(turnedJPEG(t, order, o)))
		if err != nil {
			t.Fatal(err)
		}
		w, h := 40, 20
		if want.turned {
			w, h = h, w
		}
		if img.Width != w || img.Height != h {
			t.Errorf("orientation %d: recorded as %dx%d, want %dx%d", o, img.Width, img.Height, w, h)
		}
		rd, err := store.MakeRendition(ctx, img.ID, "max-40x40|format-jpeg|quality-95")
		if err != nil {
			t.Fatal(err)
		}
		out, err := jpeg.Decode(strings.NewReader(readStored(t, storage, rd.File)))
		if err != nil {
			t.Fatal(err)
		}
		x, y := w/4, h/4
		if want.redRight {
			x = w * 3 / 4
		}
		if want.redDown {
			y = h * 3 / 4
		}
		if r, _, b, _ := out.At(x, y).RGBA(); out.Bounds().Dx() != w || r>>8 < 200 || b>>8 > 60 {
			t.Errorf("orientation %d: the rendition is %v and (%d,%d) is not red", o, out.Bounds(), x, y)
		}
	}
}

// A GIF may describe a canvas of no pixels. Decoding it gives an empty image, and scaling
// that used to panic while making the thumbnail. It must be refused as an image like any
// other damaged one.
func TestAnImageWithNoPixelsIsRefused(t *testing.T) {
	// GIF89a, a 0x0 screen and frame, an empty LZW stream and the trailer.
	const zeroGIF = "47494638396100000000800000000000ffffff2c00000000000000000002012c003b"
	data, err := hex.DecodeString(zeroGIF)
	if err != nil {
		t.Fatal(err)
	}
	store, storage := newProbeStore(t)
	_, err = store.UploadImage(context.Background(), media.Image{Title: "empty", OriginalFilename: "empty.gif"}, bytes.NewReader(data))
	if err == nil || !strings.Contains(err.Error(), "no width or height") {
		t.Fatalf("UploadImage of a 0x0 GIF: %v, want a refusal", err)
	}
	if paths := storage.paths; len(paths) != 0 {
		// No file may be written until the whole image has been read and checked.
		t.Errorf("stored paths = %v, want none", paths)
	}
	// A document with the same bytes is not an image, and may be stored as a document.
	if _, err := store.UploadDocument(context.Background(), media.Document{Title: "empty", DownloadFilename: "empty.gif"}, bytes.NewReader(data)); err != nil {
		t.Errorf("UploadDocument of the 0x0 GIF: %v", err)
	}
}

// restartedJPEG is progressive and has restart markers, and its colours have half as many pixels. Browsers show it, but Go looks for the
// markers in the wrong places.
const restartedJPEG = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDACgcHiMeGSgjISMtKygwPGRBPDc3PHtYXUlkkYCZlo+AjIqgtObDoKrarYqMyP/L2u71////m8H////6/+b9//j/2wBDASstLTw1PHZBQXb4" +
	"pYyl+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj4+Pj/wgARCAAYABgDASIAAhEBAxEB/8QAFwABAQEBAAAAAAAAAAAAAAAAAAECA//EABcBAAMB" +
	"AAAAAAAAAAAAAAAAAAACAwT/3QAEAAL/2gAMAwEAAhADEAAAAeOldqM9/wD/0MiWkA//xAAXEAEAAwAAAAAAAAAAAAAAAAAQAAER/90ABAAD/9oACAEBAAEFApR//9DH/9F//8QAFhEB" +
	"AQEAAAAAAAAAAAAAAAAAAQIQ/90ABAAC/9oACAEDAQE/AYhHP//Qz//EABYRAQEBAAAAAAAAAAAAAAAAAAIQAf/aAAgBAgEBPwFs6Z//0J//xAAUEAEAAAAAAAAAAAAAAAAAAAAQ/90A" +
	"BAAD/9oACAEBAAY/An//0H//0X//xAAYEAACAwAAAAAAAAAAAAAAAAABEAARcf/aAAgBAQABPyFv/9DUApf/0X//3QAEAAL/2gAMAwEAAgADAAAAEHPP/9Dzz//EABURAQEAAAAAAAAA" +
	"AAAAAAAAAAEQ/9oACAEDAQE/EAqk/9Cf/8QAFREBAQAAAAAAAAAAAAAAAAAAARD/2gAIAQIBAT8QcAz/0J//xAAZEAACAwEAAAAAAAAAAAAAAAAQEQAhQfD/3QAEAAP/2gAIAQEAAT8Q" +
	"mx//0OlL1tj/0T//2Q=="

func TestAJPEGThatGoCannotReadSaysWhatToDo(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(restartedJPEG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err == nil {
		t.Skip("this version of Go can read it")
	}
	store, _ := newURLStore(t)
	usual := turnedJPEG(t, binary.LittleEndian, 1)
	for want, data := range map[string][]byte{
		"The file is fine, but GoTail cannot read this kind of JPEG. Save it again as a normal JPEG with an image editor, and upload that one.": data,
		"The image is damaged and cannot be read.": usual[:len(usual)-9],
	} {
		var refused *refusal.Error
		if _, err := store.UploadImage(t.Context(), media.Image{Title: "photo"}, bytes.NewReader(data)); !errors.As(err, &refused) || refused.Error() != want {
			t.Errorf("the answer is %v, want %s", err, want)
		}
	}
}

// A very thin or long image used to pass the pixel limit and make the scaler build
// weights for every one of its millions of pixels at once.
func TestAnImageWithAnOverlongSideIsRefused(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, media.MaxImageDimension+1))); err != nil {
		t.Fatal(err)
	}
	store, storage := newProbeStore(t)
	_, err := store.UploadImage(context.Background(), media.Image{Title: "strip", OriginalFilename: "strip.png"}, bytes.NewReader(buf.Bytes()))
	if err == nil || !strings.Contains(err.Error(), "each side") {
		t.Fatalf("UploadImage of a 1x%d PNG: %v, want a refusal", media.MaxImageDimension+1, err)
	}
	// It is still an image, and no document.
	if _, err := store.UploadDocument(context.Background(), media.Document{Title: "strip", DownloadFilename: "strip.png"}, &buf); err == nil || !strings.Contains(err.Error(), "is an image") {
		t.Errorf("UploadDocument of a 1x%d PNG: %v, want a refusal", media.MaxImageDimension+1, err)
	}
	if len(storage.paths) != 0 {
		t.Errorf("stored paths = %v, want none", storage.paths)
	}
}

func TestDamagedExifIsIgnored(t *testing.T) {
	store, _ := newURLStore(t)
	whole := turnedJPEG(t, binary.LittleEndian, 6)
	for i := 2; i < 40; i++ {
		for _, b := range []byte{0x00, 0x7F, 0xFF} {
			data := bytes.Clone(whole)
			data[i] = b
			// Either answer will do, as long as it is an answer.
			_, _ = store.UploadImage(context.Background(), media.Image{Title: "damaged"}, bytes.NewReader(data))
		}
	}
}

func TestAnAnimationIsAsLargeAsItsCanvas(t *testing.T) {
	first := image.NewPaletted(image.Rect(30, 10, 50, 20), color.Palette{color.White, color.RGBA{R: 255, A: 255}})
	for i := range first.Pix {
		first.Pix[i] = 1
	}
	var asGIF, frame, asWebP bytes.Buffer
	options, moving := webp.DefaultOptions(), animation.NewEncoder(&asWebP, 60, 40, nil)
	options.Lossless = true
	if err := errors.Join(
		gif.EncodeAll(&asGIF, &gif.GIF{Image: []*image.Paletted{first}, Delay: []int{0}, Config: image.Config{Width: 60, Height: 40}}),
		webp.Encode(&frame, first, options),
		moving.AddRawFrame(frame.Bytes()[20:], time.Second, 30, 10, animation.BlendNone, animation.DisposeNone), // behind the head of the file
		moving.Close(),
	); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]*bytes.Buffer{"a GIF": &asGIF, "a WebP": &asWebP} {
		store, storage := newURLStore(t)
		img, err := store.UploadImage(t.Context(), media.Image{Title: "moving"}, file)
		if err != nil {
			t.Fatal(name, err)
		}
		rd, err := store.MakeRendition(t.Context(), img.ID, "format-png")
		if err != nil {
			t.Fatal(name, err)
		}
		if img.Width != 60 || img.Height != 40 || rd.Width != 60 || rd.Height != 40 {
			t.Fatalf("%s is %dx%d, its copy %dx%d", name, img.Width, img.Height, rd.Width, rd.Height)
		}
		out, err := png.Decode(strings.NewReader(readStored(t, storage, rd.File)))
		if err != nil {
			t.Fatal(name, err)
		}
		_, _, _, outside := out.At(5, 5).RGBA()
		if red, _, _, inside := out.At(40, 15).RGBA(); outside != 0 || inside == 0 || red == 0 {
			t.Errorf("the first frame of %s is not where it belongs", name)
		}
	}
}

// A small file can claim to be a picture of any size, and decoding makes room for all of it.
func TestAnImageWithTooManyPixelsIsRefused(t *testing.T) {
	store, _ := newURLStore(t)
	data := bytes.Clone(rampPNG(t, 8, 8))
	binary.BigEndian.PutUint32(data[16:], 12000)
	binary.BigEndian.PutUint32(data[20:], 12000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	_, err := store.UploadImage(context.Background(), media.Image{Title: "bomb"}, bytes.NewReader(data))
	if err == nil || !strings.Contains(err.Error(), "12000x12000") {
		t.Errorf("error = %v, want one that names the size", err)
	}
}

func TestACopyWithTooManyPixelsIsNotMade(t *testing.T) {
	store, _ := newURLStore(t)
	line, err := store.UploadImage(t.Context(), media.Image{Title: "line"}, bytes.NewReader(rampPNG(t, 1, 4000)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MakeRendition(t.Context(), line.ID, "width-800"); err == nil || !strings.Contains(err.Error(), "800x3200000") {
		t.Errorf("error = %v, want one that names the size", err)
	}
}

func TestAWebPIsAsLongAsItCanBe(t *testing.T) {
	store, _ := newProbeStore(t)
	img, err := store.UploadImage(t.Context(), media.Image{Title: "strip"}, bytes.NewReader(makeJPEG(t, 10, 10_000)))
	if err != nil {
		t.Fatal(err)
	}
	for filter, want := range map[string]string{
		"width-20|format-webp": "16x16383", "fill-40x20000|format-webp": "33x16383", "width-5|format-webp": "5x5000", "width-20": "20x20000",
	} {
		made, err := store.MakeRendition(t.Context(), img.ID, filter)
		if err != nil {
			t.Errorf("%s: %v", filter, err)
		} else if got := fmt.Sprintf("%dx%d", made.Width, made.Height); got != want {
			t.Errorf("%s is %s, want %s", filter, got, want)
		}
	}
}

func TestALowerUploadLimitDoesNotTouchStoredImages(t *testing.T) {
	store, _ := newURLStore(t)
	ctx := context.Background()
	img, err := store.UploadImage(ctx, media.Image{Title: "one"}, bytes.NewReader(makeJPEG(t, 100, 100)))
	if err != nil {
		t.Fatal(err)
	}
	store.SetMaxUploadSize(10)
	if _, err := store.MakeRendition(ctx, img.ID, "width-50"); err != nil {
		t.Errorf("rendition of an image stored earlier: %v", err)
	}
}
