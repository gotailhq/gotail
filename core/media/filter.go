package media

import (
	"bytes"
	"fmt"
	"image"
	"math"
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

// applyFilters runs the resize steps. The focal point is in pixels of src, and is the centre
// when it is nil.
func applyFilters(src image.Image, filters []Filter, focalX, focalY *int) (image.Image, error) {
	img := src
	w, h := float64(src.Bounds().Dx()), float64(src.Bounds().Dy())
	fx, fy := w/2, h/2
	if focalX != nil {
		fx = float64(*focalX)
	}
	if focalY != nil {
		fy = float64(*focalY)
	}
	// resize makes the part of img that starts at x, y and is cw by ch into an nw by nh image.
	resize := func(x, y, cw, ch, nw, nh float64) {
		nw, nh = max(1, math.Round(nw)), max(1, math.Round(nh))
		part := image.Rect(int(x), int(y), int(x+cw), int(y+ch)).Add(img.Bounds().Min)
		dst := image.NewRGBA(image.Rect(0, 0, int(nw), int(nh)))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, part, xdraw.Src, nil)
		img, fx, fy, w, h = dst, (fx-x)*nw/cw, (fy-y)*nh/ch, nw, nh
	}
	for _, f := range filters {
		fw, fh := float64(f.Width), float64(f.Height)
		switch f.Op {
		case "width":
			resize(0, 0, w, h, fw, h*fw/w)
		case "height":
			resize(0, 0, w, h, w*fh/h, fh)
		case "max":
			if r := min(fw/w, fh/h); r < 1 { // never upscale
				resize(0, 0, w, h, w*r, h*r)
			}
		case "fill":
			r := max(fw/w, fh/h)
			cw := min(w, max(1, math.Round(fw/r)))
			ch := min(h, max(1, math.Round(fh/r)))
			x := min(max(math.Round(fx-cw/2), 0), w-cw)
			y := min(max(math.Round(fy-ch/2), 0), h-ch)
			resize(x, y, cw, ch, fw, fh)
		case "format", "quality":
			// Handled at encode time.
		default:
			return nil, fmt.Errorf("media: unknown filter op %q", f.Op)
		}
	}
	return img, nil
}
