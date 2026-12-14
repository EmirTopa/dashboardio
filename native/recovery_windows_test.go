package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Child processes share only the two inherited wait handles and the fixture directory.
func TestWatcherProcess(t *testing.T) {
	if os.Getenv("DASHBOARDIO_WATCH_TEST") != "1" {
		return
	}
	args := os.Args[4:]
	switch os.Args[3] {
	case "parent", "setup":
		if _, err := os.Stdin.Read(make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		if os.Args[3] == "setup" {
			os.Exit(2)
		}
	case "watch":
		if err := restartAfterUpdate(args, watchChild("restart")); err != nil {
			t.Fatal(err)
		}
	case "restart":
		if err := os.WriteFile("restarted", []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal(os.Args)
	}
}
func watchChild(role string) *exec.Cmd {
	return exec.Command(os.Args[0], "-test.run=^TestWatcherProcess$", "--", role)
}

func TestRestartAfterFailedSetup(t *testing.T) {
	t.Setenv("DASHBOARDIO_WATCH_TEST", "1")
	for _, first := range []string{"parent", "setup"} {
		t.Run(first+" exits first", func(t *testing.T) {
			dir := t.TempDir()
			parent, setup, watch := watchChild("parent"), watchChild("setup"), watchChild("watch")
			watch.Dir = dir
			watch.Stdout, watch.Stderr = os.Stdout, os.Stderr
			stop := map[string]func(){}
			for role, cmd := range map[string]*exec.Cmd{"parent": parent, "setup": setup} {
				pipe, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				defer pipe.Close()
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				stop[role] = func() {
					if _, err := pipe.Write([]byte{1}); err != nil {
						t.Fatal(err)
					}
					err := cmd.Wait()
					if (err == nil) != (role == "parent") {
						t.Fatalf("%s exit: %v", role, err)
					}
				}
			}
			if err := startWatcher(watch, parent.Process.Pid, setup.Process.Pid); err != nil {
				t.Fatal(err)
			}
			stop[first]()
			marker := filepath.Join(dir, "restarted")
			time.Sleep(150 * time.Millisecond)
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("restarted before both processes exited")
			}
			if first == "parent" {
				stop["setup"]()
			} else {
				stop["parent"]()
			}
			if err := watch.Wait(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 100; i++ {
				if data, err := os.ReadFile(marker); err == nil && string(data) == "ok" {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatal("dashboard not restarted after failed setup")
		})
	}
}
