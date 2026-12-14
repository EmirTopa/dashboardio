package main

import (
	"math"
	"unsafe"
)

// GDI's one-bit shape edges are conspicuous on the dark dashboard.
// Rasterize only the small curved regions with fractional pixel coverage.
func blend(base, over uint32, coverage float64) uint32 {
	if coverage <= 0 {
		return base
	}
	if coverage >= 1 {
		return over
	}
	var out uint32
	for shift := 0; shift < 24; shift += 8 {
		a, b := float64((base>>shift)&255), float64((over>>shift)&255)
		out |= uint32(math.Round(a+(b-a)*coverage)) << shift
	}
	return out
}

func pixelBlock(dc uintptr, x, y, w, h int, pixels []uint32) {
	// A top-down 32-bit BI_RGB DIB uses BGR byte order, opposite to COLORREF.
	for i, c := range pixels {
		pixels[i] = (c&255)<<16 | c&0xff00 | (c>>16)&255
	}
	info := struct {
		Size          uint32
		Width, Height int32
		Planes, Bits  uint16
		Rest          [6]uint32
	}{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32}
	call(gdi, "SetDIBitsToDevice", dc, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, 0, uintptr(h), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0)
}

func rounded(dc uintptr, r rect, radius int, face, edge, back uint32) {
	x, y, w, h := int(r.L), int(r.T), int(r.R-r.L), int(r.B-r.T)
	if w <= 0 || h <= 0 {
		return
	}
	radius = min(radius, min(w, h)/2)
	fill(dc, r, edge)
	if w > 2 && h > 2 {
		fill(dc, box(x+1, y+1, w-2, h-2), face)
	}
	if radius == 0 {
		return
	}
	pixels := make([]uint32, radius*radius)
	for _, bottom := range []bool{false, true} {
		for _, right := range []bool{false, true} {
			for j := 0; j < radius; j++ {
				for i := 0; i < radius; i++ {
					cx, cy := radius-i, radius-j
					if right {
						cx = i + 1
					}
					if bottom {
						cy = j + 1
					}
					inside := float64(radius) - math.Hypot(float64(cx)-.5, float64(cy)-.5)
					pixels[j*radius+i] = blend(blend(back, edge, inside+.5), face, inside-.5)
				}
			}
			left, top := x, y
			if right {
				left += w - radius
			}
			if bottom {
				top += h - radius
			}
			pixelBlock(dc, left, top, radius, radius, pixels)
		}
	}
}

func gauge(dc uintptr, x, y, size int, n float64, color uint32) {
	if size < 2 {
		return
	}
	radius := float64(size) * .5
	stroke := math.Max(1, float64(size)*.105)
	mid := radius - stroke*.5
	sweep := 2 * math.Pi * n / 100
	endX, endY := mid*math.Sin(sweep), -mid*math.Cos(sweep)
	pixels := make([]uint32, size*size)
	for j := 0; j < size; j++ {
		for i := 0; i < size; i++ {
			dx, dy := float64(i)+.5-radius, float64(j)+.5-radius
			distance := math.Abs(math.Hypot(dx, dy) - mid)
			coverage := stroke*.5 + .5 - distance
			c := blend(panelColor, trackColor, coverage)
			if n > 0 && coverage > 0 {
				angle := math.Atan2(dx, -dy)
				if angle < 0 {
					angle += 2 * math.Pi
				}
				if angle > sweep {
					distance = math.Min(math.Hypot(dx, dy+mid), math.Hypot(dx-endX, dy-endY))
				}
				// Blend the arc against the same backdrop as the track at its rim.
				arc := math.Max(0, math.Min(1, stroke*.5+.5-distance))
				ring := math.Min(1, coverage)
				c = blend(panelColor, blend(trackColor, color, arc/ring), ring)
			}
			pixels[j*size+i] = c
		}
	}
	pixelBlock(dc, x, y, size, size, pixels)
}
