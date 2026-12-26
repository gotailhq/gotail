package media

import (
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestAPNGThatIsTurnedStandsUpright(t *testing.T) {
	picture := image.NewRGBA(image.Rect(0, 0, 40, 20))
	picture.Set(0, 0, color.White)
	data, err := encodeImage(picture, "png", 0)
	if err != nil {
		t.Fatal(err)
	}
	exif := "eXIf" + "MM\x00\x2a\x00\x00\x00\x08" + "\x00\x01" + "\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00" + "\x00\x00\x00\x00"
	chunk := append(binary.BigEndian.AppendUint32(nil, uint32(len(exif)-4)), exif...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE([]byte(exif)))
	upright, _, err := decodeImage(slices.Insert(data, 33, chunk...))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := upright.At(19, 0).RGBA(); upright.Bounds().Max != image.Pt(20, 40) || r == 0 {
		t.Errorf("the picture is %v, and its first pixel is not in the corner on the right", upright.Bounds())
	}
}
