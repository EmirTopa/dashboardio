package main

import (
	"fmt"

	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

const (
	pageColor   = 0x100d0b
	panelColor  = 0x1d1814
	borderColor = 0x322a23
	trackColor  = 0x14100d
	ink         = 0xeee9e6
	muted       = 0xa3948a
	faint       = 0x726452
	green       = 0x91cf3c
	amber       = 0x4bb8f2
	red         = 0x565fff
)

func percent(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(strings.Split(s, "%")[0]), 64)
	return max(0., min(100., v))
}
func loadColor(n float64, base uint32) uint32 {
	if n >= 90 {
		return red
	}
	if n >= 70 {
		return amber
	}
	return base
}
func bar(dc uintptr, r rect, n float64, color uint32) {
	radius := max(1, int(r.B-r.T)/2)
	rounded(dc, r, radius, trackColor, borderColor, panelColor)
	w := int(float64(r.R-r.L-2) * n / 100)
	if w > 0 {
		rounded(dc, box(int(r.L)+1, int(r.T)+1, w, int(r.B-r.T)-2), radius, color, color, trackColor)
	}
}

type panel struct {
	card
	visible         []row
	hidden          bool
	line, col, span int
}

func hasRow(rows []row, key string) bool {
	for _, r := range rows {
		if r.id == key {
			return true
		}
	}
	return false
}
func quota(r row) bool {
	return !strings.HasPrefix(strings.SplitN(r.id+".", ".", 2)[1], "t") && !strings.HasSuffix(r.id, ".msgs")
}
func panelHeight(p panel, f int) int {
	line := f + 4
	body := 0
	switch p.id {
	case "cpu", "gpu":
		main := 0
		for _, r := range p.visible {
			if r.graph {
				body += 2 * f
			} else if strings.HasSuffix(r.id, ".load") {
				main = max(main, 6*f)
			}
		}
		n := 0
		for _, r := range p.visible {
			if !r.graph && !strings.HasSuffix(r.id, ".load") {
				n++
			}
		}
		body += max(main, n*line+f/2)
	case "ram":
		body = 3 * f
		for _, r := range p.visible {
			switch {
			case r.graph:
				body += 2 * f
			case r.id == "ram.bar":
				body += f
			case r.label != "Read / write":
				body += line
			}
		}
	case "net":
		body = 2 * f
	case "claude", "codex":
		for _, r := range p.visible {
			if quota(r) {
				body += 3 * f
			}
		}
		body += 3 * f
	case "cool":
		fans := 0
		for _, r := range p.visible {
			if strings.HasSuffix(r.value, " rpm") {
				fans++
			}
		}
		for _, count := range []int{fans, len(p.visible) - fans} {
			if count > 0 {
				body += (1 + (count+1)/2) * line
			}
		}
	case "sessions":
		body = (len(p.visible) / 2) * line
		if body == 0 {
			body = line
		}
	}
	return 3*f + body
}
func (a *desktop) panels(width int) ([]panel, int, int) {
	data := a.cards()
	var ps []panel
	columns := 2
	if width < 330 {
		columns = 1
	} else if width > 950 {
		columns = 6
	}
	count := map[string]int{}
	group := func(id string) string {
		switch id {
		case "cpu", "gpu":
			return "compute"
		case "ram":
			if columns == 6 {
				return "compute"
			}
		case "net", "cool":
			return "io"
		case "claude", "codex":
			return "ai"
		}
		return id
	}
	for _, id := range a.order() {
		hidden := slices.Contains(a.layout.Hidden, id)
		if hidden && !a.editing {
			continue
		}
		p := panel{card: data[id], hidden: hidden}
		for _, r := range p.rows {
			if a.editing || !slices.Contains(a.layout.Items, r.id) {
				p.visible = append(p.visible, r)
			}
		}
		ps = append(ps, p)
		count[group(id)]++
	}
	var occupancy []int
	for i := range ps {
		p := &ps[i]
		p.span = columns
		if columns == 6 || group(p.id) == "compute" {
			p.span = max(1, columns/count[group(p.id)])
		}
		mask := (1 << p.span) - 1
		for line := 0; ; line++ {
			if line == len(occupancy) {
				occupancy = append(occupancy, 0)
			}
			found := false
			for col := 0; col+p.span <= columns; col++ {
				bits := mask << col
				if occupancy[line]&bits == 0 {
					occupancy[line] |= bits
					p.line = line
					p.col = col
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	}
	return ps, columns, len(occupancy)
}
func (a *desktop) drawClock(dc uintptr) {
	call(gdi, "SetBkMode", dc, 1)
	fill(dc, a.clockBox, pageColor)
	a.text(dc, a.clockBox, time.Now().Format("15:04:05"), a.clockFont, ink, true, false)
}
func (a *desktop) draw(hwnd, dc uintptr) {
	call(gdi, "SetBkMode", dc, 1)
	var bounds rect
	call(user, "GetClientRect", hwnd, uintptr(unsafe.Pointer(&bounds)))
	w, h := int(bounds.R), int(bounds.B)
	if w < 10 || h < 10 {
		return
	}
	fill(dc, bounds, pageColor)
	dpi := int(call(user, "GetDpiForWindow", hwnd))
	if dpi == 0 {
		dpi = 96
	}
	pad := max(5, min(h*16/1000, 20*dpi/96))
	gap := max(4, min(h*12/1000, 16*dpi/96))
	header := max(27, 34*dpi/96)
	ps, cols, lines := a.panels(w * 96 / dpi)
	heights := make([]int, lines)
	f := min(19*dpi/96, max(10, min(w/45, h/46)))
	minFont := max(9, 9*dpi/96)
	available := h - 2*pad - header - max(0, lines-1)*gap
	for {
		clear(heights)
		for _, p := range ps {
			heights[p.line] = max(heights[p.line], panelHeight(p, f))
		}
		total := 0
		for _, v := range heights {
			total += v
		}
		if total <= available || f <= minFont {
			spare := max(0, available-total)
			for i := range heights {
				extra := spare / (lines - i)
				heights[i] += extra
				spare -= extra
			}
			a.maxScroll = max(0, total-available)
			break
		}
		f--
	}
	a.scroll = min(a.scroll, a.maxScroll)
	a.hits = a.hits[:0]
	a.headerHeight = int32(pad + header)

	a.clockBox = box(pad, 0, 10*f, pad+header)
	a.clockFont = 2 * f
	a.drawClock(dc)
	host := str(a.stats["host"])
	if host == "" {
		host = "PC Dashboard"
	}
	up := int(float(a.stats["uptime"]))
	meta := fmt.Sprintf("%s  ·  up %dd %dh", host, up/86400, up%86400/3600)
	if a.err != "" {
		meta = a.err
	} else if dict(a.stats["hw"])["source"] == "os" {
		meta += "  ·  temps off"
	}
	statusX := w - pad - 6*f
	if u := &a.updates; u.downloading || (u.available.Tag != "" && !u.later) {
		label := "Update available · " + u.available.Tag
		if u.downloading {
			label = "Downloading update…"
		}
		left := 10 * f
		if statusX-left < 15*f {
			left = pad
			a.clockFont = 0
			fill(dc, a.clockBox, pageColor)
		}
		if statusX-left < 13*f {
			label = "↑ Update"
			if u.downloading {
				label = "Updating…"
			}
		}
		button := box(left, 0, statusX-left-f/2, pad+header)
		a.text(dc, button, label, f, accents["cpu"], true, true)
		a.hits = append(a.hits, hit{button, "update", ""})
	} else {
		a.text(dc, box(10*f, 0, statusX-10*f-f/2, pad+header), meta, f, muted, false, true)
	}
	cy := (pad + header) / 2
	status := uint32(green)
	if a.err != "" {
		status = red
	}
	rounded(dc, box(statusX, cy-f/4, f/2+1, f/2+1), f, status, status, pageColor)
	edit := box(w-pad-5*f, 0, 3*f, pad+header)
	menu := box(w-pad-2*f, 0, 2*f, pad+header)
	label := "⚙"
	if a.editing {
		label = "Done"
	}
	a.text(dc, edit, label, f+2, muted, false, true)
	a.text(dc, menu, "⋯", f+3, muted, true, true)
	a.hits = append(a.hits, hit{edit, "edit", ""}, hit{menu, "menu", ""})
	call(gdi, "IntersectClipRect", dc, 0, uintptr(pad+header), uintptr(w), uintptr(h))
	ys := make([]int, lines)
	y := pad + header - a.scroll
	for i, v := range heights {
		ys[i] = y
		y += v + gap
	}
	space := w - 2*pad + gap
	for _, p := range ps {
		x := pad + p.col*space/cols
		rr := box(x, ys[p.line], pad+(p.col+p.span)*space/cols-gap-x, heights[p.line])
		if rr.B <= a.headerHeight || rr.T >= bounds.B {
			continue
		}
		a.paintPanel(dc, p, rr, f)
	}
}
func (a *desktop) paintPanel(dc uintptr, p panel, b rect, f int) {
	edge := uint32(borderColor)
	if a.editing {
		edge = faint
	}
	rounded(dc, b, f, panelColor, edge, pageColor)
	x, y := int(b.L)+f, int(b.T)+f/2
	w := int(b.R) - f - x
	bottom := int(b.B) - f
	line := f + 4
	accent := accents[p.id]
	titleColor := accent
	if p.id == "cpu" || p.id == "gpu" || p.id == "ram" {
		titleColor = ink
	}
	if p.hidden {
		titleColor = faint
	}
	title := strings.ToUpper(titles[p.id])
	sub := p.subtitle
	if p.id == "ram" {
		sub = unit(dict(dict(a.stats["hw"])["ram"])["load"], 0, "% used")
	}
	sub = strings.TrimPrefix(sub, "NVIDIA GeForce ")
	if a.editing {
		title = "⠿ " + title
		sub = "Hide"
		if p.hidden {
			sub = "Show"
		}
		a.hits = append(a.hits, hit{b, "card", p.id}, hit{box(x+w-5*f, y, 5*f, line), "visible", p.id})
	}
	headW := min(w*2/3, max(len([]rune(title))*f, 4*f))
	a.text(dc, box(x, y, headW, line), title, f, titleColor, true, false)
	a.text(dc, box(x+headW, y, w-headW, line), sub, f, faint, false, true)
	y += line + f/3
	mark := func(r row, rr rect) {
		if a.editing && r.id != "" {
			a.hits = append(a.hits, hit{rr, "item", r.id})
		}
	}
	color := func(r row, normal uint32) uint32 {
		if a.editing && slices.Contains(a.layout.Items, r.id) {
			return faint
		}
		return normal
	}
	switch p.id {
	case "cpu", "gpu":
		graph := hasRow(p.visible, p.id+".graph")
		mainEnd := bottom
		if graph {
			mainEnd -= 2 * f
		}
		left := x
		n := 0
		for _, r := range p.visible {
			if !r.graph && !strings.HasSuffix(r.id, ".load") {
				n++
			}
		}
		for _, r := range p.visible {
			if strings.HasSuffix(r.id, ".load") {
				sz := min(6*f, min(w/3, mainEnd-y))
				if sz > 4 {
					gy := (mainEnd + y - sz) / 2
					v := float(dict(dict(a.stats["hw"])[p.id])["load"])
					gauge(dc, x, gy, sz, v, color(r, loadColor(v, accent)))
					a.textAligned(dc, box(x, gy, sz, sz), r.value, sz/4, ink, true, dtCenter)
					mark(r, box(x, gy, sz, sz))
					left += sz + f
				}
				break
			}
		}
		ry := (y + mainEnd - n*line) / 2
		for _, r := range p.visible {
			if r.graph {
				rr := box(x, mainEnd, w, 2*f)
				a.chart(dc, p.id, rr, color(r, accent))
				mark(r, rr)
				continue
			}
			if strings.HasSuffix(r.id, ".load") {
				continue
			}
			label := r.label
			vColor := uint32(ink)
			if label == "Temperature" {
				label = "Temp"
				vColor = green
				var temp float64
				if _, e := fmt.Sscanf(r.value, "%f", &temp); e != nil {
					vColor = ink
				} else if temp >= 85 {
					vColor = red
				} else if temp >= 75 {
					vColor = amber
				}
			}
			rw := x + w - left
			a.text(dc, box(left, ry, rw/3, line), label, f, muted, false, false)
			a.text(dc, box(left+rw/3, ry, rw-rw/3, line), r.value, f+1, color(r, vColor), true, true)
			mark(r, box(left, ry, rw, line))
			ry += line
		}
	case "ram":
		parts := strings.SplitN(p.subtitle, " / ", 2)
		a.text(dc, box(x, y, w, 3*f), parts[0], 2*f, ink, true, false)
		if len(parts) == 2 {
			offset := (len(parts[0]) + 1) * f
			a.text(dc, box(x+offset, y+f, w-offset, 2*f), "/ "+parts[1], f+1, muted, false, false)
		}
		y += 3 * f
		for i, r := range p.visible {
			switch {
			case r.graph:
				rr := box(x, y, w, 2*f)
				a.chart(dc, p.id, rr, color(r, accent))
				mark(r, rr)
				y += 2 * f
			case r.id == "ram.bar":
				rr := box(x, y, w, f)
				load := float(dict(dict(a.stats["hw"])["ram"])["load"])
				bar(dc, rr, load, color(r, loadColor(load, accent)))
				mark(r, rr)
				y += f
			case r.label != "Read / write":
				val := r.value
				if i+1 < len(p.visible) && p.visible[i+1].label == "Read / write" {
					val = "R/W " + p.visible[i+1].value + "   " + val
				}
				a.text(dc, box(x, y, w/3, line), r.label, f, muted, false, false)
				a.text(dc, box(x+w/3, y, w-w/3, line), val, f, color(r, ink), true, true)
				mark(r, box(x, y, w, line))
				y += line
			}
		}
	case "net":
		cy := (y+bottom)/2 - f
		left := x
		for _, r := range p.visible {
			if r.graph {
				rr := box(left, cy, max(1, x+w-left), 2*f)
				a.chart(dc, p.id, rr, color(r, accent))
				mark(r, rr)
				continue
			}
			arrow := "↓ "
			if strings.HasSuffix(r.id, ".up") {
				arrow = "↑ "
			}
			rw := min(w/3, 10*f)
			rr := box(left, cy, rw, 2*f)
			a.text(dc, rr, arrow+r.value, f+1, color(r, ink), true, false)
			mark(r, rr)
			left += rw
		}
	case "claude", "codex":
		var nums []row
		for _, r := range p.visible {
			if !quota(r) {
				nums = append(nums, r)
				continue
			}
			v, reset, _ := strings.Cut(r.value, " · ")
			a.text(dc, box(x, y, w/2, 2*f), r.label+"  "+v, f+1, color(r, ink), true, false)
			if reset != "" {
				a.text(dc, box(x+w/2, y, w/2, 2*f), "resets "+reset, f, faint, false, true)
			}
			bar(dc, box(x, y+2*f, w, max(4, f*2/3)), percent(v), color(r, accent))
			mark(r, box(x, y, w, 3*f))
			y += 3 * f
		}
		left := x
		labels := map[string]string{"t5": "tokens 5h", "tday": "today", "tweek": "7 days", "tout": "output today", "msgs": "msgs today"}
		for _, r := range nums {
			rw := min(w/max(1, len(nums)), 8*f)
			a.text(dc, box(left, bottom-3*f, rw, 2*f), r.value, f+2, color(r, ink), true, false)
			a.text(dc, box(left, bottom-f, rw, f+2), labels[strings.Split(r.id, ".")[1]], f-1, muted, false, false)
			mark(r, box(left, bottom-3*f, rw, 3*f))
			left += rw
		}
	case "cool":
		for _, kind := range []string{"Fans", "Board"} {
			col := 0
			started := false
			for _, r := range p.visible {
				if strings.HasSuffix(r.value, " rpm") != (kind == "Fans") {
					continue
				}
				if !started {
					a.text(dc, box(x, y, w, line), strings.ToUpper(kind), f-1, faint, false, false)
					y += line
					started = true
				}
				left := x + col*w/2
				rw := w/2 - f
				a.text(dc, box(left, y, rw*3/5, line), r.label, f, muted, false, false)
				a.text(dc, box(left+rw*3/5, y, rw-rw*3/5, line), r.value, f, color(r, ink), true, true)
				mark(r, box(left, y, rw, line))
				col = 1 - col
				if col == 0 {
					y += line
				}
			}
			if col != 0 {
				y += line
			}
		}
	case "sessions":
		for i := 0; i+1 < len(p.visible); i += 2 {
			r, detail := p.visible[i], p.visible[i+1]
			state, age, _ := strings.Cut(r.value, " · ")
			c := map[string]uint32{"working": green, "your turn": amber, "needs you?": red, "idle": faint}[state]
			fill(dc, box(x, y, w, 1), borderColor)
			rounded(dc, box(x, y+line/3, f/2+1, f/2+1), f, c, c, panelColor)
			tool, folder, _ := strings.Cut(detail.label, " ")
			a.text(dc, box(x+f, y, 5*f, line), strings.ToUpper(tool), f-1, muted, true, false)
			a.text(dc, box(x+6*f, y, w-19*f, line), strings.TrimSpace(r.label+"  "+folder), f, ink, false, false)
			a.text(dc, box(x+w-13*f, y, 8*f, line), state, f, c, true, true)
			a.text(dc, box(x+w-5*f, y, 5*f, line), age, f, faint, false, true)
			y += line
		}
	}
}
