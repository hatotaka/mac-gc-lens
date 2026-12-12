//go:build darwin

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Exercise the actual pipe protocol and process lifecycle without elevating the test runner.
func TestWorkerHelper(t *testing.T) {
	mode := os.Getenv("MAC_GC_LENS_TEST_WORKER")
	if mode == "" {
		return
	}
	if mode == "failure" {
		_, _ = os.Stderr.WriteString("sudo: a password is required")
		os.Exit(1)
	}
	if mode == "coded-failure" {
		_ = json.NewEncoder(os.Stdout).Encode(Event{Type: "error", Code: "no-internal-ssd"})
		os.Exit(1)
	}
	if mode == "waiting" {
		enc := json.NewEncoder(os.Stdout)
		_ = observeEvery(10*time.Millisecond, func(e Event) error { return enc.Encode(e) }, func(send func(Event) error, o *scanObserver) error {
			o.begin("lstat", "/blocked/Info.plist")
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			o.end()
			return nil
		})
		os.Exit(0)
	}
	enc := json.NewEncoder(os.Stdout)
	n := Node{ID: 1, Name: "fixture", Path: "/fixture", Kind: "dir", Allocated: 4096, State: "scanning"}
	_ = enc.Encode(Event{Type: "add", Node: &n})
	if mode == "cancel" {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		n.State = "cancelled"
	} else {
		n.State = "done"
	}
	_ = enc.Encode(Event{Type: "update", Node: &n})
	os.Exit(0)
}

func TestProcessNotifiesWhileOperationIsBlocked(t *testing.T) {
	a := newApp()
	if e := a.startCommand(helperCommand("waiting")); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		path := a.activity.Path
		operation := a.activity.Operation
		a.mu.Unlock()
		if path == "/blocked/Info.plist" && operation == "lstat" {
			break
		}
		if time.Now().After(deadline) {
			a.stopScan()
			t.Fatal("in-flight operation did not cross worker pipe")
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.stopScan()
	waitForDone(t, a)
	if a.state != "cancelled" || a.activity.Operation != "" || a.activity.LastCompletedPath != "/blocked/Info.plist" {
		t.Fatalf("wrong final observation: %s %+v", a.state, a.activity)
	}
}

func TestProcessPreservesTranslatedErrorCodeWithoutRawDetail(t *testing.T) {
	a := newApp()
	if e := a.startCommand(helperCommand("coded-failure")); e != nil {
		t.Fatal(e)
	}
	waitForDone(t, a)
	if a.state != "error" || a.messageCode != "no-internal-ssd" || a.message != "" {
		t.Fatalf("coded error lost: %s %s %q", a.state, a.messageCode, a.message)
	}
}
func helperCommand(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorkerHelper$")
	cmd.Env = append(os.Environ(), "MAC_GC_LENS_TEST_WORKER="+mode)
	return cmd
}
func waitForDone(t *testing.T, a *app) {
	t.Helper()
	a.mu.Lock()
	done := a.done
	a.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		a.stopScan()
		t.Fatal("worker did not exit")
	}
}
func TestProcessCompleteCancelFailAndRescan(t *testing.T) {
	a := newApp()
	if e := a.startCommand(helperCommand("success")); e != nil {
		t.Fatal(e)
	}
	waitForDone(t, a)
	if a.state != "done" || a.nodes[0].Allocated != 4096 {
		t.Fatalf("complete: %s %+v", a.state, a.nodes)
	}
	if e := a.startCommand(helperCommand("cancel")); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		a.mu.Lock()
		ready := len(a.nodes) > 1
		a.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			a.stopScan()
			t.Fatal("worker did not produce data")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e := a.startCommand(helperCommand("success")); e == nil {
		t.Fatal("concurrent scan accepted")
	}
	a.stopScan()
	waitForDone(t, a)
	if a.state != "cancelled" || a.nodes[1].State != "cancelled" {
		t.Fatalf("cancel: %s %+v", a.state, a.nodes)
	}
	if e := a.startCommand(helperCommand("failure")); e != nil {
		t.Fatal(e)
	}
	waitForDone(t, a)
	if a.state != "error" || a.message == "" {
		t.Fatal("worker failure hidden")
	}
	if e := a.startCommand(helperCommand("success")); e != nil {
		t.Fatal(e)
	}
	waitForDone(t, a)
	if a.runID != 4 || len(a.nodes) != 2 || a.message != "" || a.state != "done" {
		t.Fatalf("rescan: %+v", a)
	}
}
