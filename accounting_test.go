//go:build darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAccountingKeepsPhysicalUsageSeparateFromFileCounts(t *testing.T) {
	a := newApp()
	a.report = DiskReport{Containers: []Container{{Name: "disk3", Capacity: 1000, Free: 100}}, Volumes: []Volume{
		{Device: "disk3s1", Container: "disk3", Name: "System", Path: "/", Used: 200, UsedKnown: true},
		{Device: "disk3s2", Container: "disk3", Name: "Data", Path: "/data", Used: 650, UsedKnown: true},
		{Device: "disk3s3", Container: "disk3", Name: "Locked", Used: 25, UsedKnown: true},
	}}
	for _, n := range []Node{{ID: 1, Parent: 0, Path: "/", Allocated: 250, State: "done"}, {ID: 2, Parent: 0, Path: "/data", Allocated: 400, State: "partial", Issues: 1}} {
		if err := a.apply(Event{Type: "add", Node: &n}); err != nil {
			t.Fatal(err)
		}
	}
	got := a.accounting()
	if got.Volumes[0].Difference != -50 || got.Volumes[1].Difference != 250 || got.Volumes[2].State != "unmounted" || got.Volumes[2].Difference != 25 {
		t.Fatalf("lost differences: %+v", got)
	}
	if got.Containers[0].Difference != 25 {
		t.Fatalf("container overhead: %+v", got)
	}
	if got.Volumes[1].Issues != 1 {
		t.Fatal("lost partial coverage")
	}
}

func TestSnapshotInventoryDistinguishesEmptyFailureAndUnknownSize(t *testing.T) {
	r := DiskReport{Volumes: []Volume{{Device: "a"}, {Device: "b"}, {Device: "c"}, {Device: "d"}}}
	loadSnapshots(context.Background(), &r, func(_ context.Context, args ...string) (map[string]any, error) {
		switch args[2] {
		case "a":
			return map[string]any{"Snapshots": []any{map[string]any{"SnapshotName": "com.apple.TimeMachine.example", "SnapshotUUID": "uuid", "Purgeable": true}}}, nil
		case "b":
			return map[string]any{"Snapshots": []any{}}, nil
		case "c":
			return nil, errors.New("permission denied")
		default:
			return map[string]any{}, nil
		}
	})
	if r.Volumes[0].SnapshotState != "done" || len(r.Volumes[0].Snapshots) != 1 || !r.Volumes[0].Snapshots[0].Purgeable {
		t.Fatalf("bad snapshot: %+v", r)
	}
	if r.Volumes[1].SnapshotState != "done" || len(r.Volumes[1].Snapshots) != 0 {
		t.Fatal("empty inventory")
	}
	for _, i := range []int{2, 3} {
		if r.Volumes[i].SnapshotState != "unavailable" || r.Volumes[i].SnapshotError == "" {
			t.Fatal("failure shown as no snapshots")
		}
	}
}

func TestAllVolumesAppearBeforeFirstFileAndKeepCorrectTotals(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, p := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(p, "file"), []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := fixtureReport(t, first)
	another := fixtureReport(t, second)
	r.Targets = append(r.Targets, another.Targets...)
	a := newApp()
	checked := false
	err := scanTargets(context.Background(), r, func(e Event) error {
		if e.Type == "add" && e.Node.Parent != 0 && !checked {
			checked = true
			if len(a.nodes[0].Children) != 2 {
				t.Fatal("missing pending volumes")
			}
			if a.nodes[2].State != "pending" {
				t.Fatal("second volume prematurely scanned")
			}
		}
		return a.apply(e)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("no files scanned")
	}
	var sum int64
	for _, id := range a.nodes[0].Children {
		n := a.nodes[id]
		if n.State != "done" {
			t.Fatalf("root not finalized: %+v", n)
		}
		sum += n.Allocated
	}
	if sum != a.nodes[0].Allocated || sum == 0 {
		t.Fatalf("duplicate or missing totals: %d vs %d", sum, a.nodes[0].Allocated)
	}
}
