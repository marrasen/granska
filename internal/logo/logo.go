// Package logo draws granska's icon: a magnifying glass with a check mark in it, white on a tile that runs from
// indigo to teal.
package logo

import (
	"image"
	"image/color"
	"math"
)

// Sizes are those a window, a taskbar and Explorer ask for.
var Sizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

// Draw paints the icon n pixels square.
func Draw(n int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const ss = 4 // samples across a pixel, each way
	for py := range n {
		for px := range n {
			var r, g, b, a float64
			for sy := range ss {
				for sx := range ss {
					c := at((float64(px)+(float64(sx)+0.5)/ss)/float64(n), (float64(py)+(float64(sy)+0.5)/ss)/float64(n))
					r, g, b, a = r+c[0]*c[3], g+c[1]*c[3], b+c[2]*c[3], a+c[3]
				}
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{R: uint8(r / a * 255), G: uint8(g / a * 255), B: uint8(b / a * 255), A: uint8(a / ss / ss * 255)})
			}
		}
	}
	return img
}

// Window is the icon at the sizes a window's title bar and taskbar ask for. It takes a few milliseconds.
func Window() []image.Image {
	var out []image.Image
	for _, n := range []int{16, 24, 32, 48, 64} {
		out = append(out, Draw(n))
	}
	return out
}

// at is the colour at x, y, each from 0 to 1, as red, green, blue and alpha.
func at(x, y float64) [4]float64 {
	if box(x, y, 0.5, 0.5, 0.46, 0.46, 0.2) > 0 {
		return [4]float64{}
	}
	white := [4]float64{1, 1, 1, 1}
	cx, cy, rad := 0.43, 0.43, 0.205 // the lens
	d := math.Hypot(x-cx, y-cy)
	switch {
	case math.Abs(d-rad) < 0.045, line(x, y, cx+rad*0.75, cy+rad*0.75, 0.76, 0.76) < 0.06:
		return white
	case d < rad-0.04 && (line(x, y, 0.345, 0.44, 0.415, 0.51) < 0.032 || line(x, y, 0.415, 0.51, 0.53, 0.37) < 0.032):
		return white
	}
	t := (x + y) / 2
	return [4]float64{0.24 - 0.19*t, 0.33 + 0.29*t, 0.86 - 0.2*t, 1}
}

// box is the distance from x, y to a rectangle round cx, cy, half w by half h, with corners of radius r. It is
// negative inside.
func box(x, y, cx, cy, w, h, r float64) float64 {
	dx, dy := math.Abs(x-cx)-w+r, math.Abs(y-cy)-h+r
	return math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - r
}

// line is the distance from x, y to the segment from a to b.
func line(x, y, ax, ay, bx, by float64) float64 {
	px, py, vx, vy := x-ax, y-ay, bx-ax, by-ay
	t := max(0, min(1, (px*vx+py*vy)/(vx*vx+vy*vy)))
	return math.Hypot(px-vx*t, py-vy*t)
}
