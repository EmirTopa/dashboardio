package main

import (
	"maps"
	"time"
	"unsafe"
)

const (
	frameTimer         = 4
	transitionDuration = 550 * time.Millisecond
)

type metricChange struct {
	field    obj
	key      string
	from, to float64
}

type transition struct {
	start     time.Time
	target    obj
	changes   []metricChange
	remaining float64
}

// Only interpolate measurements. Timestamps, session state and sensor identity
// must switch immediately. Never write into the server's cached snapshot.
func (t *transition) prepare(old, next obj) obj {
	if old == nil || next == nil || str(old["name"]) != str(next["name"]) || str(old["key"]) != str(next["key"]) || float(old["windowMinutes"]) != float(next["windowMinutes"]) {
		return next
	}
	view := maps.Clone(next)
	for key, value := range next {
		switch value.(type) {
		case obj, counts:
			view[key] = t.prepare(dict(old[key]), dict(value))
		case []obj, []any:
			if key == "sessions" {
				continue
			}
			previous, items := arr(old[key]), arr(value)
			rows := make([]any, len(items))
			for i, item := range items {
				rows[i] = item
				if i < len(previous) {
					rows[i] = t.prepare(dict(previous[i]), dict(item))
				}
			}
			view[key] = rows
		default:
			switch key {
			case "load", "temp", "hotspot", "clock", "power", "fan", "memUsed", "memTotal", "used", "total", "read", "write", "down", "up", "rpm", "pct", "fiveHour", "today", "week", "output", "messages":
				from, ok := numeric(old[key])
				to, valid := numeric(value)
				if ok && valid && from != to {
					t.changes = append(t.changes, metricChange{view, key, from, to})
					view[key] = from
				}
			}
		}
	}
	return view
}

func (a *desktop) advance(now time.Time) bool {
	t := &a.motion
	if t.target == nil {
		return false
	}
	p := max(0., float64(now.Sub(t.start))/float64(transitionDuration))
	if p >= 1 {
		a.stats = t.target
		a.motion = transition{}
		return false
	}
	t.remaining = (1 - p) * (1 - p) * (1 + 2*p)
	for _, c := range t.changes {
		c.field[c.key] = c.to + (c.from-c.to)*t.remaining
	}
	return true
}

func (a *desktop) updateMetrics(next obj) {
	old := a.stats
	a.stats = next
	a.record()
	if a.motion.target != nil {
		call(user, "KillTimer", a.window, frameTimer)
	}
	a.motion = transition{}
	var enabled int32
	// SPI_GETCLIENTAREAANIMATION honors the Windows animation preference.
	if old == nil || call(user, "SystemParametersInfoW", 0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0) == 0 || enabled == 0 {
		return
	}
	t := transition{target: next, start: time.Now(), remaining: 1}
	view := t.prepare(old, next)
	if len(t.changes) > 0 && call(user, "SetTimer", a.window, frameTimer, 16, 0) != 0 {
		a.stats = view
		a.motion = t
	}
}
