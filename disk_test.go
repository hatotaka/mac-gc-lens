//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestDiscoverOnlyInternalSSDAndDeduplicateSnapshot(t *testing.T) {
	dir := t.TempDir()
	volume := func(id, name string) any { return map[string]any{"DeviceIdentifier": id, "Name": name} }
	container := func(id, store string, vols ...any) any {
		return map[string]any{"ContainerReference": id, "CapacityCeiling": int64(1000), "CapacityFree": int64(100), "PhysicalStores": []any{map[string]any{"DeviceIdentifier": store}}, "Volumes": vols}
	}
	read := func(ctx context.Context, args ...string) (map[string]any, error) {
		switch strings.Join(args, " ") {
		case "list -plist internal physical":
			return map[string]any{"WholeDisks": []any{"disk0", "disk2"}}, nil
		case "info -plist disk0":
			return map[string]any{"Internal": true, "SolidState": true}, nil
		case "info -plist disk2":
			return map[string]any{"Internal": true, "SolidState": false}, nil
		case "apfs list -plist":
			return map[string]any{"Containers": []any{
				container("disk3", "disk0s2", volume("disk3s1", "System"), volume("disk3s2", "Data"), volume("disk3s3", "Locked")),
				container("disk5", "disk4s1", volume("disk5s1", "External SSD")),
				container("disk7", "disk6s1", volume("disk7s1", "Disk image")),
				container("disk8", "disk2s1", volume("disk8s1", "Internal HDD")),
			}}, nil
		}
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
	mount := func(path, device string) syscall.Statfs_t {
		var m syscall.Statfs_t
		for i, b := range []byte(path) {
			m.Mntonname[i] = int8(b)
		}
		for i, b := range []byte("/dev/" + device) {
			m.Mntfromname[i] = int8(b)
		}
		return m
	}
	mounts := func() ([]syscall.Statfs_t, error) {
		return []syscall.Statfs_t{mount("/", "disk3s1s1"), mount(dir, "disk3s2"), mount(dir+"/duplicate", "disk3s1"), mount(dir+"/external", "disk5s1"), mount(dir+"/image", "disk7s1"), mount(dir+"/hdd", "disk8s1")}, nil
	}
	report, e := discoverWith(context.Background(), read, mounts)
	if e != nil {
		t.Fatal(e)
	}
	if len(report.Targets) != 2 || len(report.Containers) != 1 || len(report.Notices) != 1 {
		t.Fatalf("unexpected targets: %+v", report)
	}
	if report.Targets[0].Path != "/" || report.Targets[1].Path != dir {
		t.Fatalf("bad snapshot selection: %+v", report.Targets)
	}
	if !report.Mounts[dir+"/external"] {
		t.Fatal("external mount boundary not recorded")
	}
}

func TestDiscoverFailsClosed(t *testing.T) {
	want := errors.New("diskutil unavailable")
	_, e := discoverWith(context.Background(), func(context.Context, ...string) (map[string]any, error) { return nil, want }, func() ([]syscall.Statfs_t, error) { t.Fatal("should not enumerate mounts on failure"); return nil, nil })
	if !errors.Is(e, want) {
		t.Fatal(e)
	}
}
