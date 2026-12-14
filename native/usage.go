package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

type counts struct {
	Input    int64 `json:"input"`
	Output   int64 `json:"output"`
	CacheW   int64 `json:"cacheW"`
	CacheR   int64 `json:"cacheR"`
	Messages int64 `json:"messages"`
	Total    int64 `json:"total"`
}

func (c *counts) add(v counts) {
	c.Input += v.Input
	c.Output += v.Output
	c.CacheW += v.CacheW
	c.CacheR += v.CacheR
	c.Messages += v.Messages
	c.Total += v.Total
}

type quotas struct {
	ID                 string `json:"limit_id"`
	Plan               string `json:"plan_type"`
	Primary, Secondary *struct {
		Used   *float64 `json:"used_percent"`
		Window int64    `json:"window_minutes"`
		Reset  int64    `json:"resets_at"`
	}
}
type entry struct {
	Type, Timestamp, Cwd, Slug, CustomTitle, RequestId string
	IsSidechain                                        bool
	Payload                                            struct {
		Type, Cwd string
		Info      *struct {
			Usage struct {
				Total int64 `json:"total_tokens"`
			} `json:"total_token_usage"`
		}
		Limits *quotas `json:"rate_limits"`
	}
	Message *struct {
		ID      string
		Stop    string `json:"stop_reason"`
		Content json.RawMessage
		Usage   *struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
			Write  int64 `json:"cache_creation_input_tokens"`
			Read   int64 `json:"cache_read_input_tokens"`
		}
	}
}
type event struct {
	at     time.Time
	tokens int64
}
type logState struct {
	created       any
	offset, total int64
	events        []event
	limits        *quotas
	limitsAt      time.Time
	folder        string
	session       obj
	mtime         time.Time
	size          int64
}
type usageReader struct {
	files    map[string]*logState
	messages map[string]struct {
		at time.Time
		counts
	}
	cached    obj
	next      time.Time
	mu        sync.Mutex
	limits    obj
	problem   string
	fetching  bool
	lastFetch time.Time
}

func parsedTime(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t }

