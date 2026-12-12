//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func fixtureReport(t *testing.T, path string) DiskReport {
	t.Helper()
	var st syscall.Stat_t
	if e := syscall.Lstat(path, &st); e != nil {
		t.Fatal(e)
	}
	return DiskReport{Targets: []Target{{Name: "fixture", Path: path, Dev: st.Dev}}, Mounts: map[string]bool{}}
}
func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestScanAndAggregate(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "日本語 空白 <script>")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "a.bin")
	mustWrite(t, file, make([]byte, 16000))
	if e := os.Link(file, filepath.Join(dir, "hard-link")); e != nil {
		t.Fatal(e)
	}
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "outside-secret"), make([]byte, 32000))
	if e := os.Symlink(outside, filepath.Join(root, "symlink")); e != nil {
		t.Fatal(e)
	}
	excluded := filepath.Join(root, "external")
	if e := os.Mkdir(excluded, 0700); e != nil {
		t.Fatal(e)
	}
	mustWrite(t, filepath.Join(excluded, "must-not-read"), []byte("outside"))
	report := fixtureReport(t, root)
	report.Mounts[excluded] = true
	a := newApp()
	if e := scanTargets(context.Background(), report, a.apply); e != nil {
		t.Fatal(e)
	}
	var logical, allocated int64
	for _, p := range []string{root, dir, file, filepath.Join(root, "symlink")} {
		var st syscall.Stat_t
		if e := syscall.Lstat(p, &st); e != nil {
			t.Fatal(e)
		}
		allocated += st.Blocks * 512
		logical += st.Size
	}
	if a.nodes[0].Allocated != allocated || a.nodes[0].Logical != logical {
		t.Fatalf("sum got %d/%d want %d/%d", a.nodes[0].Allocated, a.nodes[0].Logical, allocated, logical)
	}
	hardCount, linkCount, excludedCount := 0, 0, 0
	for _, n := range a.nodes {
		if n.Name == "outside-secret" || n.Name == "must-not-read" {
			t.Fatalf("crossed boundary: %s", n.Name)
		}
		if n.Note == "hard-link" {
			hardCount++
			if n.Allocated != 0 || n.Logical != 0 {
				t.Fatal("hard link counted twice")
			}
		}
		if n.Kind == "link" {
			linkCount++
		}
		if n.State == "excluded" {
			excludedCount++
		}
		if n.Kind == "dir" && n.State != "done" && n.State != "excluded" {
			t.Fatalf("unexpected dir state: %+v", n)
		}
	}
	if hardCount != 1 || linkCount != 1 || excludedCount != 1 {
		t.Fatalf("hard=%d link=%d excluded=%d", hardCount, linkCount, excludedCount)
	}
	// Exact names survive JSON, and only IDs from the scan may be requested.
	rec := httptest.NewRecorder()
	a.node(rec, url.Values{"id": {"2"}})
	var result struct{ Node Node }
	if e := json.Unmarshal(rec.Body.Bytes(), &result); e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(result.Node.Path, root) {
		t.Fatalf("bad path: %q", result.Node.Path)
	}
}
func TestUnreadableAndCancellation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission test requires normal user")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if e := os.Mkdir(locked, 0000); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(locked, 0700)
	a := newApp()
	if e := scanTargets(context.Background(), fixtureReport(t, root), a.apply); e != nil {
		t.Fatal(e)
	}
	if a.issueCount != 1 || a.nodes[0].Issues != 1 {
		t.Fatalf("unreadable not propagated: %d %+v", a.issueCount, a.nodes[0])
	}
	found := false
	for _, n := range a.nodes {
		if n.Name == "locked" {
			found = true
			if n.State != "partial" || n.Note == "" {
				t.Fatal("unreadable shown as success")
			}
		}
	}
	if !found {
		t.Fatal("missing locked dir")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := newApp()
	e := scanTargets(ctx, fixtureReport(t, root), func(event Event) error {
		err := b.apply(event)
		if event.Type == "add" {
			cancel()
		}
		return err
	})
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("cancel error: %v", e)
	}
	if len(b.nodes) != 2 || b.nodes[1].State != "cancelled" {
		t.Fatalf("cancel nodes: %+v", b.nodes)
	}
}
func TestDirectoryReplacementDoesNotFollowLink(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "swap")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret"), []byte("no"))
	a := newApp()
	e := scanTargets(context.Background(), fixtureReport(t, root), func(event Event) error {
		if event.Type == "add" && event.Node.Name == "swap" {
			if e := os.Remove(dir); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(outside, dir); e != nil {
				t.Fatal(e)
			}
		}
		return a.apply(event)
	})
	if e != nil {
		t.Fatal(e)
	}
	if a.issueCount != 1 {
		t.Fatalf("replacement not detected: %+v", a.nodes)
	}
	for _, n := range a.nodes {
		if n.Name == "secret" {
			t.Fatal("followed replacement outside scan root")
		}
	}
}
func TestScanEmitterFailure(t *testing.T) {
	root := t.TempDir()
	want := errors.New("closed stream")
	e := scanTargets(context.Background(), fixtureReport(t, root), func(Event) error { return want })
	if !errors.Is(e, want) {
		t.Fatal(e)
	}
}
func TestAPISecurityAndPagination(t *testing.T) {
	a := newApp()
	a.host = "127.0.0.1:12345"
	a.token = "test-token"
	for i := 1; i <= 205; i++ {
		n := Node{ID: uint32(i), Name: strings.Repeat("x", i%10+1), Parent: 0, Allocated: int64(i), Logical: int64(206 - i), Kind: "file", State: "done"}
		if e := a.apply(Event{Type: "add", Node: &n}); e != nil {
			t.Fatal(e)
		}
	}
	handler := a.handler()
	cases := []struct {
		path, method, host, token, origin string
		want                              int
	}{
		{"/api/status", "GET", a.host, "", "", 401},
		{"/api/status", "GET", "evil.example", a.token, "", 403},
		{"/api/status", "GET", a.host, a.token, "http://evil.example", 403},
		{"/api/start", "GET", a.host, a.token, "", 405},
		{"/api/node?id=9999", "GET", a.host, a.token, "", 404},
		{"/api/node?id=../../etc/passwd", "GET", a.host, a.token, "", 404},
		{"/etc/passwd", "GET", a.host, a.token, "", 404},
		{"/api/status", "GET", a.host, a.token, "", 200},
		{"/", "GET", a.host, "", "", 200},
	}
	for _, c := range cases {
		t.Run(c.path+c.method+c.host+c.origin+c.token, func(t *testing.T) {
			req := httptest.NewRequest(c.method, "http://"+c.host+c.path, nil)
			req.Host = c.host
			if c.token != "" {
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			if c.origin != "" {
				req.Header.Set("Origin", c.origin)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != c.want {
				t.Fatalf("got %d want %d: %s", w.Code, c.want, w.Body.String())
			}
		})
	}
	for _, metric := range []string{"allocated", "logical"} {
		w := httptest.NewRecorder()
		a.node(w, url.Values{"id": {"0"}, "offset": {"100"}, "metric": {metric}})
		var data struct {
			Children  []Node
			Total     int
			Top       []Node
			Remainder int64
		}
		if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil {
			t.Fatal(e)
		}
		if len(data.Children) != 100 || data.Total != 205 || len(data.Top) != 80 {
			t.Fatalf("bad pagination: %d/%d/%d", len(data.Children), data.Total, len(data.Top))
		}
		var sum int64
		for _, n := range data.Top {
			if metric == "allocated" {
				sum += n.Allocated
			} else {
				sum += n.Logical
			}
		}
		if sum+data.Remainder != a.nodes[0].Allocated {
			t.Fatal("map sum mismatch")
		}
		want := int64(105)
		if metric == "logical" {
			want = 101
		}
		if data.Children[0].Allocated != want {
			t.Fatalf("metric sorting: %d", data.Children[0].Allocated)
		}
	}
	w := httptest.NewRecorder()
	a.node(w, url.Values{"id": {"0"}, "q": {"xxxxxxxxxx"}})
	var data struct{ Total int }
	if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil {
		t.Fatal(e)
	}
	if data.Total != 20 {
		t.Fatalf("filter got %d", data.Total)
	}
}
func TestPlistAndDeviceIDs(t *testing.T) {
	m, e := parsePlist(strings.NewReader(`<?xml version="1.0"?><plist><dict><key>WholeDisks</key><array><string>disk0</string></array><key>Internal</key><true/><key>Free</key><integer>42</integer><key>Nested</key><dict><key>Name</key><string>a &amp; b</string></dict></dict></plist>`))
	if e != nil {
		t.Fatal(e)
	}
	if str(array(m["WholeDisks"])[0]) != "disk0" || !boolean(m["Internal"]) || number(m["Free"]) != 42 || str(object(m["Nested"])["Name"]) != "a & b" {
		t.Fatalf("bad plist: %+v", m)
	}
	if physicalDisk.MatchString("disk12s1") != true || physicalDisk.MatchString("disk12s1s1") {
		t.Fatal("physical store parsing")
	}
	if snapshotDisk.FindStringSubmatch("disk3s1s1")[1] != "disk3s1" {
		t.Fatal("snapshot parsing")
	}
}
