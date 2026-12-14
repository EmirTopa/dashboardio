package main

import (
	"slices"
	"strings"
	"unsafe"
)

const (
	dtCenter = 1
	dtRight  = 2
)

type hit struct {
	box         rect
	action, key string
}
type paintStruct struct {
	DC              uintptr
	Erase           int32
	Area            rect
	Restore, Update int32
	Reserved        [32]byte
}

func (a *desktop) click(msg uint32, x, y int) {
	var target hit
	for _, h := range a.hits {
		if int(h.box.L) <= x && x < int(h.box.R) && int(h.box.T) <= y && y < int(h.box.B) {
			target = h
		}
	}
	if msg == 0x201 {
		if a.editing && target.action == "card" {
			a.drag = target.key
			call(user, "SetCapture", a.window)
		}
		return
	}
	if a.drag != "" {
		from := a.drag
		a.drag = ""
		call(user, "ReleaseCapture")
		to := strings.Split(target.key, ".")[0]
		if from != to && slices.Contains(cards, to) {
			l := a.layout
			o := a.order()
			i, j := slices.Index(o, from), slices.Index(o, to)
			o = slices.Delete(o, i, i+1)
			l.Order = slices.Insert(o, j, from)
			a.saveLayout(l)
		}
		return
	}
	switch target.action {
	case "edit":
		a.editing = !a.editing
		a.invalidate()
	case "menu":
		a.menu()
	case "update":
		a.updateMenu()
	case "visible":
		l := a.layout
		l.Hidden = toggle(l.Hidden, target.key)
		a.saveLayout(l)
	case "item":
		if target.key != "" {
			l := a.layout
			l.Items = toggle(l.Items, target.key)
			a.saveLayout(l)
		}
	}
}
func box(x, y, w, h int) rect { return rect{int32(x), int32(y), int32(x + w), int32(y + h)} }
func fill(dc uintptr, r rect, color uint32) {
	brush := call(gdi, "GetStockObject", 18)
	call(gdi, "SetDCBrushColor", dc, uintptr(color))
	call(user, "FillRect", dc, uintptr(unsafe.Pointer(&r)), brush)
}
func (a *desktop) font(size int, bold bool) uintptr {
	key := size
	if bold {
		key = -key
	}
	if f := a.fonts[key]; f != 0 {
		return f
	}
	weight := uintptr(400)
	if bold {
		weight = 600
	}
	f := call(gdi, "CreateFontW", uintptr(-size), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	a.fonts[key] = f
	return f
}
func (a *desktop) text(dc uintptr, r rect, text string, size int, color uint32, bold, right bool) {
	var align uintptr
	if right {
		align = dtRight
	}
	a.textAligned(dc, r, text, size, color, bold, align)
}

func (a *desktop) textAligned(dc uintptr, r rect, text string, size int, color uint32, bold bool, align uintptr) {
	if text == "" {
		return
	}
	f := a.font(size, bold)
	old := call(gdi, "SelectObject", dc, f)
	call(gdi, "SetTextColor", dc, uintptr(color))
	flags := uintptr(0x8024|0x800) | align
	call(user, "DrawTextW", dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
	call(gdi, "SelectObject", dc, old)
}
func (a *desktop) chart(dc uintptr, id string, r rect, accent uint32) {
	w, h := int(r.R-r.L), int(r.B-r.T)
	if w < 2 || h < 5 {
		return
	}
	primary := sparkSeries{a.history[id+"load"], 0, 100, accent, a.motion.remaining}
	var secondary sparkSeries
	switch id {
	case "cpu", "gpu":
		secondary = sparkSeries{a.history[id+"temp"], 25, 95, blend(panelColor, amber, .70), a.motion.remaining}
	case "net":
		down, up := a.history["netdown"], a.history["netup"]
		top := 65536.
		for _, series := range [][]float64{down, up} {
			for _, sample := range series {
				if sample > top {
					top = sample
				}
			}
		}
		primary = sparkSeries{down, 0, top, accent, a.motion.remaining}
		secondary = sparkSeries{up, 0, top, 0xbfa098, a.motion.remaining}
	}
	if len(primary.values) < 2 && len(secondary.values) < 2 {
		return
	}
	pixelBlock(dc, int(r.L), int(r.T), w, h, sparkPixels(w, h, primary, secondary))
}
func (a *desktop) paint() {
	hwnd := a.window
	if hwnd == 0 {
		return
	}
	var ps paintStruct
	dc := call(user, "BeginPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer call(user, "EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	// Present the completed update in a single blit. A clock tick allocates
	// only its small dirty rectangle, even on a full-monitor dashboard.
	r := ps.Area
	w, h := r.R-r.L, r.B-r.T
	if w <= 0 || h <= 0 {
		return
	}
	back := call(gdi, "CreateCompatibleDC", dc)
	if back == 0 {
		return
	}
	defer call(gdi, "DeleteDC", back)
	bitmap := call(gdi, "CreateCompatibleBitmap", dc, uintptr(w), uintptr(h))
	if bitmap == 0 {
		return
	}
	old := call(gdi, "SelectObject", back, bitmap)
	defer func() { call(gdi, "SelectObject", back, old); call(gdi, "DeleteObject", bitmap) }()
	call(gdi, "SetViewportOrgEx", back, uintptr(-r.L), uintptr(-r.T), 0)
	if a.clockFont > 0 && r == a.clockBox {
		a.drawClock(back)
	} else {
		a.draw(hwnd, back)
	}
	call(gdi, "BitBlt", dc, uintptr(r.L), uintptr(r.T), uintptr(w), uintptr(h), back, uintptr(r.L), uintptr(r.T), 0xcc0020)
}
