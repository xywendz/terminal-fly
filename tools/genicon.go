//go:build ignore

// 生成应用图标：深色圆角方块 + 青色终端提示符。
// 用法：go run tools/genicon.go <输出路径>
package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const size = 256
const ss = 4 // 超采样倍数，用于抗锯齿

func main() {
	out := "icon.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}

	w := size * ss
	img := image.NewRGBA(image.Rect(0, 0, w, w))

	bg := color.RGBA{16, 21, 27, 255}
	accent := color.RGBA{45, 212, 191, 255}
	glow := color.RGBA{20, 34, 38, 255}

	radius := float64(56 * ss)
	for y := 0; y < w; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if !insideRounded(fx, fy, 0, 0, float64(w), float64(w), radius) {
				img.Set(x, y, color.RGBA{0, 0, 0, 0})
				continue
			}
			c := bg
			// 左上角轻微渐变，避免纯色显得死板。
			t := (fx + fy) / float64(2*w)
			c = blend(glow, bg, t)
			img.Set(x, y, c)
		}
	}

	// 提示符 ">"：两段粗线
	stroke := float64(13 * ss)
	drawSegment(img, 78*ss, 84*ss, 122*ss, 128*ss, stroke, accent)
	drawSegment(img, 122*ss, 128*ss, 78*ss, 172*ss, stroke, accent)
	// 下划线 "_"
	drawSegment(img, 138*ss, 168*ss, 182*ss, 168*ss, stroke, accent)

	// 下采样
	final := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a uint32
			for dy := 0; dy < ss; dy++ {
				for dx := 0; dx < ss; dx++ {
					cr, cg, cb, ca := img.At(x*ss+dx, y*ss+dy).RGBA()
					r += cr * ca / 0xffff
					g += cg * ca / 0xffff
					b += cb * ca / 0xffff
					a += ca
				}
			}
			n := uint32(ss * ss)
			if a == 0 {
				final.Set(x, y, color.RGBA{0, 0, 0, 0})
				continue
			}
			final.Set(x, y, color.RGBA{
				uint8(r / (a / 0x101)),
				uint8(g / (a / 0x101)),
				uint8(b / (a / 0x101)),
				uint8(a / n / 0x101),
			})
		}
	}

	f, err := os.Create(out)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := png.Encode(f, final); err != nil {
		panic(err)
	}
}

func insideRounded(x, y, left, top, right, bottom, r float64) bool {
	if x < left || x > right || y < top || y > bottom {
		return false
	}
	cx := math.Min(math.Max(x, left+r), right-r)
	cy := math.Min(math.Max(y, top+r), bottom-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func blend(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		uint8(float64(a.R)*(1-t) + float64(b.R)*t),
		uint8(float64(a.G)*(1-t) + float64(b.G)*t),
		uint8(float64(a.B)*(1-t) + float64(b.B)*t),
		255,
	}
}

// drawSegment 画一条带圆头的粗线段。
func drawSegment(img *image.RGBA, x1, y1, x2, y2, width float64, c color.RGBA) {
	half := width / 2
	minX := int(math.Min(x1, x2) - half - 2)
	maxX := int(math.Max(x1, x2) + half + 2)
	minY := int(math.Min(y1, y2) - half - 2)
	maxY := int(math.Max(y1, y2) + half + 2)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := distToSegment(float64(x)+0.5, float64(y)+0.5, x1, y1, x2, y2)
			if d <= half {
				img.Set(x, y, c)
			}
		}
	}
}

func distToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := ((px-x1)*dx + (py-y1)*dy) / l2
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}
