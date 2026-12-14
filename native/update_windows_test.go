package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"dashboardio/native/internal/release"
)

type updateTransport func(*http.Request) (*http.Response, error)

func (fn updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestVerifiedUpdate(t *testing.T) {
	if len(release.PublicKey()) != ed25519.PublicKeySize {
		t.Fatal("missing release public key")
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const payload = "test installer"
	m := release.Manifest{Tag: "v1.10.0", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, m.Message()))
	for _, tc := range []struct {
		current string
		newer   bool
	}{{"v1.9.12", true}, {"v1.10.0", false}, {"v2.0.0", false}} {
		if newer, err := m.Verify(pub, tc.current); err != nil || newer != tc.newer {
			t.Fatal(tc, err)
		}
	}
	for _, tag := range []string{"v1.11.0", "v2.0.0-rc.1", "v1.01.1", "v65536.0.0", "../../other"} {
		bad := m
		bad.Tag = tag
		if _, err := bad.Verify(pub, "v1.0.0"); err == nil {
			t.Fatal("accepted altered version", tag)
		}
	}
	bad := m
	bad.SHA256 = strings.Repeat("0", 64)
	if _, err := bad.Verify(pub, "v1.0.0"); err == nil {
		t.Fatal("accepted altered checksum")
	}
	data, _ := json.Marshal(m)
	content := payload
	client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
		v := content
		switch r.URL.String() {
		case releasesURL + "latest/download/dashboardio-update.json":
			v = string(data)
		case releasesURL + "download/v1.10.0/Dashboardio-Setup.exe":
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(v))}, nil
	})}
	if _, err := latestUpdate(client, "v1.0.0", release.PublicKey()); err == nil {
		t.Fatal("accepted manifest signed by another key")
	}
	if got, err := latestUpdate(client, "v1.10.0", pub); err != nil || got.Tag != "" {
		t.Fatal("current version offered again")
	}
	verified, err := latestUpdate(client, "v1.0.0", pub)
	if err != nil || verified != m {
		t.Fatal("expected trusted update", err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := call(user, "CreateWindowExW", 0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0x80000000, 0, 0, 640, 1032, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("create test window")
	}
	defer call(user, "DestroyWindow", hwnd)
	dc := call(user, "GetDC", hwnd)
	defer call(user, "ReleaseDC", hwnd, dc)
	a := desktop{window: hwnd, fonts: map[int]uintptr{}}
	defer func() {
		for _, font := range a.fonts {
			call(gdi, "DeleteObject", font)
		}
	}()
	a.updates.result = make(chan updateResult, 1)
	a.updates.result <- updateResult{manifest: verified}

	a.finishUpdate()
	if a.updates.available != verified || a.updates.downloading || a.updates.result != nil {
		t.Fatal("update must wait for confirmation")
	}
	for _, width := range []uintptr{640, 160} {
		call(user, "SetWindowPos", hwnd, 0, 0, 0, width, 1032, 0x16)
		for _, later := range []bool{false, true} {
			a.updates.later = later
			a.draw(hwnd, dc)
			found := false
			for _, h := range a.hits {
				if h.action == "update" && h.box.R > h.box.L && h.box.R <= int32(width) {
					found = true
				}
			}
			if found == later {
				t.Fatal("unexpected update action visibility", width, later)
			}
		}
	}
	dir := t.TempDir()
	content = "tampered"
	if _, err := downloadUpdate(client, m, dir); err == nil {
		t.Fatal("accepted wrong payload")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal("left failed download on disk")
	}
	content = payload
	path, err := downloadUpdate(client, a.updates.available, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != payload {
		t.Fatal("wrong installer bytes")
	}
}