// Inspect blocks for a relevant field before decoding the record. Large image/tool
// lines can span blocks. Only offsets and a short marker overlap survive each read.
func scanLog(f *os.File, start int64, marker []byte, visit func(*entry)) int64 {
	if _, e := f.Seek(start, 0); e != nil {
		return start
	}
	r := bufio.NewReaderSize(f, 32<<10)
	pos, lineStart := start, start
	found := false
	var overlap []byte
	for {
		part, e := r.ReadSlice('\n')
		pos += int64(len(part))
		if !found {
			found = bytes.Contains(part, marker)
			if !found && len(overlap) > 0 {
				n := min(len(part), len(marker)-1)
				found = bytes.Contains(append(overlap, part[:n]...), marker)
			}
		}
		if e == bufio.ErrBufferFull {
			n := min(len(part), len(marker)-1)
			overlap = append(overlap[:0], part[len(part)-n:]...)
			continue
		}
		if e != nil {
			return lineStart
		}
		if found || lineStart == 0 {
			var v entry
			var err error
			if int64(len(part)) == pos-lineStart {
				err = json.Unmarshal(part, &v)
			} else {
				err = json.NewDecoder(io.NewSectionReader(f, lineStart, pos-lineStart)).Decode(&v)
			}
			if err == nil {
				visit(&v)
			}
		}
		lineStart = pos
		found = false
		overlap = overlap[:0]
	}
}
func tailSession(f *os.File, size int64, codex bool, folder string) obj {
	limit := int64(512 << 10)
	if codex {
		limit /= 2
	}
	start := max(int64(0), size-limit)
	b := make([]byte, size-start)
	n, _ := f.ReadAt(b, start)
	b = b[:n]
	if start > 0 {
		_, b, _ = bytes.Cut(b, []byte("\n"))
	}
	session := obj{"title": "session", "folder": "", "kind": "working", "agents": 0}
	if folder != "" {
		session["title"] = folder
	}
	var slug, title string
	valid := codex
	for len(b) > 0 {
		var l []byte
		l, b, _ = bytes.Cut(b, []byte("\n"))
		var v entry
		if json.Unmarshal(l, &v) != nil {
			continue
		}
		if codex {
			if v.Type == "event_msg" {
				switch v.Payload.Type {
				case "task_complete", "turn_aborted":
					session["kind"] = "done"
				case "task_started":
					session["kind"] = "tool"
				}
			}
			continue
		}
		if v.CustomTitle != "" && v.Type == "custom-title" {
			title = v.CustomTitle
		}
		if v.Slug != "" {
			slug = v.Slug
		}
		if v.Cwd != "" {
			session["folder"] = filepath.Base(v.Cwd)
		}
		if (v.Type == "user" || v.Type == "assistant") && !v.IsSidechain && v.Message != nil {
			valid = true
			session["kind"] = "working"
			if v.Type == "assistant" {
				var blocks []struct{ Type string }
				json.Unmarshal(v.Message.Content, &blocks)
				if v.Message.Stop != "" {
					session["kind"] = "done"
				}
				for _, c := range blocks {
					if c.Type == "tool_use" {
						session["kind"] = "tool"
						break
					}
				}
			}
		}
	}
	if !valid {
		return nil
	}
	if title != "" {
		session["title"] = title
	} else if slug != "" {
		session["title"] = slug
	}
	return session
}
func (u *usageReader) read(now time.Time) obj {
	home, _ := os.UserHomeDir()
	u.refreshLimits(home, now)
	if now.After(u.next) {
		cold := u.files == nil
		u.scan(home, now)
		if cold {
			debug.FreeOSMemory()
		} // Return transient buffers after the initial history scan.
		u.next = now.Add(5 * time.Second)
	}
	result := obj{}
	for k, v := range u.cached {
		result[k] = v
	}
	u.mu.Lock()
	result["claude"] = obj{"tokens": result["claude"], "limits": u.limits, "limitsError": u.problem}
	u.mu.Unlock()
	return result
}
func (u *usageReader) scan(home string, now time.Time) {
	if u.files == nil {
		u.files = map[string]*logState{}
		u.messages = map[string]struct {
			at time.Time
			counts
		}{}
	}
	cutoff := now.Add(-8 * 24 * time.Hour)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	five := now.Add(-5 * time.Hour)
	week := now.Add(-7 * 24 * time.Hour)
	seen := map[string]bool{}
	sessions := []obj{}
	for _, tool := range []string{"claude", "codex"} {
		codex := tool == "codex"
		dir := "projects"
		marker := []byte("\"usage\"")
		if codex {
			dir = "sessions"
			marker = []byte("\"token_count\"")
		}
		root := filepath.Join(home, "."+tool, dir)
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") || codex && !strings.HasPrefix(d.Name(), "rollout-") {
				return nil
			}
			st, e := d.Info()
			if e != nil || st.ModTime().Before(cutoff) {
				return nil
			}
			seen[path] = true
			s := u.files[path]
			if s == nil || st.Size() < s.size || (s.size == st.Size() && !s.mtime.Equal(st.ModTime())) || s.created != birthTime(st) {
				s = &logState{created: birthTime(st)}
				u.files[path] = s
			}
			if s.size != st.Size() || !s.mtime.Equal(st.ModTime()) {
				f, e := os.Open(path)
				if e != nil {
					return nil
				}
				defer f.Close()
				s.offset = scanLog(f, s.offset, marker, func(v *entry) {
					t := parsedTime(v.Timestamp)
					if codex {
						if v.Payload.Cwd != "" && s.folder == "" {
							s.folder = filepath.Base(v.Payload.Cwd)
						}
						if v.Payload.Type != "token_count" {
							return
						}
						if info := v.Payload.Info; info != nil && info.Usage.Total > s.total {
							if !t.Before(week) {
								s.events = append(s.events, event{t, info.Usage.Total - s.total})
							}
							s.total = info.Usage.Total
						}
						q := v.Payload.Limits
						if q != nil && (q.ID == "" || q.ID == "codex") && (q.Plan != "" || q.Primary != nil || q.Secondary != nil) && !t.Before(s.limitsAt) {
							s.limits = q
							s.limitsAt = t
						}
						return
					}
					if v.Type == "assistant" && v.Message != nil && v.Message.Usage != nil && !t.Before(cutoff) {
						a := v.Message.Usage
						c := counts{a.Input, a.Output, a.Write, a.Read, 1, a.Input + a.Output + a.Write + a.Read}
						u.messages[v.Message.ID+":"+v.RequestId] = struct {
							at time.Time
							counts
						}{t, c}
					}
				})
				s.session = nil
				if now.Sub(st.ModTime()) < time.Hour {
					rel, _ := filepath.Rel(root, path)
					if codex || strings.Count(rel, string(os.PathSeparator)) <= 1 {
						s.session = tailSession(f, st.Size(), codex, s.folder)
					}
				}
				s.size = st.Size()
				s.mtime = st.ModTime()
			}
			if s.session != nil && now.Sub(st.ModTime()) < time.Hour {
				row := obj{}
				for k, v := range s.session {
					if k != "kind" {
						row[k] = v
					}
				}
				idle := now.Sub(st.ModTime())
				state := "working"
				switch {
				case s.session["kind"] == "done":
					state = "yours"
				case idle > 10*time.Minute:
					state = "idle"
				case s.session["kind"] == "tool" && idle > 90*time.Second:
					state = "blocked"
				}
				row["state"] = state
				row["tool"] = tool
				row["lastAt"] = st.ModTime().UnixMilli()
				row["since"] = nil
				if codex && len(d.Name()) >= 27 {
					if t, e := time.ParseInLocation("2006-01-02T15-04-05", d.Name()[8:27], time.Local); e == nil {
						row["since"] = t.UnixMilli()
					}
				} else if !codex {
					row["since"] = birthTime(st)
					agents, _ := os.ReadDir(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents"))
					n := 0
					for _, a := range agents {
						if i, e := a.Info(); e == nil && now.Sub(i.ModTime()) < time.Minute {
							n++
						}
					}
					row["agents"] = n
				}
				sessions = append(sessions, row)
			}
			return nil
		})
	}
	var dayC, fiveC, weekC counts
	for k, e := range u.messages {
		if e.at.Before(cutoff) {
			delete(u.messages, k)
			continue
		}
		if !e.at.Before(today) {
			dayC.add(e.counts)
		}
		if !e.at.Before(five) {
			fiveC.add(e.counts)
		}
		if !e.at.Before(week) {
			weekC.add(e.counts)
		}
	}
	var dayT, fiveT, weekT int64
	var latest *logState
	for k, s := range u.files {
		if !seen[k] {
			delete(u.files, k)
			continue
		}
		if s.limits != nil && (latest == nil || s.limitsAt.After(latest.limitsAt)) {
			latest = s
		}
		keep := s.events[:0]
		for _, e := range s.events {
			if e.at.Before(week) {
				continue
			}
			keep = append(keep, e)
			weekT += e.tokens
			if !e.at.Before(today) {
				dayT += e.tokens
			}
			if !e.at.Before(five) {
				fiveT += e.tokens
			}
		}
		s.events = keep
	}
	cx := obj{"plan": nil, "limitsAt": nil, "fiveHour": nil, "weekly": nil, "tokens": obj{"today": dayT, "fiveHour": fiveT, "week": weekT}}
	windows := []obj{}
	if latest != nil {
		q := latest.limits
		if q.Plan != "" {
			cx["plan"] = q.Plan
		}
		cx["limitsAt"] = latest.limitsAt.UnixMilli()
		for _, primary := range []bool{true, false} {
			w := q.Primary
			if !primary {
				w = q.Secondary
			}
			if w == nil || w.Used == nil {
				continue
			}
			win := obj{"pct": *w.Used, "windowMinutes": w.Window, "reset": false, "resetsAt": nil}
			if w.Reset != 0 {
				win["resetsAt"] = w.Reset * 1000
				if w.Reset < now.Unix() {
					win["pct"] = nil
					win["reset"] = true
				}
			}
			windows = append(windows, win)
			if w.Window == 300 && cx["fiveHour"] == nil {
				cx["fiveHour"] = win
			}
			if w.Window == 10080 && cx["weekly"] == nil {
				cx["weekly"] = win
			}
		}
	}
	cx["windows"] = windows
	rank := map[any]int{"blocked": 0, "yours": 1, "working": 2, "idle": 3}
	sort.SliceStable(sessions, func(i, j int) bool {
		a, b := sessions[i], sessions[j]
		if a["state"] != b["state"] {
			return rank[a["state"]] < rank[b["state"]]
		}
		return a["lastAt"].(int64) > b["lastAt"].(int64)
	})
	u.cached = obj{"sessions": sessions, "codex": cx, "claude": obj{"today": dayC, "fiveHour": fiveC, "week": weekC}}
}
func (u *usageReader) refreshLimits(home string, now time.Time) {
	u.mu.Lock()
	if u.fetching || now.Sub(u.lastFetch) < time.Minute {
		u.mu.Unlock()
		return
	}
	u.fetching = true
	u.lastFetch = now
	u.mu.Unlock()
	go func() {
		data, problem := claudeLimits(home)
		u.mu.Lock()
		defer u.mu.Unlock()
		if data != nil {
			u.limits = data
		}
		u.problem = problem
		u.fetching = false
	}()
}

