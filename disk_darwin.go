//go:build darwin

package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// diskutil emits XML property lists. Keep their types rather than scraping localized text.
func plistValue(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "plist":
		for {
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			if s, ok := t.(xml.StartElement); ok {
				return plistValue(d, s)
			}
		}
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			switch s := t.(type) {
			case xml.EndElement:
				if s.Name == start.Name {
					return m, nil
				}
			case xml.StartElement:
				if s.Name.Local == "key" {
					if e = d.DecodeElement(&key, &s); e != nil {
						return nil, e
					}
				} else {
					v, e := plistValue(d, s)
					if e != nil {
						return nil, e
					}
					m[key] = v
				}
			}
		}
	case "array":
		a := []any{}
		for {
			t, e := d.Token()
			if e != nil {
				return nil, e
			}
			switch s := t.(type) {
			case xml.EndElement:
				if s.Name == start.Name {
					return a, nil
				}
			case xml.StartElement:
				v, e := plistValue(d, s)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
		}
	case "true", "false":
		e := d.Skip()
		return start.Name.Local == "true", e
	default:
		var s string
		if e := d.DecodeElement(&s, &start); e != nil {
			return nil, e
		}
		if start.Name.Local == "integer" {
			return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		}
		return s, nil
	}
}
func parsePlist(r io.Reader) (map[string]any, error) {
	d := xml.NewDecoder(r)
	for {
		t, e := d.Token()
		if e != nil {
			return nil, e
		}
		if s, ok := t.(xml.StartElement); ok {
			v, e := plistValue(d, s)
			if e != nil {
				return nil, e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("missing property-list dictionary")
			}
			return m, nil
		}
	}
}
func diskPlist(ctx context.Context, args ...string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/diskutil", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	b, e := cmd.Output()
	if e != nil {
		return nil, fmt.Errorf("diskutil %s: %w %s %s", strings.Join(args, " "), e, stderr.String(), strings.TrimSpace(string(b)))
	}
	return parsePlist(strings.NewReader(string(b)))
}
func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func array(v any) []any           { a, _ := v.([]any); return a }
func str(v any) string            { s, _ := v.(string); return s }
func number(v any) int64          { n, _ := v.(int64); return n }
func boolean(v any) bool          { b, _ := v.(bool); return b }

type Target struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Device string `json:"device"`
	Dev    int32  `json:"-"`
}
type Container struct {
	Name     string `json:"name"`
	Capacity int64  `json:"capacity"`
	Free     int64  `json:"free"`
}
type Notice struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Device string `json:"device"`
}

type PhysicalSSD struct {
	Device   string `json:"device"`
	Capacity int64  `json:"capacity"`
}
type Snapshot struct {
	Name      string `json:"name"`
	UUID      string `json:"uuid"`
	Purgeable bool   `json:"purgeable"`
}
type Volume struct {
	Device        string     `json:"device"`
	Container     string     `json:"container"`
	Name          string     `json:"name"`
	Used          int64      `json:"used"`
	UsedKnown     bool       `json:"usedKnown"`
	Path          string     `json:"path"`
	Snapshots     []Snapshot `json:"snapshots"`
	SnapshotState string     `json:"snapshotState"`
	SnapshotError string     `json:"snapshotError,omitempty"`
}
type DiskReport struct {
	MeasuredAt time.Time       `json:"measuredAt"`
	Physical   []PhysicalSSD   `json:"physical"`
	Volumes    []Volume        `json:"volumes"`
	Targets    []Target        `json:"targets"`
	Containers []Container     `json:"containers"`
	Notices    []Notice        `json:"notices"`
	Mounts     map[string]bool `json:"-"`
}

