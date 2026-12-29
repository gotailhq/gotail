package media

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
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

// frame is a picture on its way through the filters: its size, and where the focal point is.
type frame struct{ w, h, focusX, focusY float64 }

// frameOf is a picture before the first filter. Without a focal point the middle takes its place.
func frameOf(w, h int, focalX, focalY *int) frame {
	fr := frame{w: float64(w), h: float64(h), focusX: float64(w) / 2, focusY: float64(h) / 2}
	if focalX != nil {
		fr.focusX = float64(*focalX)
	}
	if focalY != nil {
		fr.focusY = float64(*focalY)
	}
	return fr
}

// part is what a filter keeps of a frame, from the point x, y on.
type part struct{ x, y, w, h float64 }

// through returns what f makes of fr, and out of which part.
func (fr frame) through(f Filter) (to frame, kept part, err error) {
	kept = part{w: fr.w, h: fr.h}
	w, h := float64(f.Width), float64(f.Height)
	switch f.Op {
	case "width":
		h = fr.h * w / fr.w
	case "height":
		w = fr.w * h / fr.h
	case "max":
		r := min(w/fr.w, h/fr.h, 1) // never upscale
		w, h = fr.w*r, fr.h*r
	case "fill":
		r := max(w/fr.w, h/fr.h)
		kept.w = min(fr.w, max(1, math.Round(w/r)))
		kept.h = min(fr.h, max(1, math.Round(h/r)))
		kept.x = min(max(math.Round(fr.focusX-kept.w/2), 0), fr.w-kept.w)
		kept.y = min(max(math.Round(fr.focusY-kept.h/2), 0), fr.h-kept.h)
	case "format", "quality": // for encodeImage
		return fr, kept, nil
	default:
		return fr, kept, fmt.Errorf("media: unknown filter op %q", f.Op)
	}
	to.w, to.h = max(1, math.Round(w)), max(1, math.Round(h))
	to.focusX, to.focusY = (fr.focusX-kept.x)*to.w/kept.w, (fr.focusY-kept.y)*to.h/kept.h
	return to, kept, nil
}

// maxWebPSide is the longest side that a WebP can have.
const maxWebPSide = 16383

// within is fr in the same proportions, with no side longer than side.
func (fr frame) within(side float64) frame {
	r := min(side/max(fr.w, fr.h), 1)
	return frame{max(1, math.Round(fr.w*r)), max(1, math.Round(fr.h*r)), fr.focusX * r, fr.focusY * r}
}

// position is where the focal point is, in the words of CSS.
func (fr frame) position() string {
	if fr.w <= 0 || fr.h <= 0 {
		return "50% 50%"
	}
	percent := func(at, size float64) float64 { return math.Round(100 * min(max(at/size, 0), 1)) }
	return fmt.Sprintf("%v%% %v%%", percent(fr.focusX, fr.w), percent(fr.focusY, fr.h))
}

// applyFilters runs the steps that change the size, and returns an upright picture. The focal point is in pixels
// of the original.
func applyFilters(o *original, filters []Filter, focalX, focalY *int) (image.Image, error) {
	img, orientation, fr := o.picture, o.orientation, frameOf(o.w, o.h, focalX, focalY)
	isWebP := o.copyFormat(filters) == "webp"
	for _, f := range filters {
		to, kept, err := fr.through(f)
		if err != nil {
			return nil, err
		}
		if isWebP {
			to = to.within(maxWebPSide) // or there would be no copy at all
		}
		if to == fr {
			continue
		}
		if to.w*to.h > MaxImagePixels {
			return nil, fmt.Errorf("media: a copy of %.0fx%.0f would have more than %d million pixels", to.w, to.h, MaxImagePixels/1_000_000)
		}
		w, h := int(to.w), int(to.h)
		if onItsSide(orientation) {
			w, h = h, w
		}
		// A small picture is turned faster than a large one.
		img = turn(scale(img, kept.beforeTurn(orientation, fr.w, fr.h), w, h), orientation)
		fr, orientation = to, 1
	}
	return turn(img, orientation), nil
}
