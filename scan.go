//go:build darwin

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

type Node struct {
	ID             uint32   `json:"id"`
	Parent         uint32   `json:"parent"`
	Name           string   `json:"name"`
	Path           string   `json:"path,omitempty"`
	Kind           string   `json:"kind"`
	Allocated      int64    `json:"allocated"`
	Logical        int64    `json:"logical"`
	PrivateBytes   int64    `json:"private"`
	PrivateMissing int64    `json:"privateMissing,omitempty"`
	CloneRefs      uint32   `json:"cloneRefs,omitempty"`
	State          string   `json:"state"`
	Note           string   `json:"note,omitempty"`
	Detail         string   `json:"detail,omitempty"`
	Issues         int64    `json:"issues"`
	Children       []uint32 `json:"-"`
}
type Event struct {
	Type     string      `json:"type"`
	Code     string      `json:"code,omitempty"`
	Node     *Node       `json:"node,omitempty"`
	Report   *DiskReport `json:"report,omitempty"`
	Count    uint64      `json:"count,omitempty"`
	Bytes    int64       `json:"bytes,omitempty"`
	Current  string      `json:"current,omitempty"`
	Message  string      `json:"message,omitempty"`
	Activity *Activity   `json:"activity,omitempty"`
	Clone    *cloneKey   `json:"clone,omitempty"`
}
type cloneKey struct {
	Device int32
	ID     uint64
}
type inode struct {
	dev int32
	ino uint64
}
type scanner struct {
	ctx        context.Context
	emit       func(Event) error
	mounts     map[string]bool
	seen       map[inode]bool
	next       uint32
	count      uint64
	bytes      int64
	observer   *scanObserver
	failure    error
	volumeIDs  map[string]uint32
	attributes fileAttributeReader
}

