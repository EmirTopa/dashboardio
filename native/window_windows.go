package main

//go:generate windres -F pe-x86-64 -i dashboard.rc -o dashboard_windows_amd64.syso

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"

	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var shell = syscall.NewLazyDLL("shell32.dll")
var procedures sync.Map

type procKey struct {
	dll  *syscall.LazyDLL
	name string
}

var gdi = syscall.NewLazyDLL("gdi32.dll")

//go:uintptrescapes
func call(d *syscall.LazyDLL, name string, args ...uintptr) uintptr {
	key := procKey{d, name}
	v, ok := procedures.Load(key)
	if !ok {
		v, _ = procedures.LoadOrStore(key, d.NewProc(name))
	}
	r, _, _ := v.(*syscall.LazyProc).Call(args...)
	return r
}
func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

type rect struct{ L, T, R, B int32 }
type point struct{ X, Y int32 }
type monitor struct {
	Size         uint32
	Bounds, Work rect
	Flags        uint32
	Name         [32]uint16
}

func (m monitor) id() string { return syscall.UTF16ToString(m.Name[:]) }

var monitors []monitor
var enumCallback = syscall.NewCallback(func(id, dc, r, data uintptr) uintptr {
	var m monitor
	m.Size = uint32(unsafe.Sizeof(m))
	if call(user, "GetMonitorInfoW", id, uintptr(unsafe.Pointer(&m))) != 0 {
		monitors = append(monitors, m)
	}
	return 1
})

func displays() []monitor {
	monitors = monitors[:0]
	call(user, "EnumDisplayMonitors", 0, 0, enumCallback, 0)
	return monitors
}

type appbar struct {
	Size           uint32
	Window         uintptr
	Callback, Edge uint32
	Area           rect
	Param          uintptr
}
type notifyIcon struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, Mask         uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	Guid                [16]byte
	Balloon             uintptr
}
type windowClass struct {
	Size, Style                   uint32
	Proc                          uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
	SmallIcon                     uintptr
}
type message struct {
	Window  uintptr
	Msg     uint32
	W, L    uintptr
	Time    uint32
	P       point
	Private uint32
}

const (
	appEvent  = 0x8001
	trayEvent = 0x8002
	dataEvent = 0x8003
	dockEvent = 0x8004
)

type packet struct {
	stats       obj
	layout      layout
	err         error
	rev         int64
	foreignPage bool
}
type desktop struct {
	reserved                           rect
	clockBox                           rect
	clockFont                          int
	headerHeight                       int32
	cfg                                settings
	window, taskbar, smallIcon         uintptr
	registered, docking, full, editing bool
	area                               rect
	layout                             layout
	stats                              obj
	motion                             transition
	updates                            updateState
	updatesEnabled                     bool
	err                                string
	hits                               []hit
	drag                               string
	scroll, maxScroll                  int
	service                            *dashboardService
	customDone                         chan struct{}
	nextEnsure                         time.Time
	client                             http.Client
	origin                             string
	mu                                 sync.Mutex
	pending                            packet
	busy                               bool
	history                            map[string][]float64
	fonts                              map[int]uintptr
}

var app desktop
var preview bool

func (a *desktop) bar() appbar {
	b := appbar{Window: a.window, Callback: appEvent}
	b.Size = uint32(unsafe.Sizeof(b))
	return b
}
func (a *desktop) release() {
	if a.registered {
		a.registered = false
		b := a.bar()
		call(shell, "SHAppBarMessage", 1, uintptr(unsafe.Pointer(&b)))
	}
	a.area = rect{}
	a.reserved = rect{}
}