type claudeQuotaWindow struct {
	Utilization *float64
	ResetsAt    string `json:"resets_at"`
	Enabled     bool   `json:"is_enabled"`
}
type claudeQuotaResponse struct {
	FiveHour claudeQuotaWindow `json:"five_hour"`
	SevenDay claudeQuotaWindow `json:"seven_day"`
	Opus     claudeQuotaWindow `json:"seven_day_opus"`
	Sonnet   claudeQuotaWindow `json:"seven_day_sonnet"`
	Extra    claudeQuotaWindow `json:"extra_usage"`
}

func claudeLimits(home string) (obj, string) {
	b, e := os.ReadFile(filepath.Join(home, ".claude", ".credentials.json"))
	var auth struct {
		ClaudeAiOauth struct {
			AccessToken string
			ExpiresAt   int64
		}
	}
	if e != nil || json.Unmarshal(b, &auth) != nil {
		return nil, "no credentials file"
	}
	token := auth.ClaudeAiOauth
	if token.AccessToken == "" {
		return nil, "no token"
	}
	if token.ExpiresAt > 0 && token.ExpiresAt < time.Now().UnixMilli() {
		return nil, "limits: login stale, run `claude` in a terminal"
	}
	req, _ := http.NewRequest("GET", "https://api.anthropic.com/api/oauth/usage", nil)
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", env("CLAUDE_USER_AGENT", "claude-code/2.1.34"))
	var data claudeQuotaResponse
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if e := fetchJSON(&client, req, &data); e != nil {
		if e.Error() == "HTTP 401" {
			return nil, "limits: login stale, run `claude` in a terminal"
		}
		return nil, "limits unavailable: " + e.Error()
	}
	out := obj{"fetchedAt": time.Now().UnixMilli(), "extra": nil}
	for key, v := range map[string]claudeQuotaWindow{"fiveHour": data.FiveHour, "sevenDay": data.SevenDay, "sevenDayOpus": data.Opus, "sevenDaySonnet": data.Sonnet} {
		out[key] = nil
		if v.Utilization != nil {
			w := obj{"pct": *v.Utilization, "resetsAt": nil}
			if t := parsedTime(v.ResetsAt); !t.IsZero() {
				w["resetsAt"] = t.UnixMilli()
			}
			out[key] = w
		}
	}
	if v := data.Extra; v.Enabled {
		out["extra"] = obj{"pct": v.Utilization}
	}
	return out, ""
}
