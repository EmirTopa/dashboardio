package main

import (
	"math"
	"testing"
)

func TestSparkStrokeCoverageAndGaps(t *testing.T) {
	const w, h = historySamples*2 - 1, 28
	const accent, comparison = 0xffa95a, 0x5da4d4
	primary := sparkSeries{[]float64{22, 22, math.NaN(), 50, 50}, 0, 100, accent, 0}
	secondary := sparkSeries{[]float64{80, 80, math.NaN(), 80, 80}, 0, 100, comparison, 0}
	pixels := sparkPixels(w, h, primary, secondary)

	// The history is right-aligned and a missing sample breaks both traces.
	for _, x := range []int{0, w - 5} {
		for y := range h {
			if pixels[y*w+x] != panelColor {
				t.Fatalf("unexpected trace at %d,%d", x, y)
			}
		}
	}

	// A flat segment remains continuous and has a full core and partial edge.
	for x := w - 3; x < w; x++ {
		if got := pixels[14*w+x]; got != accent {
			t.Fatalf("primary stroke at x=%d is %06x", x, got)
		}
		if got := pixels[13*w+x]; got == panelColor || got == accent {
			t.Fatalf("primary stroke at x=%d lacks partial coverage: %06x", x, got)
		}
		if got := pixels[7*w+x]; got == panelColor {
			t.Fatalf("secondary stroke is missing at x=%d", x)
		}
	}
}

func TestSparkCurvePreservesSampleExtrema(t *testing.T) {
	const w, h = historySamples*4 - 3, 28
	series := sparkSeries{[]float64{0, 30, 100, 100, 35, 0}, 0, 100, 0, 0}
	segments := 0
	series.segments(w, h, func(a, b sparkPoint) {
		i := segments / 4
		start := 26 - .24*series.values[i]
		end := 26 - .24*series.values[i+1]
		if b.y < min(start, end)-1e-9 || b.y > max(start, end)+1e-9 {
			t.Errorf("curve overshot segment %d: %v", i, b.y)
		}
		if segments%4 == 3 && math.Abs(b.y-end) > 1e-9 {
			t.Errorf("curve missed sample %d: got %v, want %v", i+1, b.y, end)
		}
		segments++
	})
	if segments != 20 {
		t.Fatalf("got %d segments, want 20", segments)
	}
}