func (a *desktop) dock() {
	if a.docking {
		return
	}
	a.docking = true
	defer func() { a.docking = false }()
	ms := displays()
	var m *monitor
	for i := range ms {
		if a.cfg.Monitor != "" {
			if strings.EqualFold(ms[i].id(), a.cfg.Monitor) {
				m = &ms[i]
				break
			}
		} else if ms[i].Flags&1 == 0 || len(ms) == 1 {
			m = &ms[i]
			break
		}
	}
	if m == nil {
		a.release()
		call(user, "ShowWindow", a.window, 0)
		return
	}
	var num, den int
	fmt.Sscanf(a.cfg.Size, "%d/%d", &num, &den)
	full := num > 0 && den > 0 && num >= den
	a.full = full
	r := m.Work
	z := ^uintptr(1)
	if preview {
		z = ^uintptr(0)
	}
	if !full {
		z = ^uintptr(0)
		b := a.bar()
		if !a.registered {
			a.registered = call(shell, "SHAppBarMessage", 0, uintptr(unsafe.Pointer(&b))) != 0
		}
		edge := map[string]uint32{"top": 1, "right": 2, "bottom": 3}[strings.ToLower(a.cfg.Edge)]
		b.Edge = edge
		b.Area = m.Bounds
		call(shell, "SHAppBarMessage", 2, uintptr(unsafe.Pointer(&b)))
		size := int32(max(a.cfg.Width, 160))
		if num > 0 && den > 0 {
			dim := m.Bounds.R - m.Bounds.L
			if edge%2 == 1 {
				dim = m.Bounds.B - m.Bounds.T
			}
			size = int32(float64(dim)*float64(num)/float64(den) + 0.5)
		}
		switch edge {
		case 0:
			b.Area.R = b.Area.L + size
		case 1:
			b.Area.B = b.Area.T + size
		case 2:
			b.Area.L = b.Area.R - size
		case 3:
			b.Area.T = b.Area.B - size
		}
		if b.Area != a.reserved {
			call(shell, "SHAppBarMessage", 3, uintptr(unsafe.Pointer(&b)))
			a.reserved = b.Area
		}
		r = b.Area
		if edge%2 == 0 {
			r.T = max(r.T, m.Work.T)
			r.B = min(r.B, m.Work.B)
		} else {
			r.L = max(r.L, m.Work.L)
			r.R = min(r.R, m.Work.R)
		}
	} else if a.registered {
		a.release()
	}
	var actual rect
	call(user, "GetWindowRect", a.window, uintptr(unsafe.Pointer(&actual)))
	const exStyleIndex = ^uintptr(19) // GWL_EXSTYLE (-20)
	needsTopmost := preview && call(user, "GetWindowLongPtrW", a.window, exStyleIndex)&8 == 0
	if actual != r || a.area != r || needsTopmost || call(user, "IsWindowVisible", a.window) == 0 {
		a.area = r
		call(user, "SetWindowPos", a.window, z, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), 0x50)
	}
}
func (a *desktop) tray(add bool) {
	n := notifyIcon{Window: a.window, ID: 1, Flags: 7, Callback: trayEvent, Icon: a.smallIcon}
	n.Size = uint32(unsafe.Sizeof(n))
	s, _ := syscall.UTF16FromString("PC Dashboard")
	copy(n.Tip[:], s)
	op := uintptr(2)
	if add {
		op = 0
	}
	call(shell, "Shell_NotifyIconW", op, uintptr(unsafe.Pointer(&n)))
}
func (a *desktop) invalidate() { call(user, "InvalidateRect", a.window, 0, 0) }