func cString(a []int8) string {
	b := make([]byte, 0, len(a))
	for _, c := range a {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

var physicalDisk = regexp.MustCompile(`^(disk[0-9]+)(?:s[0-9]+)?$`)
var snapshotDisk = regexp.MustCompile(`^(disk[0-9]+s[0-9]+)s[0-9]+$`)

func discover(ctx context.Context) (DiskReport, error) {
	return discoverWith(ctx, diskPlist, systemMounts)
}

func systemMounts() ([]syscall.Statfs_t, error) {
	n, e := syscall.Getfsstat(nil, 2)
	if e != nil {
		return nil, e
	}
	mounts := make([]syscall.Statfs_t, n+32)
	n, e = syscall.Getfsstat(mounts, 2)
	if e != nil {
		return nil, e
	}
	if n > len(mounts) {
		return nil, fmt.Errorf("mount configuration changed; try again")
	}
	return mounts[:n], nil
}

func discoverWith(ctx context.Context, readDisk func(context.Context, ...string) (map[string]any, error), readMounts func() ([]syscall.Statfs_t, error)) (DiskReport, error) {
	report := DiskReport{Targets: []Target{}, Containers: []Container{}, Notices: []Notice{}, Mounts: map[string]bool{}}
	physical, e := readDisk(ctx, "list", "-plist", "internal", "physical")
	if e != nil {
		return report, e
	}
	ssds := map[string]bool{}
	for _, v := range array(physical["WholeDisks"]) {
		id := str(v)
		info, e := readDisk(ctx, "info", "-plist", id)
		if e != nil {
			return report, e
		}
		if boolean(info["Internal"]) && boolean(info["SolidState"]) {
			ssds[id] = true
			report.Physical = append(report.Physical, PhysicalSSD{Device: id, Capacity: number(info["TotalSize"])})
		}
	}
	if len(ssds) == 0 {
		return report, coded("no-internal-ssd")
	}
	apfs, e := readDisk(ctx, "apfs", "list", "-plist")
	if e != nil {
		return report, e
	}
	volumes := map[string]string{}
	wanted := map[string]bool{}
	for _, v := range array(apfs["Containers"]) {
		c := object(v)
		stores := array(c["PhysicalStores"])
		internal := len(stores) > 0
		for _, p := range stores {
			m := physicalDisk.FindStringSubmatch(str(object(p)["DeviceIdentifier"]))
			if len(m) != 2 || !ssds[m[1]] {
				internal = false
			}
		}
		if !internal {
			continue
		}
		report.Containers = append(report.Containers, Container{str(c["ContainerReference"]), number(c["CapacityCeiling"]), number(c["CapacityFree"])})
		for _, v := range array(c["Volumes"]) {
			o := object(v)
			id := str(o["DeviceIdentifier"])
			_, known := o["CapacityInUse"].(int64)
			report.Volumes = append(report.Volumes, Volume{Device: id, Container: str(c["ContainerReference"]), Name: str(o["Name"]), Used: number(o["CapacityInUse"]), UsedKnown: known, SnapshotState: "pending", Snapshots: []Snapshot{}})
			volumes[id] = str(o["Name"])
			wanted[id] = true
		}
	}
	if len(volumes) == 0 {
		return report, coded("no-apfs-volumes")
	}
	mounts, e := readMounts()
	if e != nil {
		return report, e
	}
	sort.Slice(mounts, func(i, j int) bool {
		return len(cString(mounts[i].Mntonname[:])) < len(cString(mounts[j].Mntonname[:]))
	})
	seen := map[string]bool{}
	for _, m := range mounts {
		path := cString(m.Mntonname[:])
		report.Mounts[path] = true
		device := strings.TrimPrefix(cString(m.Mntfromname[:]), "/dev/")
		id := device
		if match := snapshotDisk.FindStringSubmatch(device); len(match) == 2 {
			if path != "/" {
				continue
			}
			id = match[1]
		}
		name, ok := volumes[id]
		if !ok || seen[id] {
			continue
		}
		var st syscall.Stat_t
		if e := syscall.Lstat(path, &st); e != nil {
			return report, e
		}
		seen[id] = true
		for i := range report.Volumes {
			if report.Volumes[i].Device == id {
				report.Volumes[i].Path = path
			}
		}
		delete(wanted, id)
		report.Targets = append(report.Targets, Target{name, path, device, st.Dev})
	}
	ids := make([]string, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		report.Notices = append(report.Notices, Notice{Code: "unmounted-volume", Name: volumes[id], Device: id})
	}
	if len(report.Targets) == 0 {
		return report, coded("no-mounted-volumes")
	}
	report.MeasuredAt = time.Now()
	return report, nil
}

// Snapshot size is deliberately absent: diskutil does not report exclusive sizes.
func loadSnapshots(ctx context.Context, report *DiskReport, read func(context.Context, ...string) (map[string]any, error)) {
	for i := range report.Volumes {
		v := &report.Volumes[i]
		data, err := read(ctx, "apfs", "listSnapshots", v.Device, "-plist")
		if err != nil {
			v.SnapshotState = "unavailable"
			v.SnapshotError = err.Error()
			continue
		}
		values, ok := data["Snapshots"].([]any)
		if !ok {
			v.SnapshotState = "unavailable"
			v.SnapshotError = "missing snapshot list"
			continue
		}
		v.SnapshotState = "done"
		for _, item := range values {
			o := object(item)
			name := str(o["SnapshotName"])
			if name == "" {
				v.SnapshotState = "unavailable"
				v.SnapshotError = "invalid snapshot metadata"
				continue
			}
			v.Snapshots = append(v.Snapshots, Snapshot{Name: name, UUID: str(o["SnapshotUUID"]), Purgeable: boolean(o["Purgeable"])})
		}
	}
}
