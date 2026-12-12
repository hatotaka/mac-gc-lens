//go:build darwin

package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestObservationPublishesBlockedOperationAndRecovers(t *testing.T) {
	events := make(chan Event, 64)
	release := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- observeEvery(5*time.Millisecond, func(e Event) error { events <- e; return nil }, func(send func(Event) error, o *scanObserver) error {
			o.begin("lstat", "/previous-file")
			o.end()
			o.counts(7, 12345)
			o.begin("read-dir", "/iCloud/日本語 sparsebundle/bands")
			<-release
			o.end()
			return nil
		})
	}()
	var samples []Event
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for len(samples) < 2 {
		select {
		case event := <-events:
			if event.Activity != nil && event.Activity.Operation == "read-dir" {
				samples = append(samples, event)
			}
		case <-deadline.C:
			close(release)
			t.Fatal("no independent notification while blocked")
		}
	}
	close(release)
	if e := <-finished; e != nil {
		t.Fatal(e)
	}
	for _, e := range samples {
		if e.Activity.Path != "/iCloud/日本語 sparsebundle/bands" || e.Activity.LastCompletedPath != "/previous-file" || e.Count != 7 || e.Bytes != 12345 {
			t.Fatalf("wrong in-flight operation: %+v %+v", e, e.Activity)
		}
	}
	if !samples[1].Activity.StartedAt.Equal(samples[0].Activity.StartedAt) || !samples[1].Activity.ObservedAt.After(samples[0].Activity.ObservedAt) {
		t.Fatal("operation clock reset or heartbeat did not advance")
	}
	var last Event
	for len(events) > 0 {
		last = <-events
	}
	if last.Activity == nil || last.Activity.Operation != "" || last.Activity.LastCompletedOperation != "read-dir" {
		t.Fatalf("completed operation retained as in-flight: %+v", last)
	}
}

func TestStatusDistinguishesOperationWaitFromMissingNotifications(t *testing.T) {
	a := newApp()
	a.state = "running"
	a.started = time.Now().Add(-time.Minute)
	activity := Activity{Operation: "lstat", Path: "/actual-wait", StartedAt: time.Now().Add(-15 * time.Second), LastCompletedPath: "/old-path", LastCompletedOperation: "read-dir", LastCompletedAt: time.Now().Add(-15 * time.Second), ObservedAt: time.Now()}
	if e := a.apply(Event{Type: "progress", Activity: &activity, Current: activity.Path}); e != nil {
		t.Fatal(e)
	}
	readStatus := func() map[string]any {
		w := httptest.NewRecorder()
		a.status(w)
		var data map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil {
			t.Fatal(e)
		}
		return data
	}
	data := readStatus()
	if data["waiting"] != true || data["notificationStale"] != false || data["operationSeconds"].(float64) < 15 {
		t.Fatalf("waiting not reported: %+v", data)
	}
	a.lastNotification = time.Now().Add(-8 * time.Second)
	data = readStatus()
	if data["notificationStale"] != true {
		t.Fatal("missing notification hidden")
	}
	a.state = "stopping"
	data = readStatus()
	if data["waiting"] != true {
		t.Fatal("wait was hidden after cancellation")
	}
	a.state = "done"
	data = readStatus()
	if data["waiting"] != false || data["notificationStale"] != false {
		t.Fatal("inactive run reported as stalled")
	}
	a.reset()
	if a.activity.Operation != "" || !a.lastNotification.IsZero() {
		t.Fatal("rescan retains old activity")
	}
}
