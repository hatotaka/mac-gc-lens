//go:build darwin

package main

import (
	"sync"
	"time"
)

// Activity describes the call in flight, not the last path scanned successfully.
type Activity struct {
	Operation              string    `json:"operation"`
	Path                   string    `json:"path"`
	StartedAt              time.Time `json:"startedAt"`
	LastCompletedOperation string    `json:"lastCompletedOperation"`
	LastCompletedPath      string    `json:"lastCompletedPath"`
	LastCompletedAt        time.Time `json:"lastCompletedAt"`
	ObservedAt             time.Time `json:"observedAt"`
}
type scanObserver struct {
	mu       sync.Mutex
	activity Activity
	count    uint64
	bytes    int64
}

func (o *scanObserver) begin(operation, path string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.activity.Operation = operation
	o.activity.Path = path
	o.activity.StartedAt = time.Now()
}
func (o *scanObserver) end() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.activity.LastCompletedOperation = o.activity.Operation
	o.activity.LastCompletedPath = o.activity.Path
	o.activity.LastCompletedAt = time.Now()
	o.activity.Operation = ""
	o.activity.Path = ""
	o.activity.StartedAt = time.Time{}
}
func (o *scanObserver) counts(count uint64, bytes int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.count = count
	o.bytes = bytes
}
func (o *scanObserver) event() Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	a := o.activity
	a.ObservedAt = time.Now()
	return Event{Type: "progress", Activity: &a, Current: a.Path, Count: o.count, Bytes: o.bytes}
}

// A separate reporter keeps publishing while the scanner is blocked inside the OS.
// Both producers share one emitter lock, so JSON records cannot interleave.
func withObservation(emit func(Event) error, run func(func(Event) error, *scanObserver) error) error {
	return observeEvery(300*time.Millisecond, emit, run)
}
func observeEvery(interval time.Duration, emit func(Event) error, run func(func(Event) error, *scanObserver) error) error {
	var mu sync.Mutex
	var emitErr error
	send := func(e Event) error {
		mu.Lock()
		defer mu.Unlock()
		if emitErr == nil {
			emitErr = emit(e)
		}
		return emitErr
	}
	observer := &scanObserver{}
	if e := send(observer.event()); e != nil {
		return e
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if send(observer.event()) != nil {
					return
				}
			}
		}
	}()
	result := run(send, observer)
	close(stop)
	<-done
	if e := send(observer.event()); e != nil {
		return e
	}
	return result
}
