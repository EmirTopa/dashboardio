package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSharedLayoutAndOrigin(t *testing.T) {
	t.Setenv("LAYOUT_FILE", filepath.Join(t.TempDir(), "layout.json"))
	s := dashboardService{host: "127.0.0.1", port: 8787}
	request := func(method, path, host, origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost:8787"+path, strings.NewReader(body))
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	for _, route := range []string{"/", "/api/stats", "/api/layout"} {
		if request("GET", route, "unlisted.invalid", "", "").Code != 403 {
			t.Fatal(route)
		}
	}
	for _, origin := range []string{"", "http://unlisted.invalid", "null"} {
		if request("POST", "/api/layout", "localhost:8787", origin, "{}").Code != 403 {
			t.Fatal(origin)
		}
	}
	w := request("POST", "/api/layout", "localhost:8787", "http://localhost:8787", `{"order":["cpu","gpu","cpu"],"hidden":["net","bad"],"hiddenItems":["cpu.load"]}`)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	w = request("GET", "/api/layout", "localhost:8787", "", "")
	var result struct{ Layout layout }
	if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil || strings.Join(result.Layout.Order, " ") != "cpu gpu" || strings.Join(result.Layout.Hidden, " ") != "net" || strings.Join(result.Layout.Items, " ") != "cpu.load" {
		t.Fatal(w.Body.String())
	}
	if request("GET", "/server.js", "localhost:8787", "", "").Code != 404 || request("POST", "/api/stats", "localhost:8787", "", "").Code != 405 {
		t.Fatal("unexpected route policy")
	}
}

func TestLogOffsetsAcrossBlocksAndAppends(t *testing.T) {
	f, e := os.CreateTemp(t.TempDir(), "log")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	marker := []byte("\"token_count\"")
	header := `{"payload":{"cwd":"café"}}` + "\n"
	f.WriteString(header)
	// The marker crosses the reader's 32 KiB block boundary.
	prefix := `{"padding":"`
	suffix := `","payload":{"type":`
	pad := 32768 - 3 - len(header) - len(prefix) - len(suffix)
	rest := prefix + strings.Repeat("x", pad) + suffix + "\"token_count\"}}"
	f.WriteString(rest)
	seen := 0
	visit := func(v *entry) {
		seen++
		if seen == 1 && v.Payload.Cwd != "café" {
			t.Fatal("header")
		}
		if seen == 2 && v.Payload.Type != "token_count" {
			t.Fatal("usage")
		}
	}
	at := scanLog(f, 0, marker, visit)
	if at != int64(len(header)) || seen != 1 {
		t.Fatalf("%d %d", at, seen)
	}
	f.WriteAt([]byte("\n"), int64(len(header)+len(rest)))
	at = scanLog(f, at, marker, visit)
	if seen != 2 || at != int64(len(header)+len(rest)+1) {
		t.Fatal(at, seen)
	}
}

func TestUsageWindowsAndDedupe(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	ts := now.Format(time.RFC3339Nano)
	write := func(sub string, records ...obj) {
		p := filepath.Join(home, sub)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		for _, r := range records {
			enc.Encode(r)
		}
		if e := os.WriteFile(p, b.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
	}
	ai := obj{"type": "assistant", "timestamp": ts, "requestId": "req", "message": obj{"id": "id", "usage": obj{"input_tokens": 2, "output_tokens": 3, "cache_read_input_tokens": 7}}}
	write(".claude/projects/proj/chat.jsonl", ai, ai)
	totals := func(n int) obj {
		return obj{"timestamp": ts, "type": "event_msg", "payload": obj{"type": "token_count", "info": obj{"total_token_usage": obj{"total_tokens": n}}, "rate_limits": obj{"plan_type": "prolite", "primary": obj{"used_percent": 5, "window_minutes": 10080}}}}
	}
	write(".codex/sessions/2026/12/11/rollout-2026-12-11T11-00-00-test.jsonl", obj{"type": "session_meta", "payload": obj{"cwd": "C:\\work\\café"}}, totals(10), totals(14), obj{"type": "event_msg", "payload": obj{"type": "task_complete"}})
	u := usageReader{}
	for i := 0; i < 2; i++ {
		u.scan(home, now)
		c := dict(u.cached["claude"])["today"].(counts)
		if c.Total != 12 || c.Messages != 1 {
			t.Fatal(c)
		}
		x := dict(u.cached["codex"])
		if x["plan"] != "prolite" || x["fiveHour"] != nil || x["weekly"] == nil || dict(x["tokens"])["today"] != int64(14) {
			t.Fatal(x)
		}
		ss := u.cached["sessions"].([]obj)
		if len(ss) != 2 || ss[0]["title"] != "café" || ss[0]["state"] != "yours" {
			t.Fatal(ss)
		}
	}
}

func TestExistingDashboardProbe(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{{"", false}, {"unrelated service", false}, {`{"other":{}}`, false}, {`{"rev":0,"layout":{"hidden":[]}}`, true}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/layout" {
				t.Errorf("path %s", r.URL.Path)
			}
			w.Write([]byte(tc.body))
		}))
		got := existingDashboard(srv.Listener.Addr().(*net.TCPAddr).Port)
		srv.Close()
		if got != tc.want {
			t.Errorf("probe for %q returned %t", tc.body, got)
		}
	}
}

func TestClaudeQuotaResponseIgnoresUnrelatedFields(t *testing.T) {
	var data claudeQuotaResponse
	err := json.Unmarshal([]byte(`{"five_hour":{"utilization":15},"seven_day":{"utilization":80},"new_windows":[{"name":"other"}],"extra_usage":null}`), &data)
	if err != nil || data.FiveHour.Utilization == nil || *data.FiveHour.Utilization != 15 || data.SevenDay.Utilization == nil || *data.SevenDay.Utilization != 80 {
		t.Fatalf("valid quota windows lost: %v", err)
	}
}
