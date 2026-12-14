package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type obj = map[string]any

var kernel = syscall.NewLazyDLL("kernel32.dll")

func env(key, fallback string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return fallback
}
func fetchJSON(client *http.Client, req *http.Request, dst any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(dst)
}

type sensorNode struct {
	Children                       []sensorNode
	SensorId, ImageURL, Type, Text string
	Value, RawValue                any
}
type sensor struct {
	device, key, kind, name, id string
	value                       float64
}

var numberPattern = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
var hardwareImage = regexp.MustCompile(`(?i)/(cpu|nvidia|ati|amd|intel|ram|hdd|nic|mainboard|chip|nvme|ssd)[^/]*\.png$`)
var sensorKey = regexp.MustCompile(`[^a-z0-9]`)

func number(v any) (float64, bool) {
	if n, ok := v.(float64); ok {
		return n, true
	}
	s := numberPattern.FindString(strings.ReplaceAll(fmt.Sprint(v), ",", "."))
	n, e := strconv.ParseFloat(s, 64)
	return n, e == nil
}
func (n *sensorNode) flatten(device string, list *[]sensor) {
	if hardwareImage.MatchString(n.ImageURL) {
		device = n.Text
	}
	parts := strings.Split(n.SensorId, "/")
	if len(parts) >= 4 {
		kind := strings.ToLower(n.Type)
		if kind == "" {
			kind = parts[len(parts)-2]
		}
		v := n.Value
		if kind == "throughput" && n.RawValue != nil {
			v = n.RawValue
		}
		if val, ok := number(v); ok {
			*list = append(*list, sensor{device, strings.Join(parts[:len(parts)-2], "/"), kind, n.Text, n.SensorId, val})
		}
	}
	for i := range n.Children {
		n.Children[i].flatten(device, list)
	}
}
func lookup(ss []sensor, kind string, names ...string) any {
	for _, n := range names {
		for _, s := range ss {
			if s.kind == kind && (s.name == n || n == "*" || strings.HasSuffix(n, "*") && strings.HasPrefix(s.name, strings.TrimSuffix(n, "*"))) {
				return s.value
			}
		}
	}
	return nil
}
func numeric(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}
func float(v any) float64 { n, _ := numeric(v); return n }

type hardwareReader struct {
	idle, total uint64
	seen        map[string]bool
	retry       time.Time
	client      http.Client
}

var processorName = sync.OnceValue(func() string {
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, wide("HARDWARE\\DESCRIPTION\\System\\CentralProcessor\\0"), 0, syscall.KEY_QUERY_VALUE, &key); err == nil {
		defer syscall.RegCloseKey(key)
		var name [256]uint16
		size := uint32(unsafe.Sizeof(name))
		var kind uint32
		if err = syscall.RegQueryValueEx(key, wide("ProcessorNameString"), nil, &kind, (*byte)(unsafe.Pointer(&name[0])), &size); err == nil && kind == syscall.REG_SZ {
			return strings.TrimSpace(syscall.UTF16ToString(name[:]))
		}
	}
	return os.Getenv("PROCESSOR_IDENTIFIER")
})

