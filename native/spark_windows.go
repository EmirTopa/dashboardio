package main

import "math"

type sparkSeries struct {
	values    []float64
	lo, hi    float64
	color     uint32
	remaining float64
}

type sparkPoint struct{ x, y float64 }

// Use a tangent of zero at local extrema and limit it on monotone segments.
// This rounds the trace while retaining the recorded peaks and troughs.
func sparkTangent(before, after float64) float64 {
	if before*after <= 0 || math.IsNaN(before+after) {
		return 0
	}
	return math.Copysign(min(math.Abs(before), math.Abs(after)), after)
}

func (s sparkSeries) segments(w, h int, draw func(sparkPoint, sparkPoint)) {
	step := float64(w-1) / (historySamples - 1)
	firstX := float64(w-1) - (float64(len(s.values)-1)-s.remaining)*step
	subdivisions := max(2, int(math.Ceil(step)))
	var ys [historySamples]float64
	for i, v := range s.values {
		if i > 0 && i == len(s.values)-1 && s.remaining > 0 {
			v += (s.values[i-1] - v) * s.remaining
		}
		n := max(0., min(1., (v-s.lo)/(s.hi-s.lo)))
		ys[i] = float64(h-2) - n*float64(h-4)
	}
	for i := 1; i < len(s.values); i++ {
		y0, y1 := ys[i-1], ys[i]
		if math.IsNaN(y0) || math.IsNaN(y1) {
			continue
		}
		delta := y1 - y0
		m0, m1 := delta, delta
		if i > 1 {
			m0 = sparkTangent(y0-ys[i-2], delta)
		}
		if i+1 < len(s.values) {
			m1 = sparkTangent(delta, ys[i+1]-y1)
		}
		x0 := firstX + float64(i-1)*step
		span := step
		if i == len(s.values)-1 {
			span *= 1 - s.remaining
			if span <= 0 {
				continue
			}
		}
		previous := sparkPoint{x0, y0}
		for j := 1; j <= subdivisions; j++ {
			t := float64(j) / float64(subdivisions)
			y := y0 + t*(m0+t*(3*delta-2*m0-m1+t*(m0+m1-2*delta)))
			next := sparkPoint{x0 + t*span, y}
			draw(previous, next)
			previous = next
		}
	}
}

func sparkStroke(mask []uint8, w, h int, a, b sparkPoint, radius float64) {
	edge := radius + .5
	left := max(0, int(math.Ceil(a.x-edge)))
	right := min(w-1, int(math.Floor(b.x+edge)))
	top := max(0, int(math.Ceil(min(a.y, b.y)-edge)))
	bottom := min(h-1, int(math.Floor(max(a.y, b.y)+edge)))
	dx, dy := b.x-a.x, b.y-a.y
	length := dx*dx + dy*dy
	for y := top; y <= bottom; y++ {
		for x := left; x <= right; x++ {
			px, py := float64(x)-a.x, float64(y)-a.y
			t := max(0., min(1., (dx*px+dy*py)/length))
			px, py = px-t*dx, py-t*dy
			coverage := max(0., min(1., edge-math.Sqrt(px*px+py*py)))
			i := y*w + x
			mask[i] = max(mask[i], uint8(coverage*255+.5))
		}
	}
}

func sparkPixels(w, h int, primary, secondary sparkSeries) []uint32 {
	pixels := make([]uint32, w*h)
	primaryMask := make([]uint8, len(pixels))
	var secondaryMask []uint8
	if len(secondary.values) > 1 {
		secondaryMask = make([]uint8, len(pixels))
	}
	for i := range pixels {
		pixels[i] = panelColor
	}
	scale := max(.85, min(1.5, float64(h)/28))
	shade := blend(panelColor, primary.color, .17)
	primary.segments(w, h, func(a, b sparkPoint) {
		sparkStroke(primaryMask, w, h, a, b, .95*scale)
		for x := int(math.Ceil(a.x)); x <= min(w-1, int(math.Floor(b.x))); x++ {
			y := a.y + (b.y-a.y)*(float64(x)-a.x)/(b.x-a.x)
			top := int(math.Ceil(y - .5))
			pixels[top*w+x] = blend(panelColor, shade, float64(top)+.5-y)
			for j := top + 1; j < h; j++ {
				pixels[j*w+x] = shade
			}
		}
	})
	secondary.segments(w, h, func(a, b sparkPoint) {
		sparkStroke(secondaryMask, w, h, a, b, .7*scale)
	})
	for i, base := range pixels {
		if len(secondaryMask) > 0 && secondaryMask[i] != 0 {
			base = blend(base, secondary.color, float64(secondaryMask[i])/255)
		}
		if primaryMask[i] != 0 {
			base = blend(base, primary.color, float64(primaryMask[i])/255)
		}
		pixels[i] = base
	}
	return pixels
}
