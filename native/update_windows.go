package main

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"dashboardio/native/internal/release"
)

var version = "dev" // injected by scripts/build.ps1

const (
	updateEvent = 0x8005
	updateTimer = 5
	releasesURL = "https://github.com/EmirTopa/dashboardio/releases/"
)

var updateClient = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 8 {
		return errors.New("unsafe update redirect")
	}
	return nil
}}

type updateResult struct {
	manifest  release.Manifest
	installer string
	err       error
}
type updateState struct {
	result                     chan updateResult
	available                  release.Manifest
	manual, downloading, later bool
}

func fetchUpdate(client *http.Client, url string) (io.ReadCloser, error) {
	res, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound && strings.HasSuffix(url, "/dashboardio-update.json") {
			return nil, errors.New("the latest release has no signed update manifest yet")
		}
		return nil, fmt.Errorf("GitHub returned %s", res.Status)
	}
	return res.Body, nil
}

func latestUpdate(client *http.Client, current string, key ed25519.PublicKey) (release.Manifest, error) {
	var m release.Manifest
	body, err := fetchUpdate(client, releasesURL+"latest/download/dashboardio-update.json")
	if err != nil {
		return m, err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, 8193))
	if err != nil || len(b) > 8192 || json.Unmarshal(b, &m) != nil {
		return release.Manifest{}, errors.New("unreadable update manifest")
	}
	newer, err := m.Verify(key, current)
	if !newer {
		return release.Manifest{}, err
	}
	return m, nil
}

func downloadUpdate(client *http.Client, m release.Manifest, dir string) (string, error) {
	body, err := fetchUpdate(client, releasesURL+"download/"+m.Tag+"/"+release.Installer)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "Dashboardio-*.exe")
	if err != nil {
		return "", err
	}
	hash, err := release.CopyHash(file, body)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && hash != m.SHA256 {
		err = errors.New("installer checksum mismatch")
	}
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func updateDir() string { return filepath.Join(dataDir(), "Updates") }

func (a *desktop) updateNotice(text string) {
	call(user, "MessageBoxW", a.window, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("Dashboardio "+version))), 0x40)
}

func (a *desktop) requestUpdate(manual, download bool) {
	u := &a.updates
	if u.result != nil || preview || version == "dev" {
		return
	}
	m := u.available
	if download && m.Tag == "" {
		return
	}
	u.manual, u.downloading = manual, download
	result := make(chan updateResult, 1)
	u.result = result
	hwnd := a.window
	a.invalidate()
	go func() {
		var r updateResult
		if download {
			r.manifest = m
			r.installer, r.err = downloadUpdate(updateClient, m, updateDir())
		} else {
			r.manifest, r.err = latestUpdate(updateClient, version, release.PublicKey())
		}
		result <- r
		call(user, "PostMessageW", hwnd, updateEvent, 0, 0)
	}()
}

func (a *desktop) finishUpdate() {
	u := &a.updates
	var r updateResult
	select {
	case r = <-u.result:
	default:
		return
	}
	u.result = nil
	u.downloading = false
	a.invalidate()
	if r.err != nil {
		if u.manual {
			a.updateNotice("Update failed. Your installation is unchanged.\n\n" + r.err.Error())
		}
		return
	}
	if r.installer != "" {
		if err := handoffUpdate(r.installer); err != nil {
			os.Remove(r.installer)
			a.updateNotice("Could not hand off the update. Dashboardio will stay open.\n\n" + err.Error())
			return
		}
		call(user, "DestroyWindow", a.window)
		return
	}
	u.available = r.manifest
	u.later = false
	if u.manual {
		if u.available.Tag == "" {
			a.updateNotice("You're up to date.")
		} else {
			a.updateMenu()
		}
	}
}