func (h *hardwareReader) read() obj {
	cpu, gpu, ram := obj{}, obj{}, obj{}
	drives := []obj{}
	out := obj{"source": "os", "cpu": cpu, "gpu": gpu, "ram": ram, "net": nil, "cooling": nil}
	var idle, kernelTime, user uint64
	ok, _, _ := kernel.NewProc("GetSystemTimes").Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&user)))
	total := kernelTime + user
	if ok != 0 && h.total != 0 && total > h.total {
		cpu["load"] = 100 * (1 - float64(idle-h.idle)/float64(total-h.total))
	}
	h.total, h.idle = total, idle
	cpu["name"] = processorName()
	var mem struct {
		Length, Load uint32
		Total, Avail uint64
		Other        [5]uint64
	}
	mem.Length = uint32(unsafe.Sizeof(mem))
	if ok, _, _ := kernel.NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&mem))); ok != 0 {
		ram["total"] = float64(mem.Total) / (1 << 30)
		ram["avail"] = float64(mem.Avail) / (1 << 30)
		ram["used"] = float64(mem.Total-mem.Avail) / (1 << 30)
		ram["load"] = 100 * float64(mem.Total-mem.Avail) / float64(mem.Total)
	}
	if time.Now().After(h.retry) {
		var root sensorNode
		req, e := http.NewRequest("GET", env("LHM_URL", "http://127.0.0.1:8085/data.json"), nil)
		h.client.Timeout = 4 * time.Second
		if e == nil {
			e = fetchJSON(&h.client, req, &root)
		}
		if e != nil {
			out["lhmError"] = e.Error()
			h.retry = time.Now().Add(10 * time.Second)
		} else {
			out["source"] = "lhm"
			var list []sensor
			root.flatten("", &list)
			groups := map[string][]sensor{}
			var keys []string
			fans, temps := []obj{}, []obj{}
			if h.seen == nil {
				h.seen = map[string]bool{}
			}
			for _, s := range list {
				if _, exists := groups[s.key]; !exists {
					keys = append(keys, s.key)
				}
				groups[s.key] = append(groups[s.key], s)
				key := sensorKey.ReplaceAllString(strings.ToLower(s.id), "")
				if len(key) > 40 {
					key = key[:40]
				}
				if s.kind == "fan" && !strings.HasPrefix(s.id, "/gpu-") {
					if s.value > 0 {
						h.seen[s.id] = true
					}
					if h.seen[s.id] {
						fans = append(fans, obj{"key": key, "name": s.name, "rpm": s.value})
					}
				}
				if s.kind == "temperature" && (strings.HasPrefix(s.id, "/lpc/") || strings.HasPrefix(s.id, "/mainboard/") || strings.HasPrefix(s.id, "/motherboard/")) && s.value > 0 && s.value < 150 {
					temps = append(temps, obj{"key": key, "name": s.name, "temp": s.value})
				}
			}
			if len(fans)+len(temps) > 0 {
				out["cooling"] = obj{"fans": fans, "temps": temps}
			}
			best := -1.0
			preferred := false
			nic, _ := regexp.Compile("(?i)" + os.Getenv("NIC"))
			for _, k := range keys {
				s := groups[k]
				family := strings.Split(k, "/")[1]
				get := func(kind string, n ...string) any { return lookup(s, kind, n...) }
				switch family {
				case "amdcpu", "intelcpu":
					cpu["name"] = s[0].device
					if v := get("load", "CPU Total"); v != nil {
						cpu["load"] = v
					}
					cpu["temp"] = get("temperature", "Core (Tctl/Tdie)", "CPU Package", "Core (Tdie)", "Core (Tctl)", "*")
					cpu["power"] = get("power", "Package", "CPU Package")
					cpu["clock"] = get("clock", "Core #*")
					var sum float64
					var count int
					for _, v := range s {
						if v.kind == "clock" && strings.HasPrefix(v.name, "Core #") && strings.HasSuffix(v.name, " (Effective)") && v.value > 0 {
							sum += v.value
							count++
						}
					}
					if count > 0 {
						cpu["clock"] = sum / float64(count)
					}
				case "gpu-nvidia", "gpu-amd", "gpu-intel":
					if !strings.HasSuffix(k, "/0") {
						continue
					}
					gpu["name"] = s[0].device
					gpu["load"] = get("load", "GPU Core")
					gpu["temp"] = get("temperature", "GPU Core")
					gpu["hotspot"] = get("temperature", "GPU Hot Spot")
					gpu["memUsed"] = get("smalldata", "GPU Memory Used")
					gpu["memTotal"] = get("smalldata", "GPU Memory Total")
					gpu["power"] = get("power", "GPU Package", "GPU Power")
					gpu["clock"] = get("clock", "GPU Core")
					for _, v := range s {
						if v.kind == "control" && strings.Contains(strings.ToLower(v.name), "fan") {
							gpu["fan"] = v.value
							break
						}
					}
				case "ram":
					for key, name := range map[string]string{"used": "Memory Used", "avail": "Memory Available", "load": "Memory"} {
						kind := "data"
						if key == "load" {
							kind = "load"
						}
						if v := get(kind, name); v != nil {
							ram[key] = v
						}
					}
				case "hdd", "nvme", "ssd":
					if t := get("temperature", "Temperature", "Composite Temperature", "*"); t != nil {
						drives = append(drives, obj{"name": s[0].device, "temp": t, "used": get("load", "Used Space"), "read": get("throughput", "Read Rate"), "write": get("throughput", "Write Rate")})
					}
				case "nic":
					down, up := get("throughput", "Download Speed"), get("throughput", "Upload Speed")
					if down == nil && up == nil {
						continue
					}
					moved := float(get("data", "Data Downloaded")) + float(get("data", "Data Uploaded"))
					match := os.Getenv("NIC") != "" && nic != nil && nic.MatchString(s[0].device)
					if !preferred && (match || moved > best) {
						out["net"] = obj{"name": s[0].device, "down": down, "up": up}
						best = moved
						preferred = match
					}
				}
			}
		}
	}
	out["drives"] = drives
	if gpu["load"] == nil || gpu["temp"] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw,fan.speed,clocks.gr", "--format=csv,noheader,nounits")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if b, e := cmd.Output(); e == nil {
			fields := strings.Split(strings.Split(string(b), "\n")[0], ",")
			for i, key := range []string{"name", "load", "temp", "memUsed", "memTotal", "power", "fan", "clock"} {
				if i >= len(fields) || gpu[key] != nil {
					continue
				}
				if i == 0 {
					gpu[key] = strings.TrimSpace(fields[i])
				} else if v, ok := number(fields[i]); ok {
					gpu[key] = v
				}
			}
		}
	}
	return out
}