func newScanner(ctx context.Context, mounts map[string]bool, emit func(Event) error, observer *scanObserver) *scanner {
	return &scanner{ctx: ctx, emit: emit, mounts: mounts, seen: map[inode]bool{}, next: 1, observer: observer}
}
func (s *scanner) send(e Event) {
	if s.failure == nil {
		s.failure = s.emit(e)
	}
}
func (s *scanner) stopped() bool { return s.ctx.Err() != nil || s.failure != nil }
func (s *scanner) add(n Node) Node {
	return s.addNode(n, nil)
}
func (s *scanner) addNode(n Node, clone *cloneKey) Node {
	if n.ID != 0 {
		s.bytes += n.Allocated
		s.send(Event{Type: "update", Node: &n})
		s.observer.counts(s.count, s.bytes)
		return n
	}
	n.ID = s.next
	s.next++
	s.count++
	s.bytes += n.Allocated
	s.send(Event{Type: "add", Node: &n, Clone: clone})
	s.observer.counts(s.count, s.bytes)
	return n
}
func (s *scanner) walk(parent uint32, dir *os.Root, dirFD uintptr, name, path string, dev int32, volume bool) Node {
	n := Node{Parent: parent, Name: name, Kind: "file", State: "done"}
	if volume {
		n.Path = path
		n.ID = s.volumeIDs[path]
	}
	var info os.FileInfo
	var err error
	s.observer.begin("lstat", path)
	if volume {
		info, err = os.Lstat(path)
	} else {
		info, err = dir.Lstat(name)
	}
	s.observer.end()
	if err != nil {
		n.Kind = "unknown"
		n.State = "partial"
		n.Note, n.Detail = noteError(err)
		n.Issues = 1
		n.PrivateMissing = 1
		return s.add(n)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		n.State = "partial"
		n.Note = "metadata-unavailable"
		n.Issues = 1
		n.PrivateMissing = 1
		return s.add(n)
	}
	if info.IsDir() {
		n.Kind = "dir"
	}
	if info.Mode()&os.ModeSymlink != 0 {
		n.Kind = "link"
		n.Note = "symbolic-link"
	}
	if !volume && (st.Dev != dev || s.mounts[path]) {
		n.State = "excluded"
		n.Note = "other-mount"
		return s.add(n)
	}
	n.Allocated = st.Blocks * 512
	n.Logical = info.Size()
	if !info.IsDir() && st.Nlink > 1 {
		k := inode{st.Dev, st.Ino}
		if s.seen[k] {
			n.Allocated = 0
			n.Logical = 0
			n.Note = "hard-link"
		} else {
			s.seen[k] = true
		}
	}
	if info.Mode().IsRegular() && !volume {
		s.observer.begin("private-attributes", path)
		attrs := s.attributes.read(dirFD, name, st.Ino, queryFileAttributes)
		s.observer.end()
		n.CloneRefs = attrs.cloneRefs
		if st.Nlink <= 1 {
			if attrs.privateKnown {
				n.PrivateBytes = attrs.privateBytes
			} else {
				n.PrivateMissing = 1
			}
		}
		// A single path to a multiply linked inode cannot release its payload.
		if attrs.cloneRefs > 1 && attrs.cloneID != 0 {
			return s.addNode(n, &cloneKey{Device: st.Dev, ID: attrs.cloneID})
		}
		return s.add(n)
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() && n.Kind != "link" {
			n.Kind = "special"
			n.Note = "special-file"
		}
		return s.add(n)
	}
	n.State = "scanning"
	n = s.add(n)
	var sub *os.Root
	s.observer.begin("open-root", path)
	if volume {
		sub, err = os.OpenRoot(path)
	} else {
		sub, err = dir.OpenRoot(name)
	}
	s.observer.end()
	if err == nil {
		var actual os.FileInfo
		s.observer.begin("verify-dir", path)
		actual, err = sub.Stat(".")
		s.observer.end()
		if err == nil && !os.SameFile(info, actual) {
			err = coded("directory-changed")
		}
	}
	if err != nil {
		if sub != nil {
			s.observer.begin("close-root", path)
			sub.Close()
			s.observer.end()
		}
		n.State = "partial"
		n.Note, n.Detail = noteError(err)
		n.Issues++
		n.PrivateMissing++
		s.send(Event{Type: "update", Node: &n})
		return n
	}
	defer func() { s.observer.begin("close-root", path); sub.Close(); s.observer.end() }()
	s.observer.begin("open-dir", path)
	f, err := sub.Open(".")
	s.observer.end()
	if err != nil {
		n.State = "partial"
		n.Note, n.Detail = noteError(err)
		n.Issues++
		n.PrivateMissing++
		s.send(Event{Type: "update", Node: &n})
		return n
	}
	defer func() { s.observer.begin("close-dir", path); f.Close(); s.observer.end() }()
	n.State = "done"
	childDirFD := f.Fd()
	for !s.stopped() {
		s.observer.begin("read-dir", path)
		entries, e := f.ReadDir(256)
		s.observer.end()
		// Stable ordering within a batch makes attribution of hard links predictable enough for exploration.
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if s.stopped() {
				break
			}
			child := s.walk(n.ID, sub, childDirFD, entry.Name(), filepath.Join(path, entry.Name()), dev, false)
			n.Allocated += child.Allocated
			n.Logical += child.Logical
			n.PrivateBytes += child.PrivateBytes
			n.PrivateMissing += child.PrivateMissing
			n.Issues += child.Issues
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			n.Issues++
			n.PrivateMissing++
			n.Note, n.Detail = noteError(e)
			break
		}
	}
	if s.stopped() {
		n.State = "cancelled"
	} else if n.Issues > 0 {
		n.State = "partial"
	}
	s.send(Event{Type: "update", Node: &n})
	return n
}
func scanTargets(ctx context.Context, report DiskReport, emit func(Event) error) error {
	return withObservation(emit, func(send func(Event) error, observer *scanObserver) error {
		return scanTargetsObserved(ctx, report, send, observer)
	})
}
func scanTargetsObserved(ctx context.Context, report DiskReport, emit func(Event) error, observer *scanObserver) error {
	if e := emit(Event{Type: "report", Report: &report}); e != nil {
		return e
	}
	s := newScanner(ctx, report.Mounts, emit, observer)
	s.volumeIDs = map[string]uint32{}
	for _, t := range report.Targets {
		n := s.add(Node{Parent: 0, Name: t.Name, Path: t.Path, Kind: "dir", State: "pending"})
		s.volumeIDs[t.Path] = n.ID
	}
	started := map[string]bool{}
	for _, t := range report.Targets {
		if s.stopped() {
			break
		}
		started[t.Path] = true
		s.walk(0, nil, 0, t.Name, t.Path, t.Dev, true)
	}
	if s.stopped() {
		for _, t := range report.Targets {
			if !started[t.Path] {
				n := Node{ID: s.volumeIDs[t.Path], Parent: 0, Name: t.Name, Path: t.Path, Kind: "dir", State: "cancelled"}
				s.send(Event{Type: "update", Node: &n})
			}
		}
	}
	if s.failure != nil {
		return s.failure
	}
	return ctx.Err()
}
