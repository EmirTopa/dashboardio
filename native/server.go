package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var cards = []string{"cpu", "gpu", "ram", "net", "cool", "claude", "codex", "sessions"}
var itemID = regexp.MustCompile(`^[a-z]+\.[a-z0-9]+$`)

type layout struct {
	Order  []string `json:"order"`
	Hidden []string `json:"hidden"`
	Items  []string `json:"hiddenItems"`
}

func filterIDs(ids []string, ok func(string) bool, unique bool) []string {
	a := []string{}
	for _, id := range ids {
		if len(a) == 64 {
			break
		}
		if ok(id) && (!unique || !slices.Contains(a, id)) {
			a = append(a, id)
		}
	}
	return a
}
func (l layout) clean() layout {
	known := func(s string) bool { return slices.Contains(cards, s) }
	return layout{filterIDs(l.Order, known, true), filterIDs(l.Hidden, known, false), filterIDs(l.Items, itemID.MatchString, false)}
}
func dataDir() string    { return filepath.Join(os.Getenv("LOCALAPPDATA"), "PcDashboard") }
func layoutFile() string { return env("LAYOUT_FILE", filepath.Join(dataDir(), "layout.json")) }
func revision(path string) int64 {
	if s, e := os.Stat(path); e == nil {
		return s.ModTime().Round(time.Millisecond).UnixMilli()
	}
	return 0
}
func saveJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".dashboard-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	c := f.Close()
	if e != nil {
		return e
	}
	if c != nil {
		return c
	}
	return os.Rename(f.Name(), path)
}

type settings struct {
	Url, Size, Edge, Monitor, NodePath, ServerScript string
	Width, ServerPort                                int
	StartServer                                      bool
	readOnly                                         bool
}

