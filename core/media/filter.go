package media

import (
	"bytes"
	"fmt"
	"image"
	"strconv"
	"strings"

	"github.com/chai2010/webp"
	xdraw "golang.org/x/image/draw"
)

// Filter is one step of a rendition filter chain.
type Filter struct {
	Op      string // "fill", "width", "height", "max", "format", "quality"
	Width   int
	Height  int
	Format  string // "webp", "jpeg", "png" (the supported conversions)
	Quality int    // 0 = default quality
}

// DefaultQuality is used when a filter does not specify one.
const DefaultQuality = 85

// ParseFilter parses a rendition filter spec such as
// "width-800", "fill-300x200", "max-800x600", "format-webp", "quality-80".
// Multiple steps may be chained with "|".
func ParseFilter(spec string) ([]Filter, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, fmt.Errorf("media: empty filter spec")
	}
	var out []Filter
	for _, part := range strings.Split(spec, "|") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		op, arg, found := strings.Cut(part, "-")
		if !found {
			return nil, fmt.Errorf("media: invalid filter %q", part)
		}
		f := Filter{Op: op}
		switch op {
		case "width", "height":
			n, err := strconv.Atoi(arg)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("media: invalid %s size %q", op, arg)
			}
			if op == "width" {
				f.Width = n
			} else {
				f.Height = n
			}
		case "fill", "max":
			ws, hs, found := strings.Cut(arg, "x")
			if !found {
				return nil, fmt.Errorf("media: invalid %s size %q (want WxH)", op, arg)
			}
			w, err1 := strconv.Atoi(ws)
			h, err2 := strconv.Atoi(hs)
			if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
				return nil, fmt.Errorf("media: invalid %s size %q", op, arg)
			}
			f.Width, f.Height = w, h
		case "format":
			switch arg {
			case "webp", "jpeg", "png":
				f.Format = arg
			default:
				return nil, fmt.Errorf("media: unsupported format %q (webp, jpeg, png)", arg)
			}
		case "quality":
			n, err := strconv.Atoi(arg)
			if err != nil || n < 1 || n > 100 {
				return nil, fmt.Errorf("media: invalid quality %q", arg)
			}
			f.Quality = n
		default:
			return nil, fmt.Errorf("media: unknown filter op %q", op)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("media: empty filter spec")
	}
	return out, nil
}

// decodeImage decodes an image from bytes by MIME type.
func decodeImage(mimeType string, data []byte) (image.Image, error) {
	switch mimeType {
	case "image/jpeg":
		img, err := jpegDecode(data)
		if err != nil {
			return nil, err
		}
		return img, nil
	case "image/png":
		img, err := pngDecode(data)
		if err != nil {
			return nil, err
		}
		return img, nil
	case "image/gif":
		img, err := gifDecode(data)
		if err != nil {
			return nil, err
		}
		return img, nil
	case "image/webp":
		img, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("media: decoding webp: %w", err)
		}
		return img, nil
	default:
		return nil, fmt.Errorf("media: unsupported mime type %q", mimeType)
	}
}

// mimeToFormat maps a MIME type to its short encoder name.
func mimeToFormat(mime string) string {
	switch mime {
	case "image/jpeg":
		return "jpeg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return ""
	}
}

// encodeImage encodes an image in the requested format (default: source
// format). quality 0 uses DefaultQuality.
func encodeImage(img image.Image, srcFormat, wantFormat string, quality int) ([]byte, error) {
	if quality == 0 {
		quality = DefaultQuality
	}
	format := wantFormat
	if format == "" {
		format = mimeToFormat(srcFormat)
	}
	var buf bytes.Buffer
	switch format {
	case "webp":
		if err := webp.Encode(&buf, img, &webp.Options{Quality: float32(quality)}); err != nil {
			return nil, fmt.Errorf("media: encoding webp: %w", err)
		}
	case "jpeg":
		// jpeg has no alpha channel, so transparency would come out as whatever
		// the encoder leaves behind. Compositing onto white first is what makes
		// a transparent png converted to jpeg look like the png.
		if err := jpegEncode(&buf, flatten(img), quality); err != nil {
			return nil, fmt.Errorf("media: encoding jpeg: %w", err)
		}
	case "png":
		if err := pngEncode(&buf, img); err != nil {
			return nil, fmt.Errorf("media: encoding png: %w", err)
		}
	default:
		return nil, fmt.Errorf("media: unsupported output format %q", format)
	}
	return buf.Bytes(), nil
}

// applyFilters runs a filter chain over the decoded source image.
func applyFilters(src image.Image, filters []Filter, focalX, focalY *int) (image.Image, error) {
	img := src
	b := src.Bounds()
	for _, f := range filters {
		switch f.Op {
		case "width", "height":
			w, h := b.Dx(), b.Dy()
			var nw, nh int
			if f.Op == "width" {
				nw = f.Width
				nh = (h*nw + w/2) / w
			} else {
				nh = f.Height
				nw = (w*nh + h/2) / h
			}
			img = scale(img, nw, nh)
			b = img.Bounds()
		case "max":
			w, h := b.Dx(), b.Dy()
			if w <= f.Width && h <= f.Height {
				continue // already fits; never upscale
			}
			rw := float64(f.Width) / float64(w)
			rh := float64(f.Height) / float64(h)
			r := rw
			if rh < r {
				r = rh
			}
			img = scale(img, int(float64(w)*r), int(float64(h)*r))
			b = img.Bounds()
		case "fill":
			w, h := b.Dx(), b.Dy()
			// Scale to cover the target box ("fill" semantics).
			rw := float64(f.Width) / float64(w)
			rh := float64(f.Height) / float64(h)
			r := rw
			if rh > r {
				r = rh
			}
			sw, sh := int(float64(w)*r), int(float64(h)*r)
			if sw < f.Width || sh < f.Height {
				sw, sh = f.Width, f.Height
			}
			img = scale(img, sw, sh)
			b = img.Bounds()
			// Crop to exactly WxH centered on the focal point (or center).
			cx, cy := b.Dx()/2, b.Dy()/2
			if focalX != nil {
				cx = *focalX
			}
			if focalY != nil {
				cy = *focalY
			}
			x0 := cx - f.Width/2
			y0 := cy - f.Height/2
			if x0 < b.Min.X {
				x0 = b.Min.X
			}
			if y0 < b.Min.Y {
				y0 = b.Min.Y
			}
			cropped := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
			srcRect := image.Rect(x0, y0, x0+f.Width, y0+f.Height)
			xdraw.Draw(cropped, cropped.Bounds(), img, srcRect.Min, xdraw.Src)
			img = cropped
			b = img.Bounds()
		case "format", "quality":
			// Handled at encode time.
		default:
			return nil, fmt.Errorf("media: unknown filter op %q", f.Op)
		}
	}
	return img, nil
}

// scale resizes img to exactly w×h using Catmull-Rom interpolation.
func scale(src image.Image, w, h int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}
