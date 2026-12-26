package media

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// chromaSteps is how many pixels share a colour in a JPEG, across and down.
var chromaSteps = map[image.YCbCrSubsampleRatio][2]float64{
	image.YCbCrSubsampleRatio444: {1, 1}, image.YCbCrSubsampleRatio440: {1, 2},
	image.YCbCrSubsampleRatio422: {2, 1}, image.YCbCrSubsampleRatio420: {2, 2},
	image.YCbCrSubsampleRatio411: {4, 1}, image.YCbCrSubsampleRatio410: {4, 2},
}

// scale draws a part of img in the size w x h. It scales the planes of a JPEG as they are, and only what is left of
// them becomes RGB: there is half as much to do as in RGB.
func scale(img image.Image, kept part, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	switch img := img.(type) {
	case *image.YCbCr:
		step := chromaSteps[img.SubsampleRatio]
		chroma := part{kept.x / step[0], kept.y / step[1], kept.w / step[0], kept.h / step[1]}
		resample(out.Pix, w, h, 1, kept, func(y int) []uint8 { return img.Y[y*img.YStride:] })
		resample(out.Pix[1:], w, h, 1, chroma, func(y int) []uint8 { return img.Cb[y*img.CStride:] })
		resample(out.Pix[2:], w, h, 1, chroma, func(y int) []uint8 { return img.Cr[y*img.CStride:] })
		for i := 0; i < len(out.Pix); i += 4 {
			p := out.Pix[i:][:4]
			p[0], p[1], p[2] = color.YCbCrToRGB(p[0], p[1], p[2])
			p[3] = 255
		}
	case *image.Gray:
		resample(out.Pix, w, h, 1, kept, func(y int) []uint8 { return img.Pix[y*img.Stride:] })
		for i := 0; i < len(out.Pix); i += 4 {
			p := out.Pix[i:][:4]
			p[1], p[2], p[3] = p[0], p[0], 255
		}
	default:
		row := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), 1))
		resample(out.Pix, w, h, 4, kept, func(y int) []uint8 {
			draw.Draw(row, row.Rect, img, image.Pt(0, y), draw.Src)
			return row.Pix
		})
		for i := 0; i < len(out.Pix); i += 4 { // no colour is stronger than its alpha, see image.RGBA
			p := out.Pix[i:][:4]
			p[0], p[1], p[2] = min(p[0], p[3]), min(p[1], p[3]), min(p[2], p[3])
		}
	}
	return out
}

// resample scales some channels of a picture that lie next to each other, 1 or 4 of them, into the RGBA pixels of
// out. row returns a row of the original. No more rows are kept at a time than one row of the result is made of.
func resample(out []uint8, w, h, channels int, kept part, row func(y int) []uint8) {
	columns, rows := mixes(kept.x, kept.w, w), mixes(kept.y, kept.h, h)
	tall := 0
	for _, r := range rows {
		tall = max(tall, len(r.weights))
	}
	width := w * channels
	narrow := make([]int32, tall*width) // row y of the original is at y%tall, as wide as the result
	sums := make([]int32, width)
	next := 0
	for y, r := range rows {
		for next = max(next, r.first); next < r.first+len(r.weights); next++ {
			from, to := row(next), narrow[next%tall*width:][:width]
			if channels == 1 {
				for x, c := range columns {
					sum := int32(0)
					for i, v := range from[c.first:][:len(c.weights)] {
						sum += int32(v) * c.weights[i]
					}
					to[x] = sum >> 10
				}
				continue
			}
			for x, c := range columns {
				var r, g, b, a int32
				pixels := from[c.first*4:][:len(c.weights)*4]
				for i, weight := range c.weights {
					p := pixels[i*4:][:4]
					r += int32(p[0]) * weight
					g += int32(p[1]) * weight
					b += int32(p[2]) * weight
					a += int32(p[3]) * weight
				}
				p := to[x*4:][:4]
				p[0], p[1], p[2], p[3] = r>>10, g>>10, b>>10, a>>10
			}
		}
		clear(sums)
		for i, weight := range r.weights {
			for x, v := range narrow[(r.first+i)%tall*width:][:width] {
				sums[x] += v * weight
			}
		}
		line, step := out[y*w*4:], 4/channels
		for x, sum := range sums {
			line[x*step] = uint8(min(max((sum+1<<21)>>22, 0), 255))
		}
	}
}

// mix is what a pixel of the result is made of, in one direction: pixels of the original from the first on. The
// weights are parts of 1<<16, and together they are that much.
type mix struct {
	first   int
	weights []int32
}

// mixes scales size pixels behind from to n, with the kernel of Catmull and Rom.
func mixes(from, size float64, n int) []mix {
	out := make([]mix, n)
	scale := size / float64(n)
	wide := max(scale, 1) // to make a picture smaller, every pixel has to count
	for at := range out {
		center := from + (float64(at)+0.5)*scale - 0.5
		first := max(math.Ceil(center-2*wide), math.Floor(from))
		last := min(math.Floor(center+2*wide), math.Ceil(from+size)-1)
		weights, total := make([]float64, int(last-first)+1), 0.0
		for i := range weights {
			t := math.Abs(first+float64(i)-center) / wide
			if t < 1 {
				weights[i] = (1.5*t-2.5)*t*t + 1
			} else {
				weights[i] = ((-0.5*t+2.5)*t-4)*t + 2
			}
			total += weights[i]
		}
		m := mix{int(first), make([]int32, len(weights))}
		left := int32(1 << 16)
		for i, weight := range weights {
			m.weights[i] = int32(math.Round(weight / total * (1 << 16)))
			left -= m.weights[i]
		}
		m.weights[len(weights)/2] += left
		out[at] = m
	}
	return out
}