// A wildcard port forward can accept TCP while the specific loopback address
// is free. Probe the dashboard API before deciding to reuse a listener.
func existingDashboard(port int) bool {
	probe := http.Client{Timeout: time.Second}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/layout", port), nil)
	var existing struct{ Layout *layout }
	return fetchJSON(&probe, req, &existing) == nil && existing.Layout != nil
}
func (a *desktop) ensureServer(c settings) {
	if existingDashboard(c.ServerPort) {
		return
	}
	if c.ServerScript == "" && c.NodePath == "" {
		service, e := openService(c)
		if e == nil {
			a.service = service
		}
		return
	}
	if a.customDone != nil {
		select {
		case <-a.customDone:
			a.customDone = nil
		default:
			return
		}
	}
	if cmd, e := customServer(c); e == nil {
		done := make(chan struct{})
		a.customDone = done
		go func() { cmd.Wait(); close(done) }()
	}
}
func (a *desktop) poll() {
	if a.busy {
		return
	}
	a.busy = true
	endpoint := a.origin
	hwnd := a.window
	c := a.cfg
	go func() {
		p := packet{}
		if c.StartServer && a.service == nil && time.Now().After(a.nextEnsure) {
			a.nextEnsure = time.Now().Add(15 * time.Second)
			a.ensureServer(c)
		}
		local := false
		if a.service != nil {
			u, _ := url.Parse(endpoint)
			if u != nil && u.Scheme == "http" {
				port := u.Port()
				if port == "" {
					port = "80"
				}
				local = port == strconv.Itoa(a.service.port) && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
			}
		}
		if local {
			p.stats = a.service.snapshot()
			p.layout, p.rev = a.service.readLayout()
		} else {
			req, e := http.NewRequest("GET", endpoint+"/api/stats", nil)
			if e == nil {
				e = fetchJSON(&a.client, req, &p.stats)
				if e == nil && p.stats["hw"] == nil {
					e = fmt.Errorf("URL did not return dashboard stats")
					p.foreignPage = true
				}
				var syntax *json.SyntaxError
				p.foreignPage = p.foreignPage || errors.As(e, &syntax) || (e != nil && e.Error() == "HTTP 404")
			}
			if e == nil {
				req, _ = http.NewRequest("GET", endpoint+"/api/layout", nil)
				var l struct {
					Layout layout
					Rev    int64
				}
				e = fetchJSON(&a.client, req, &l)
				p.layout = l.Layout
				p.rev = l.Rev
			}
			p.err = e
		}

		a.mu.Lock()
		a.pending = p
		a.mu.Unlock()
		call(user, "PostMessageW", hwnd, dataEvent, 0, 0)
	}()
}
func (a *desktop) saveLayout(l layout) {
	// A failed shared-layout write leaves the previous view intact.
	b, _ := json.Marshal(l)
	req, e := http.NewRequest("POST", a.origin+"/api/layout", bytes.NewReader(b))
	if e == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", a.origin)
		var saved struct{ Layout layout }
		e = fetchJSON(&a.client, req, &saved)
		if e == nil {
			a.layout = saved.Layout
		}
	}
	if e != nil {
		a.err = e.Error()
	}
	a.invalidate()
}
func toggle(ids []string, s string) []string {
	out := slices.Clone(ids)
	i := slices.Index(out, s)
	if i < 0 {
		return append(out, s)
	}
	return slices.Delete(out, i, i+1)
}
func (a *desktop) order() []string {
	out := slices.Clone(a.layout.Order)
	for _, k := range cards {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}
func (a *desktop) menu() {
	var pos point
	call(user, "GetCursorPos", uintptr(unsafe.Pointer(&pos)))
	menu := call(user, "CreatePopupMenu")
	defer call(user, "DestroyMenu", menu)
	actions := map[uintptr]func(){}
	id := uintptr(1)
	add := func(m uintptr, label string, on bool, fn func()) {
		flags := uintptr(0)
		if on {
			flags = 8
		}
		call(user, "AppendMenuW", m, flags, id, uintptr(unsafe.Pointer(wide(label))))
		actions[id] = fn
		id++
	}
	sub := func(label string) uintptr {
		m := call(user, "CreatePopupMenu")
		call(user, "AppendMenuW", menu, 16, m, uintptr(unsafe.Pointer(wide(label))))
		return m
	}
	add(menu, "Reload dashboard", false, a.poll)
	if a.updatesEnabled {
		switch {
		case a.updates.downloading:
			add(menu, "Downloading update…", false, func() {})
		case a.updates.result != nil:
			add(menu, "Checking for updates…", false, func() {})
		case a.updates.available.Tag != "":
			add(menu, "Update available · "+a.updates.available.Tag, false, a.updateMenu)
		default:
			add(menu, "Check for updates · "+version, false, func() { a.requestUpdate(true, false) })
		}
	}
	add(menu, "Edit layout", a.editing, func() { a.editing = !a.editing; a.invalidate() })
	add(menu, "Open settings file", false, func() { openPath(filepath.Join(dataDir(), "config.json")) })
	add(menu, "Open browser dashboard", false, func() { openPath(a.cfg.Url) })
	for _, section := range []string{"Size", "Edge", "Monitor"} {

		m := sub(section)
		values := []string{"1/4", "1/3", "1/2", "2/3", "1/1"}
		current := a.cfg.Size
		if section == "Edge" {
			values = []string{"left", "right", "top", "bottom"}
			current = a.cfg.Edge
		}
		if section == "Monitor" {
			values = []string{""}
			current = a.cfg.Monitor
			for _, d := range displays() {
				values = append(values, d.id())
			}
		}
		for _, v := range values {
			label := v
			if label == "" {
				label = "Auto (secondary monitor)"
			}
			add(m, label, v == current, func() {
				switch section {
				case "Edge":
					a.cfg.Edge = v
				case "Monitor":
					a.cfg.Monitor = v

				default:
					a.cfg.Size = v
				}
				a.cfg.save()
				a.dock()
				a.invalidate()
			})
		}
	}
	m := sub("Visible cards")
	for _, k := range cards {
		add(m, titles[k], !slices.Contains(a.layout.Hidden, k), func() { l := a.layout; l.Hidden = toggle(l.Hidden, k); a.saveLayout(l) })
	}
	add(menu, "Exit (free the space)", false, func() { call(user, "DestroyWindow", a.window) })
	call(user, "SetForegroundWindow", a.window)
	selected := call(user, "TrackPopupMenu", menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, a.window, 0)
	if fn := actions[selected]; fn != nil {
		fn()
	}
}
func openPath(s string) {
	call(shell, "ShellExecuteW", 0, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(s))), 0, 0, 1)
}
func proc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	a := &app
	switch msg {
	case 0x112: // WM_SYSCOMMAND: the placement menu owns window movement.
		if w&0xfff0 == 0xf010 || w&0xfff0 == 0xf000 {
			return 0
		} // SC_MOVE, SC_SIZE
	case 0x318: // WM_PRINTCLIENT, used by Windows window previews.
		if w != 0 {
			a.draw(hwnd, w)
		}
		return 0
	case 0x14:
		return 1
	case 0xf:
		a.paint()
		return 0
	case updateEvent:
		a.finishUpdate()
		return 0
	case 0x113:
		if w == updateTimer {
			a.requestUpdate(false, false)
		} else if w == frameTimer {
			if !a.advance(time.Now()) {
				call(user, "KillTimer", hwnd, frameTimer)
			}
			a.invalidate()
		} else if w == 3 {
			if a.clockFont > 0 {
				call(user, "InvalidateRect", hwnd, uintptr(unsafe.Pointer(&a.clockBox)), 0)
			}
		} else if w == 1 {
			a.poll()
		} else {
			a.dock()
		}
		return 0
	case 0x7e, 0x2e0, dockEvent:
		a.dock()
		a.invalidate()
		return 0
	case appEvent:
		if w == 1 && !a.docking {
			call(user, "PostMessageW", hwnd, dockEvent, 0, 0)
		} else if w == 2 && !a.full && !preview {
			fg := call(user, "GetForegroundWindow")
			same := call(user, "MonitorFromWindow", fg, 2) == call(user, "MonitorFromWindow", hwnd, 2)
			z := ^uintptr(0)
			if l != 0 && same {
				z = 1
			}
			call(user, "SetWindowPos", hwnd, z, 0, 0, 0, 0, 0x13)
		}
		return 0
	case trayEvent:
		if l == 0x205 || l == 0x202 {
			a.menu()
		}
		return 0
	case 0x205:
		a.menu()
		return 0
	case 0x20a:
		a.scroll = max(0, min(a.maxScroll, a.scroll-int(int16(w>>16))/3))
		a.invalidate()
		return 0
	case 0x201, 0x202:
		x, y := int(int16(l)), int(int16(l>>16))
		a.click(msg, x, y)
		return 0
	case dataEvent:
		a.mu.Lock()
		p := a.pending
		a.mu.Unlock()
		a.busy = false
		if p.err != nil {
			a.err = p.err.Error()
			if p.foreignPage {
				local := fmt.Sprintf("http://127.0.0.1:%d", a.cfg.ServerPort)
				if u, e := url.Parse(a.origin); e == nil && u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback() && a.origin != local {
					openPath(a.cfg.Url)
					a.origin = local
				}
			}
		} else {
			a.err = ""
			a.updateMetrics(p.stats)
			if !a.editing || a.layout.Order == nil {
				a.layout = p.layout
			}
		}
		a.invalidate()
		return 0
	case 0x10:
		call(user, "DestroyWindow", hwnd)
		return 0
	case 2:
		a.release()
		a.tray(false)
		for _, f := range a.fonts {
			call(gdi, "DeleteObject", f)
		}
		call(user, "PostQuitMessage", 0)
		return 0
	}
	if uint32(a.taskbar) == msg && msg != 0 {
		a.registered = false
		a.reserved = rect{}
		a.area = rect{}
		a.tray(true)
		a.dock()
		return 0
	}
	return call(user, "DefWindowProcW", hwnd, uintptr(msg), w, l)
}
func main() {
	if len(os.Args) == 4 && os.Args[1] == "--watch-update" {
		if err := watchUpdate(os.Args[2:]); err != nil {
			logError(err)
		}
		return
	}
	// A desktop sampler needs little parallelism. Keep its allocation headroom
	// small even on a workstation with many logical processors.
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(1)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(7 << 20)
	}
	runtime.LockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--serve" {
		c := settings{ServerPort: 8787}
		c.ServerPort, _ = strconv.Atoi(env("PORT", "8787"))
		ln, e := openService(c)
		if e != nil {
			panic(e)
		}
		fmt.Println("pc-dashboard on http://" + net.JoinHostPort(ln.host, strconv.Itoa(ln.port)))
		select {}
	}
	preview = len(os.Args) == 2 && os.Args[1] == "--preview"
	mutexName := "Local\\PcDashboardAppBar"
	if preview {
		mutexName += "Preview"
	}
	mutex, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide(mutexName))))
	if mutex == 0 || err == syscall.Errno(183) {
		return
	}
	defer call(kernel, "CloseHandle", mutex)
	app.cfg = loadSettings()
	if preview {
		c := app.cfg
		c.ServerPort = 0
		listener, err := openService(c)
		if err != nil {
			return
		}
		app.service = listener
		app.cfg.Url = "http://127.0.0.1:" + strconv.Itoa(listener.port) + "/?embed=1"
		app.cfg.StartServer = false
		app.cfg.readOnly = true
	}
	u, e := url.Parse(app.cfg.Url)
	if !preview && e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Path != "" && u.Path != "/" && u.Path != "/index.html" {
		openPath(app.cfg.Url)
		u, _ = url.Parse(fmt.Sprintf("http://127.0.0.1:%d", app.cfg.ServerPort))
	}
	if e == nil && (u.Scheme == "http" || u.Scheme == "https") {
		app.origin = u.Scheme + "://" + u.Host
	}
	app.client.Timeout = 15 * time.Second
	app.fonts = map[int]uintptr{}
	app.history = map[string][]float64{}
	call(user, "SetProcessDpiAwarenessContext", ^uintptr(3))
	instance := call(kernel, "GetModuleHandleW", 0)
	name := wide("DashboardioNative")
	wc := windowClass{Instance: instance, Name: name, Proc: syscall.NewCallback(proc), Cursor: call(user, "LoadCursorW", 0, 32512)}
	const dashboardIcon = 1 // dashboard.rc
	wc.Icon = call(user, "LoadIconW", instance, dashboardIcon)
	// Load the small frame at the system tray size. Windows owns LR_SHARED handles.
	width := call(user, "GetSystemMetrics", 49)  // SM_CXSMICON
	height := call(user, "GetSystemMetrics", 50) // SM_CYSMICON
	wc.SmallIcon = call(user, "LoadImageW", instance, dashboardIcon, 1, width, height, 0x8000)
	app.smallIcon = wc.SmallIcon
	wc.Size = uint32(unsafe.Sizeof(wc))
	if call(user, "RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return
	}
	exStyle := uintptr(0x08000080)
	if preview {
		exStyle = 0x40008 // WS_EX_APPWINDOW | WS_EX_TOPMOST
	}
	app.window = call(user, "CreateWindowExW", exStyle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(wide("PC Dashboard"))), 0x80000000, 0, 0, 1, 1, 0, 0, instance, 0)
	if app.window == 0 {
		return
	}
	app.taskbar = call(user, "RegisterWindowMessageW", uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	app.tray(true)
	app.dock()
	app.poll()
	app.startUpdates()
	call(user, "SetTimer", app.window, 3, 1000, 0)
	call(user, "SetTimer", app.window, 1, 2000, 0)
	call(user, "SetTimer", app.window, 2, 5000, 0)
	var m message
	for {
		n := int32(call(user, "GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if n <= 0 {
			break
		}
		call(user, "TranslateMessage", uintptr(unsafe.Pointer(&m)))
		call(user, "DispatchMessageW", uintptr(unsafe.Pointer(&m)))
	}
}
