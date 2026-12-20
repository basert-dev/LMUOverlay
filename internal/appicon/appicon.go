// Package appicon draws the app icon: a white gauge (dial and needle) on a
// red rounded square. It is drawn in code at any size, so the tray icon is
// sharp at any display scaling and the exe icon (cmd/mkicon) has every size
// Explorer asks for.
package appicon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Shapes are in a 64×64 design space.

var (
	iconRed   = color.NRGBA{0xD7, 0x19, 0x2D, 0xFF}
	iconWhite = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
)

const (
	dialR    = 19.0 // dial radius
	dialCX   = 32.0
	dialEndY = 42.0 // the dial's open ends sit on this line
	stroke   = 3.0  // half the line width
)

// dialCY puts the centre so the ends are at x 14 and 50 on y 42.
var dialCY = dialEndY - math.Sqrt(dialR*dialR-18*18)

// PNG draws the icon at size×size pixels as a PNG.
func PNG(size int) []byte {
	var buf bytes.Buffer
	png.Encode(&buf, Draw(size))
	return buf.Bytes()
}

// Draw draws the icon at size×size pixels.
func Draw(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4 // 4×4 samples per pixel for smooth edges
	scale := 64 / float64(size)
	for py := range size {
		for px := range size {
			var bg, fg int
			for sy := range ss {
				for sx := range ss {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					if roundedRect(x, y, 2, 2, 62, 62, 14) > 0 {
						continue
					}
					bg++
					if gauge(x, y) <= 0 {
						fg++
					}
				}
			}
			if bg == 0 {
				continue
			}
			// White over red, with the square's edge as alpha.
			t := float64(fg) / float64(bg)
			mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-t) + float64(b)*t)) }
			img.SetNRGBA(px, py, color.NRGBA{
				R: mix(iconRed.R, iconWhite.R), G: mix(iconRed.G, iconWhite.G), B: mix(iconRed.B, iconWhite.B),
				A: uint8(math.Round(255 * float64(bg) / (ss * ss))),
			})
		}
	}
	return img
}

// gauge is the signed distance to the white shapes: negative inside.
func gauge(x, y float64) float64 {
	d := dial(x, y) - stroke
	d = min(d, segment(x, y, 32, 37, 44, 22)-stroke) // needle
	d = min(d, math.Hypot(x-32, y-38)-5)             // hub
	return d
}

// dial is the distance to the dial's arc: a circle open at the bottom
// between its two ends (round caps come from the stroke).
func dial(x, y float64) float64 {
	dx, dy := x-dialCX, y-dialCY
	l := math.Hypot(dx, dy)
	gap := (dialEndY - dialCY) / dialR // sine of the ends' angle below the centre
	if l > 0 && dy/l > gap && math.Abs(dx/l) < math.Sqrt(1-gap*gap) {
		// In the open part: distance to the nearer end.
		return min(math.Hypot(x-14, y-dialEndY), math.Hypot(x-50, y-dialEndY))
	}
	return math.Abs(l - dialR)
}

// segment is the distance from (x, y) to the segment a–b.
func segment(x, y, ax, ay, bx, by float64) float64 {
	vx, vy := bx-ax, by-ay
	t := ((x-ax)*vx + (y-ay)*vy) / (vx*vx + vy*vy)
	t = min(max(t, 0), 1)
	return math.Hypot(x-(ax+t*vx), y-(ay+t*vy))
}

// roundedRect is the signed distance to a rounded rectangle.
func roundedRect(x, y, x0, y0, x1, y1, r float64) float64 {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	qx := math.Abs(x-cx) - ((x1-x0)/2 - r)
	qy := math.Abs(y-cy) - ((y1-y0)/2 - r)
	return math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - r
}
