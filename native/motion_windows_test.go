package main

import (
	"testing"
	"time"
)

func TestMotionKeepsSamplesAndMetadataExact(t *testing.T) {
	sample := func(n float64) obj {
		return obj{"hw": obj{"cpu": obj{"load": n}, "net": obj{"down": n * 1024}, "drives": []obj{{"name": "C", "read": n}}, "cooling": obj{"fans": []any{obj{"key": "case", "rpm": n * 10}}}},
			"claude": obj{"tokens": obj{"today": counts{Total: int64(n)}}},
			"codex":  obj{"windows": []obj{{"windowMinutes": 300, "pct": n, "resetsAt": n}}}}
	}
	old, next := sample(64), sample(32)
	a := desktop{stats: next, history: map[string][]float64{}}
	a.record()
	start := time.Now()
	a.motion = transition{start: start, target: next}
	a.stats = a.motion.prepare(old, next)
	if !a.advance(start.Add(transitionDuration / 2)) {
		t.Fatal("ended early")
	}
	hw := dict(a.stats["hw"])
	quota := dict(arr(dict(a.stats["codex"])["windows"])[0])
	if dict(hw["cpu"])["load"] != 48. || dict(hw["net"])["down"] != 48.*1024 || dict(arr(hw["drives"])[0])["read"] != 48. || dict(arr(dict(hw["cooling"])["fans"])[0])["rpm"] != 480. || quota["pct"] != 48. || quota["resetsAt"] != 32. || dict(dict(dict(a.stats["claude"])["tokens"])["today"])["total"] != 48. {
		t.Fatal(a.stats)
	}
	if dict(dict(next["hw"])["cpu"])["load"] != 32. || len(a.history["cpuload"]) != 1 || a.history["cpuload"][0] != 32 {
		t.Fatal("modified sample")
	}
	if a.advance(start.Add(transitionDuration)) || dict(dict(a.stats["hw"])["cpu"])["load"] != 32. {
		t.Fatal("did not settle")
	}
}

func TestMotionSkipsMissingAndReplacedSensors(t *testing.T) {
	var m transition
	m.prepare(obj{"temp": 10, "fans": []obj{{"key": "a", "rpm": 300}}}, obj{"temp": nil, "fans": []obj{{"key": "b", "rpm": 900}}})
	if len(m.changes) != 0 {
		t.Fatal("invented reading")
	}
}

func TestMovingChartEndpoint(t *testing.T) {
	s := sparkSeries{[]float64{64, 32}, 0, 100, 0, .5}
	var last sparkPoint
	s.segments(179, 104, func(_, b sparkPoint) { last = b })
	if last.x != 178 || last.y != 54 {
		t.Fatal(last)
	}
}