// Keep comments and trailing commas supported in the hand-edited settings file.
func configJSON(b []byte) []byte {
	out := make([]byte, 0, len(b))
	quoted, escaped := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if quoted {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
		}
		if c == '/' && i+1 < len(b) {
			switch b[i+1] {
			case '/':
				for i < len(b) && b[i] != '\n' {
					i++
				}
				out = append(out, ' ')
				continue
			case '*':
				end := bytes.Index(b[i+2:], []byte("*/"))
				if end < 0 {
					return nil
				}
				i += end + 3
				out = append(out, ' ')
				continue
			}
		}
		if c == ']' || c == '}' {
			j := len(out) - 1
			for j >= 0 && strings.ContainsRune(" \t\r\n", rune(out[j])) {
				j--
			}
			if j >= 0 && out[j] == ',' {
				out = out[:j]
			}
		}
		out = append(out, c)
	}
	return out
}
func loadSettings() settings {
	base := settings{Url: "http://127.0.0.1:8787/?embed=1", Size: "1/3", Width: 640, Edge: "left", ServerPort: 8787, StartServer: true}
	path := filepath.Join(dataDir(), "config.json")
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		saveJSON(path, base)
		return base
	}
	cfg := base
	if e != nil || bytes.Equal(bytes.TrimSpace(b), []byte("null")) || json.Unmarshal(configJSON(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})), &cfg) != nil {
		logError(fmt.Errorf("reading %s: invalid or unreadable settings; using defaults", path))
		base.readOnly = true
		return base
	}
	return cfg
}
func (c settings) save() {
	if !c.readOnly {
		if e := saveJSON(filepath.Join(dataDir(), "config.json"), c); e != nil {
			logError(e)
		}
	}
}
func logError(e error) {
	if e == nil {
		return
	}
	os.MkdirAll(dataDir(), 0700)
	f, err := os.OpenFile(filepath.Join(dataDir(), "error.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err == nil {
		defer f.Close()
		fmt.Fprintln(f, time.Now().Format(time.RFC3339), e)
	}
}
func birthTime(i os.FileInfo) any {
	if s, ok := i.Sys().(*syscall.Win32FileAttributeData); ok {
		return s.CreationTime.Nanoseconds() / 1e6
	}
	return nil
}

type dashboardService struct {
	mu       sync.Mutex
	hw       hardwareReader
	usage    usageReader
	last     time.Time
	stats    obj
	page     string
	host     string
	port     int
	layoutMu sync.Mutex
}

func (s *dashboardService) snapshot() obj {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.last) < time.Second {
		return s.stats
	}
	now := time.Now()
	h := s.hw.read()
	v := s.usage.read(now)
	host, _ := os.Hostname()
	ticks, _, _ := kernel.NewProc("GetTickCount64").Call()
	v["hw"] = h
	v["host"] = host
	v["uptime"] = uint64(ticks) / 1000
	v["time"] = now.UnixMilli()
	v["ui"] = revision(s.page)
	v["layoutRev"] = revision(layoutFile())
	s.stats = v
	s.last = time.Now()
	return v
}
func (s *dashboardService) allowed(r *http.Request) bool {
	name, p, e := net.SplitHostPort(r.Host)
	if e != nil {
		if s.port != 80 {
			return false
		}
		name = r.Host
		p = "80"
	}
	if p != strconv.Itoa(s.port) {
		return false
	}
	name = strings.ToLower(name)
	if name == "localhost" || name == "127.0.0.1" || name == "::1" || name == s.host && s.host != "0.0.0.0" && s.host != "::" {
		return true
	}
	if s.host == "localhost" || s.host == "127.0.0.1" || s.host == "::1" {
		return false
	}
	if s.host == "0.0.0.0" || s.host == "::" {
		local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if local != nil {
			addr, _, _ := net.SplitHostPort(local.String())
			if addr == name {
				return true
			}
		}
	}
	for _, h := range strings.Split(os.Getenv("ALLOWED_HOSTS"), ",") {
		if h != "" && strings.EqualFold(strings.Trim(strings.TrimSpace(h), "[]"), name) {
			return true
		}
	}
	return false
}
func (s *dashboardService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.allowed(r) {
		w.WriteHeader(403)
		return
	}
	route := r.URL.EscapedPath()
	jsonReply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(v)
	}
	if route == "/api/layout" && r.Method == "POST" {
		o := r.Header.Values("Origin")
		site := r.Header.Get("Sec-Fetch-Site")
		if len(o) != 1 || !strings.EqualFold(o[0], "http://"+r.Host) || site != "" && site != "same-origin" || !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
			w.WriteHeader(403)
			return
		}
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		var l layout
		if e != nil || json.Unmarshal(b, &l) != nil {
			w.WriteHeader(400)
			return
		}
		l = l.clean()
		s.layoutMu.Lock()
		defer s.layoutMu.Unlock()
		if saveJSON(layoutFile(), l) != nil {
			w.WriteHeader(500)
			return
		}
		jsonReply(obj{"layout": l, "rev": revision(layoutFile())})
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	switch route {
	case "/api/stats":
		jsonReply(s.snapshot())
	case "/api/layout":
		l, rev := s.readLayout()
		jsonReply(obj{"rev": rev, "layout": l})
	case "/", "/index.html":
		resolved, e := filepath.EvalSymlinks(s.page)
		if e != nil || !strings.EqualFold(filepath.Clean(resolved), filepath.Clean(s.page)) {
			w.WriteHeader(404)
			return
		}
		b, e := os.ReadFile(s.page)
		if e != nil {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	default:
		w.WriteHeader(404)
	}
}
func (s *dashboardService) readLayout() (layout, int64) {
	s.layoutMu.Lock()
	defer s.layoutMu.Unlock()
	b, _ := os.ReadFile(layoutFile())
	var l layout
	json.Unmarshal(b, &l)
	return l.clean(), revision(layoutFile())
}
func openService(cfg settings) (*dashboardService, error) {
	host := env("HOST", "127.0.0.1")
	ln, e := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(cfg.ServerPort)))
	if e != nil {
		return nil, e
	}
	exe, _ := os.Executable()
	s := &dashboardService{host: strings.ToLower(host), port: ln.Addr().(*net.TCPAddr).Port, page: filepath.Join(filepath.Dir(exe), "server", "public", "index.html")}
	srv := http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go srv.Serve(ln)
	return s, nil
}
func customServer(c settings) (*exec.Cmd, error) {
	node := env("ProgramFiles", "C:\\Program Files") + "\\nodejs\\node.exe"
	if p, e := exec.LookPath("node.exe"); e == nil {
		node = p
	}
	if c.NodePath != "" {
		node = c.NodePath
	}
	script := c.ServerScript
	if script == "" {
		exe, _ := os.Executable()
		script = filepath.Join(filepath.Dir(exe), "server", "server.js")
	}
	cmd := exec.Command(node, script)
	cmd.Dir = filepath.Dir(script)
	cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", c.ServerPort))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, cmd.Start()
}