// The installed executable must be unlocked while Setup runs. A temporary
// copy waits on actual process handles, including when Setup exits immediately.
func handoffUpdate(installer string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	src, err := os.Open(self)
	if err != nil {
		return err
	}
	defer src.Close()
	copyFile, err := os.CreateTemp(updateDir(), "Dashboardio-watch-*.exe")
	if err != nil {
		return err
	}
	defer os.Remove(copyFile.Name()) // Running copies are cleaned up on next launch.
	_, err = io.Copy(copyFile, src)
	closeErr := copyFile.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}

	setup := exec.Command(installer, "/SILENT", "/SP-", "/NORESTART", "/UPDATE=1", "/WATCHED=1", "/DIR="+filepath.Dir(self))
	setup.Dir = filepath.Dir(installer)
	if err := setup.Start(); err != nil {
		return err
	}
	watcher := exec.Command(copyFile.Name(), "--watch-update")
	watcher.Dir = setup.Dir
	err = startWatcher(watcher, os.Getpid(), setup.Process.Pid)
	go setup.Wait()
	if err != nil {
		return err
	}
	return watcher.Process.Release()
}

func startWatcher(cmd *exec.Cmd, parentPID, setupPID int) error {
	attr := &syscall.SysProcAttr{}
	for _, pid := range []int{parentPID, setupPID} {
		h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, true, uint32(pid))
		if err != nil {
			return err
		}
		defer syscall.CloseHandle(h)
		attr.AdditionalInheritedHandles = append(attr.AdditionalInheritedHandles, h)
		cmd.Args = append(cmd.Args, strconv.FormatUint(uint64(h), 10))
	}
	cmd.SysProcAttr = attr
	return cmd.Start()
}

func watchUpdate(handles []string) error {
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "PcDashboard")
	restart := exec.Command(filepath.Join(dir, "PcDashboard.exe"))
	restart.Dir = dir
	return restartAfterUpdate(handles, restart)
}

func restartAfterUpdate(handles []string, restart *exec.Cmd) error {
	// Never relaunch while the old process owns the app mutex or while Setup
	// could still be replacing files. Wait for rollback on cancellation too.
	for i, arg := range handles {
		n, err := strconv.ParseUint(arg, 10, 64)
		if err != nil {
			return err
		}
		h := syscall.Handle(n)
		defer syscall.CloseHandle(h)
		timeout := uint32(syscall.INFINITE)
		if i == 0 {
			timeout = 30000
		}
		state, err := syscall.WaitForSingleObject(h, timeout)
		if err != nil {
			return err
		}
		if state != syscall.WAIT_OBJECT_0 {
			return errors.New("dashboard did not exit for update")
		}
	}
	if err := restart.Start(); err != nil {
		return err
	}
	return restart.Process.Release()
}

func (a *desktop) updateMenu() {
	u := &a.updates
	if u.available.Tag == "" || u.result != nil {
		return
	}
	var pos point
	call(user, "GetCursorPos", uintptr(unsafe.Pointer(&pos)))
	menu := call(user, "CreatePopupMenu")
	defer call(user, "DestroyMenu", menu)
	tag := u.available.Tag
	for i, label := range []string{"Update now to " + tag, "Release notes", "Later"} {
		call(user, "AppendMenuW", menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(wide(label))))
	}
	call(user, "SetForegroundWindow", a.window)
	switch call(user, "TrackPopupMenu", menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, a.window, 0) {
	case 1:
		if u.available.Tag == tag {
			a.requestUpdate(true, true)
		}
	case 2:
		openPath(releasesURL + "tag/" + tag)
	case 3:
		u.later = true
		a.invalidate()
	}
}

func (a *desktop) startUpdates() {
	if preview || version == "dev" {
		return
	}
	exe, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Dir(exe), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "PcDashboard")) {
		return
	}
	a.updatesEnabled = true
	// The setup process may still be exiting when it relaunches the dashboard.
	time.AfterFunc(time.Minute, func() {
		files, _ := filepath.Glob(filepath.Join(updateDir(), "Dashboardio-*.exe"))
		for _, file := range files {
			if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) >= time.Minute {
				os.Remove(file)
			}
		}
	})
	a.requestUpdate(false, false)
	call(user, "SetTimer", a.window, updateTimer, uintptr((6 * time.Hour).Milliseconds()), 0)
}
