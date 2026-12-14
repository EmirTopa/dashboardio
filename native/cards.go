package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const historySamples = 90

var titles = map[string]string{"cpu": "CPU", "gpu": "GPU", "ram": "Memory", "net": "Network", "cool": "Cooling", "claude": "Claude Code", "codex": "Codex", "sessions": "Active AI sessions"}
var accents = map[string]uint32{"cpu": 0xffa95a, "gpu": 0x6be37e, "ram": 0xea92c7, "net": 0xc5d14f, "cool": 0xffc36f, "claude": 0x6b91e8, "codex": 0xffb38f, "sessions": 0xeee9e6}

type row struct {
	id, label, value string
	graph            bool
}
type card struct {
	id, subtitle string
	rows         []row
}

func dict(v any) obj {
	if c, ok := v.(counts); ok {
		return obj{"input": c.Input, "output": c.Output, "total": c.Total, "messages": c.Messages}
	}
	d, _ := v.(obj)
	return d
}
func arr(v any) []any {
	if list, ok := v.([]obj); ok {
		a := make([]any, len(list))
		for i, v := range list {
			a[i] = v
		}
		return a
	}
	a, _ := v.([]any)
	return a
}
func str(v any) string { s, _ := v.(string); return s }
func unit(v any, d int, suffix string) string {
	if n, ok := numeric(v); ok {
		return fmt.Sprintf("%.*f%s", d, n, suffix)
	}
	return "–"
}
func rate(v any) string {
	n, ok := numeric(v)
	if !ok {
		return "–"
	}
	for _, u := range []string{" B/s", " KB/s", " MB/s", " GB/s"} {
		if n < 1024 || u == " GB/s" {
			return unit(n, 1, u)
		}
		n /= 1024
	}
	return "–"
}
func tokens(v any) string {
	n, ok := numeric(v)
	if !ok {
		return "–"
	}
	switch {
	case n >= 1e9:
		return unit(n/1e9, 2, "B")
	case n >= 1e6:
		return unit(n/1e6, 2, "M")
	case n >= 1e3:
		return unit(n/1e3, 1, "K")
	}
	return unit(n, 0, "")
}
func age(v any) string {
	n, ok := numeric(v)
	if !ok {
		return ""
	}
	d := time.Since(time.UnixMilli(int64(n))).Round(time.Minute)
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
func (a *desktop) cards() map[string]card {
	d := a.stats
	hw := dict(d["hw"])
	out := map[string]card{}
	for _, id := range cards {
		c := card{id: id}
		add := func(key, label, value string) {
			if key != "" {
				key = id + "." + key
			}
			c.rows = append(c.rows, row{key, label, value, false})
		}
		graph := func() { c.rows = append(c.rows, row{id + ".graph", "History", "", true}) }
		switch id {
		case "cpu", "gpu":
			x := dict(hw[id])
			c.subtitle = str(x["name"])
			add("load", "Load", unit(x["load"], 0, "%"))
			temp := unit(x["temp"], 1, " °C")
			if x["hotspot"] != nil {
				temp += " / " + unit(x["hotspot"], 0, "°")
			}
			add("temp", "Temperature", temp)
			if id == "cpu" {
				clock := "–"
				if x["clock"] != nil {
					clock = unit(float(x["clock"])/1000, 2, " GHz")
				}
				add("clock", "Clock", clock)
			} else {
				v := "–"
				if x["memUsed"] != nil && x["memTotal"] != nil {
					v = fmt.Sprintf("%.1f / %.0f GB", float(x["memUsed"])/1024, float(x["memTotal"])/1024)
				}
				add("vram", "VRAM", v)
			}
			add("power", "Power", unit(x["power"], 0, " W"))
			if id == "gpu" {
				add("fan", "Fan", unit(x["fan"], 0, "%"))
			}
			graph()
		case "ram":
			r := dict(hw["ram"])
			c.subtitle = unit(r["used"], 1, "") + " / " + unit(r["total"], 0, " GB")
			add("bar", "Used", unit(r["load"], 0, "%"))
			graph()
			for _, v := range arr(hw["drives"]) {
				x := dict(v)
				add("drives", str(x["name"]), unit(x["used"], 0, "%")+" · "+unit(x["temp"], 0, "°"))
				add("drives", "Read / write", rate(x["read"])+" / "+rate(x["write"]))
			}
		case "net":
			x := dict(hw["net"])
			c.subtitle = str(x["name"])
			if c.subtitle == "" {
				c.subtitle = "No adapter data"
			}
			add("down", "Download", rate(x["down"]))
			add("up", "Upload", rate(x["up"]))
			graph()
		case "cool":
			x := dict(hw["cooling"])
			for _, k := range []string{"fans", "temps"} {
				for _, v := range arr(x[k]) {
					s := dict(v)
					value := unit(s["rpm"], 0, " rpm")
					if k == "temps" {
						value = unit(s["temp"], 0, " °C")
					}
					add(str(s["key"]), str(s["name"]), value)
				}
			}
			if len(c.rows) == 0 {
				c.subtitle = "No fan or board sensors"
			}
		case "claude", "codex":
			x := dict(d[id])
			t := dict(x["tokens"])
			limit := func(key, label string, w obj) {
				value := unit(w["pct"], 0, "%")
				if reset := float(w["resetsAt"]); reset != 0 {
					when := time.UnixMilli(int64(reset))
					if when.After(time.Now()) {
						value += " · " + when.Format("Mon 15:04")
					} else if w["reset"] == true {
						value = "awaiting update"
					}
				}
				add(key, label, value)
			}
			if id == "claude" {
				q := dict(x["limits"])
				c.subtitle = str(x["limitsError"])
				if c.subtitle == "" && q["fetchedAt"] != nil {
					c.subtitle = "Updated " + age(q["fetchedAt"]) + " ago"
				}
				limit("5h", "5-hour", dict(q["fiveHour"]))
				limit("week", "Weekly", dict(q["sevenDay"]))
				today := dict(t["today"])
				add("t5", "Tokens · 5 hours", tokens(dict(t["fiveHour"])["total"]))
				add("tday", "Tokens · today", tokens(today["total"]))
				add("tout", "Output today", tokens(today["output"]))
				add("msgs", "Messages today", unit(today["messages"], 0, ""))
			} else {
				c.subtitle = str(x["plan"])
				if c.subtitle == "prolite" {
					c.subtitle = "Pro"
				}
				if x["limitsAt"] != nil {
					c.subtitle = strings.TrimSpace(c.subtitle + " · " + age(x["limitsAt"]) + " ago")
				} else {
					c.subtitle = "No recent usage data"
				}
				hasFive := false
				for i, v := range arr(x["windows"]) {
					w := dict(v)
					mins := int(float(w["windowMinutes"]))
					label := fmt.Sprintf("%d minutes", mins)
					key := fmt.Sprintf("quota%d", mins)
					switch mins {
					case 300:
						label = "5-hour"
						key = "5h"
						hasFive = true
					case 10080:
						label = "Weekly"
						key = "week"
					default:
						if mins <= 0 {
							key = fmt.Sprintf("limit%d", i)
							label = "Quota"
						} else if mins%1440 == 0 {
							label = fmt.Sprintf("%d days", mins/1440)
						} else if mins%60 == 0 {
							label = fmt.Sprintf("%d hours", mins/60)
						}
					}
					limit(key, label, w)
				}
				if hasFive {
					add("t5", "Tokens · 5 hours", tokens(t["fiveHour"]))
				}
				add("tday", "Tokens · today", tokens(t["today"]))
				add("tweek", "Tokens · 7 days", tokens(t["week"]))
			}
		case "sessions":
			ss := arr(d["sessions"])
			c.subtitle = fmt.Sprintf("%d active", len(ss))
			for _, v := range ss[:min(6, len(ss))] {
				s := dict(v)
				state := str(s["state"])
				label := map[string]string{"working": "working", "idle": "idle", "blocked": "needs you?", "yours": "your turn"}[state]
				ageField := s["lastAt"]
				if state == "working" && s["since"] != nil {
					ageField = s["since"]
				}
				add("", str(s["title"]), label+" · "+age(ageField))
				detail := strings.TrimSpace(str(s["tool"]) + "  " + str(s["folder"]))
				if n := float(s["agents"]); n > 0 {
					detail += fmt.Sprintf(" · %.0f agents", n)
				}
				add("", detail, "")
			}
		}
		out[id] = c
	}
	return out
}
func (a *desktop) record() {
	hw := dict(a.stats["hw"])
	for _, k := range []string{"cpu", "gpu", "ram", "net"} {
		x := dict(hw[k])
		for i, key := range []string{"load", "temp"} {
			if k == "net" {
				key = []string{"down", "up"}[i]
			}
			v, ok := x[key].(float64)
			if !ok {
				v = math.NaN()
			}
			id := k + key
			h := a.history[id]
			if len(h) == historySamples {
				copy(h, h[1:])
				h = h[:historySamples-1]
			}
			a.history[id] = append(h, v)
		}
	}
}
