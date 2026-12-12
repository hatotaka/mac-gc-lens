//go:build darwin

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var assets embed.FS

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) > 1 && os.Args[1] == "worker" {
		if len(os.Args) != 2 || os.Geteuid() != 0 {
			return fmt.Errorf("worker is a fixed scan operation that requires root")
		}
		return worker()
	}
	if len(os.Args) > 1 && os.Args[1] == "inspect" {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		r, e := discover(ctx)
		if e != nil {
			return e
		}
		loadSnapshots(ctx, &r, diskPlist)
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	flags := flag.NewFlagSet("mac-gc-lens", flag.ContinueOnError)
	port := flags.Int("port", 0, "listening port (0 selects a free port)")
	noOpen := flags.Bool("no-open", false, "do not open the browser automatically")
	noAuth := flags.Bool("no-auth", false, "skip initial sudo authentication (scans still require cached sudo credentials)")
	if e := flags.Parse(os.Args[1:]); e != nil {
		return e
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	if os.Geteuid() == 0 {
		return fmt.Errorf("start the UI server as your normal user; only the scanner runs as root")
	}
	if !*noAuth {
		fmt.Println("Authenticate sudo for scanning. Enter your password in this terminal.")
		cmd := exec.Command("/usr/bin/sudo", "-v")
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if e := cmd.Run(); e != nil {
			return fmt.Errorf("sudo authentication failed: %w", e)
		}
	}
	ln, e := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if e != nil {
		return e
	}
	tokenBytes := make([]byte, 32)
	if _, e = rand.Read(tokenBytes); e != nil {
		ln.Close()
		return e
	}
	token := hex.EncodeToString(tokenBytes)
	app := newApp()
	app.host = ln.Addr().String()
	app.token = token
	server := &http.Server{Handler: app.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	link := "http://" + app.host + "/#" + token
	fmt.Printf("Mac GC Lens: %s\nTo exit, press Ctrl+C in this terminal\n", link)
	if !*noOpen {
		if e := exec.Command("/usr/bin/open", link).Run(); e != nil {
			fmt.Fprintln(os.Stderr, "Could not open a browser. Open the URL above:", e)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		app.stopScan()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	e = server.Serve(ln)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}

func worker() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// Closing the parent's control pipe cancels the privileged process, including if the UI server exits.
	go func() { var b [1]byte; _, _ = os.Stdin.Read(b[:]); cancel() }()
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	encoder := json.NewEncoder(out)
	emit := func(e Event) error {
		if err := encoder.Encode(e); err != nil {
			return err
		}
		if out.Buffered() > 48<<10 || e.Type == "progress" || e.Type == "report" || e.Type == "error" {
			return out.Flush()
		}
		return nil
	}
	e := withObservation(emit, func(send func(Event) error, observer *scanObserver) error {
		readDisk := func(ctx context.Context, args ...string) (map[string]any, error) {
			observer.begin("diskutil", "diskutil "+strings.Join(args, " "))
			defer observer.end()
			return diskPlist(ctx, args...)
		}
		readMounts := func() ([]syscall.Statfs_t, error) {
			observer.begin("mounts", "/")
			defer observer.end()
			return systemMounts()
		}
		report, err := discoverWith(ctx, readDisk, readMounts)
		if err != nil {
			return err
		}
		if err := send(Event{Type: "report", Report: &report}); err != nil {
			return err
		}
		loadSnapshots(ctx, &report, readDisk)
		return scanTargetsObserved(ctx, report, send, observer)
	})
	if e != nil && !errors.Is(e, context.Canceled) {
		_ = emit(Event{Type: "error", Code: errorCode(e), Message: errorDetail(e)})
	}
	if flushErr := out.Flush(); flushErr != nil {
		return flushErr
	}
	if errors.Is(e, context.Canceled) {
		return nil
	}
	return e
}

type Issue struct {
	ID     uint32 `json:"id"`
	Path   string `json:"path"`
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}
type app struct {
	mu                      sync.Mutex
	token, host             string
	nodes                   []Node
	cloneGroups             map[cloneKey][]uint32
	cloneByNode             map[uint32]cloneKey
	report                  DiskReport
	state, message, current string
	messageCode             string
	started, finished       time.Time
	count                   uint64
	bytes                   int64
	runID                   uint64
	control                 io.WriteCloser
	issues                  []Issue
	issueCount              int64
	issueSeen               map[uint32]bool
	done                    chan struct{}
	activity                Activity
	lastNotification        time.Time
}

func newApp() *app { a := &app{state: "idle"}; a.reset(); return a }
func (a *app) reset() {
	a.nodes = []Node{{ID: 0, Name: "Internal SSDs", Kind: "dir", State: "done"}}
	a.cloneGroups = make(map[cloneKey][]uint32)
	a.cloneByNode = make(map[uint32]cloneKey)
	a.report = DiskReport{Targets: []Target{}, Containers: []Container{}, Notices: []Notice{}}
	a.count = 0
	a.bytes = 0
	a.current = ""
	a.message = ""
	a.messageCode = ""
	a.issues = []Issue{}
	a.issueCount = 0
	a.issueSeen = map[uint32]bool{}
	a.finished = time.Time{}
	a.activity = Activity{}
	a.lastNotification = time.Time{}
}
func (a *app) path(id uint32) string {
	parts := []string{}
	for id > 0 {
		n := a.nodes[id]
		if n.Path != "" {
			for i := len(parts) - 1; i >= 0; i-- {
				n.Path = filepath.Join(n.Path, parts[i])
			}
			return n.Path
		}
		parts = append(parts, n.Name)
		id = n.Parent
	}
	return ""
}
func (a *app) apply(e Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastNotification = time.Now()
	switch e.Type {
	case "report":
		if e.Report == nil {
			return fmt.Errorf("invalid report event")
		}
		a.report = *e.Report
	case "progress":
		a.count = e.Count
		a.bytes = e.Bytes
		a.current = e.Current
		if e.Activity != nil {
			a.activity = *e.Activity
		}
	case "error":
		a.message = e.Message
		a.messageCode = e.Code
	case "add", "update":
		if e.Node == nil {
			return fmt.Errorf("invalid node event")
		}
		n := *e.Node
		var da, dl, dp, dm, di int64
		if e.Type == "add" {
			if int(n.ID) != len(a.nodes) || n.Parent >= n.ID {
				return fmt.Errorf("invalid node ID")
			}
			a.nodes = append(a.nodes, n)
			a.nodes[n.Parent].Children = append(a.nodes[n.Parent].Children, n.ID)
			if e.Clone != nil {
				a.cloneGroups[*e.Clone] = append(a.cloneGroups[*e.Clone], n.ID)
				a.cloneByNode[n.ID] = *e.Clone
			}
			da, dl, dp, dm, di = n.Allocated, n.Logical, n.PrivateBytes, n.PrivateMissing, n.Issues
		} else {
			if n.ID == 0 || int(n.ID) >= len(a.nodes) {
				return fmt.Errorf("invalid update ID")
			}
			old := a.nodes[n.ID]
			da, dl, dp, dm, di = n.Allocated-old.Allocated, n.Logical-old.Logical,
				n.PrivateBytes-old.PrivateBytes, n.PrivateMissing-old.PrivateMissing, n.Issues-old.Issues
			n.Children = old.Children
			a.nodes[n.ID] = n
		}
		for p := n.Parent; ; {
			a.nodes[p].Allocated += da
			a.nodes[p].Logical += dl
			a.nodes[p].PrivateBytes += dp
			a.nodes[p].PrivateMissing += dm
			a.nodes[p].Issues += di
			if p == 0 {
				break
			}
			p = a.nodes[p].Parent
		}
		if n.Note != "" && n.State == "partial" && !a.issueSeen[n.ID] {
			a.issueSeen[n.ID] = true
			a.issueCount++
			if len(a.issues) < 10000 {
				a.issues = append(a.issues, Issue{n.ID, a.path(n.ID), n.Note, n.Detail})
			}
		}
	}
	return nil
}
func (a *app) startScan() error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	exe, e = filepath.EvalSymlinks(exe)
	if e != nil {
		return e
	}
	cmd := exec.Command("/usr/bin/sudo", "-n", "--", exe, "worker")
	return a.startCommand(cmd)
}

func (a *app) startCommand(cmd *exec.Cmd) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == "running" || a.state == "stopping" {
		return coded("scan-running")
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	control, e := cmd.StdinPipe()
	if e != nil {
		stdout.Close()
		return e
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if e = cmd.Start(); e != nil {
		control.Close()
		stdout.Close()
		return e
	}
	a.reset()
	a.runID++
	a.started = time.Now()
	a.lastNotification = a.started
	a.state = "running"
	a.nodes[0].State = "scanning"
	a.control = control
	a.done = make(chan struct{})
	go func() {
		dec := json.NewDecoder(bufio.NewReaderSize(stdout, 64<<10))
		var readErr error
		for {
			var event Event
			e := dec.Decode(&event)
			if e == io.EOF {
				break
			}
			if e != nil {
				readErr = e
				break
			}
			if e = a.apply(event); e != nil {
				readErr = e
				break
			}
		}
		control.Close()
		if readErr != nil {
			_, _ = io.Copy(io.Discard, stdout)
		}
		waitErr := cmd.Wait()
		a.mu.Lock()
		defer a.mu.Unlock()
		cancelled := a.state == "stopping"
		a.control = nil
		a.finished = time.Now()
		if cancelled {
			a.state = "cancelled"
		} else if waitErr != nil || readErr != nil || (a.message != "" || a.messageCode != "") {
			a.state = "error"
			if a.message == "" && a.messageCode == "" {
				a.messageCode = "worker-failed"
				a.message = fmt.Sprintf("Scanner exited: %v %v %s", waitErr, readErr, strings.TrimSpace(stderr.String()))
			}
		} else {
			a.state = "done"
		}
		a.current = ""
		a.nodes[0].State = a.state
		for i := range a.nodes {
			if a.nodes[i].State == "scanning" {
				a.nodes[i].State = "cancelled"
			}
		}
		a.count = uint64(len(a.nodes) - 1)
		a.bytes = a.nodes[0].Allocated
		close(a.done)
	}()
	return nil
}
func (a *app) stopScan() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == "running" {
		a.state = "stopping"
		if a.control != nil {
			_ = a.control.Close()
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
func (a *app) handler() http.Handler {
	web, _ := fs.Sub(assets, "web")
	static := http.FileServer(http.FS(web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != a.host {
			writeAPIError(w, "host-mismatch", "", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Header.Get("Authorization") != "Bearer "+a.token {
				writeAPIError(w, "unauthorized", "", http.StatusUnauthorized)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+a.host {
				writeAPIError(w, "origin-mismatch", "", http.StatusForbidden)
				return
			}
			switch r.URL.Path {
			case "/api/status":
				if r.Method != http.MethodGet {
					writeAPIError(w, "method-not-allowed", "GET", 405)
					return
				}
				a.status(w)
			case "/api/node":
				if r.Method != http.MethodGet {
					writeAPIError(w, "method-not-allowed", "GET", 405)
					return
				}
				a.node(w, r.URL.Query())
			case "/api/issues":
				if r.Method != http.MethodGet {
					writeAPIError(w, "method-not-allowed", "GET", 405)
					return
				}
				a.mu.Lock()
				defer a.mu.Unlock()
				offset := boundedInt(r.URL.Query().Get("offset"), 0, 0, len(a.issues))
				end := min(offset+100, len(a.issues))
				writeJSON(w, map[string]any{"issues": a.issues[offset:end], "total": a.issueCount, "stored": len(a.issues), "offset": offset})
			case "/api/start":
				if r.Method != http.MethodPost {
					writeAPIError(w, "method-not-allowed", "POST", 405)
					return
				}
				if e := a.startScan(); e != nil {
					writeAPIError(w, errorCode(e), errorDetail(e), 409)
					return
				}
				writeJSON(w, map[string]bool{"ok": true})
			case "/api/stop":
				if r.Method != http.MethodPost {
					writeAPIError(w, "method-not-allowed", "POST", 405)
					return
				}
				a.stopScan()
				writeJSON(w, map[string]bool{"ok": true})
			default:
				http.NotFound(w, r)
			}
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeAPIError(w, "method-not-allowed", "GET", 405)
			return
		}
		if r.URL.Path != "/" && r.URL.Path != "/app.js" && r.URL.Path != "/style.css" && r.URL.Path != "/i18n.js" {
			http.NotFound(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})
}
func boundedInt(s string, fallback, lo, hi int) int {
	n, e := strconv.Atoi(s)
	if e != nil {
		return fallback
	}
	return min(max(n, lo), hi)
}
func (a *app) status(w http.ResponseWriter) {
	a.mu.Lock()
	defer a.mu.Unlock()
	elapsed := 0.0
	if !a.started.IsZero() {
		end := time.Now()
		if !a.finished.IsZero() {
			end = a.finished
		}
		elapsed = end.Sub(a.started).Seconds()
	}
	operationSeconds, lastCompletedSeconds, notificationSeconds := 0.0, 0.0, 0.0
	end := time.Now()
	if !a.finished.IsZero() {
		end = a.finished
	}
	if !a.activity.StartedAt.IsZero() {
		operationSeconds = max(0, end.Sub(a.activity.StartedAt).Seconds())
	}
	if !a.activity.LastCompletedAt.IsZero() {
		lastCompletedSeconds = max(0, end.Sub(a.activity.LastCompletedAt).Seconds())
	}
	if !a.lastNotification.IsZero() {
		notificationSeconds = max(0, end.Sub(a.lastNotification).Seconds())
	}
	active := a.state == "running" || a.state == "stopping"
	writeJSON(w, map[string]any{"state": a.state, "message": a.message, "messageCode": a.messageCode, "current": a.current, "count": a.count, "bytes": a.bytes, "elapsed": elapsed, "runID": a.runID, "issues": a.issueCount, "report": a.report, "accounting": a.accounting(), "activity": a.activity, "operationSeconds": operationSeconds, "lastCompletedSeconds": lastCompletedSeconds, "notificationSeconds": notificationSeconds, "waiting": active && a.activity.Operation != "" && operationSeconds >= 10, "notificationStale": active && notificationSeconds >= 5})
}
func (a *app) node(w http.ResponseWriter, q url.Values) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id64, e := strconv.ParseUint(q.Get("id"), 10, 32)
	if e != nil || id64 >= uint64(len(a.nodes)) {
		writeAPIError(w, "node-not-found", "", 404)
		return
	}
	id := uint32(id64)
	n := a.nodes[id]
	n.Path = a.path(id)
	metric := q.Get("metric")
	size := func(id uint32) int64 {
		switch metric {
		case "logical":
			return a.nodes[id].Logical
		case "private":
			n := a.nodes[id]
			if n.Kind != "dir" && n.PrivateMissing > 0 {
				return -1
			}
			return n.PrivateBytes
		default:
			return a.nodes[id].Allocated
		}
	}
	ids := append([]uint32{}, n.Children...)
	sort.Slice(ids, func(i, j int) bool {
		si, sj := size(ids[i]), size(ids[j])
		if si == sj {
			ni, nj := a.nodes[ids[i]].Name, a.nodes[ids[j]].Name
			if ni == nj {
				return ids[i] < ids[j]
			}
			return ni < nj
		}
		return si > sj
	})
	top := []Node{}
	var remainder int64
	for i, c := range ids {
		if i < 80 {
			top = append(top, a.nodes[c])
		} else {
			remainder += max(0, size(c))
		}
	}
	search := strings.ToLower(q.Get("q"))
	filtered := []uint32{}
	for _, c := range ids {
		if search == "" || strings.Contains(strings.ToLower(a.nodes[c].Name), search) {
			filtered = append(filtered, c)
		}
	}
	offset := boundedInt(q.Get("offset"), 0, 0, len(filtered))
	end := min(offset+100, len(filtered))
	children := make([]Node, 0, end-offset)
	for _, c := range filtered[offset:end] {
		v := a.nodes[c]
		v.Path = a.path(c)
		children = append(children, v)
	}
	crumbs := []Node{}
	for c := id; ; {
		v := a.nodes[c]
		v.Path = a.path(c)
		crumbs = append(crumbs, v)
		if c == 0 {
			break
		}
		c = v.Parent
	}
	for i, j := 0, len(crumbs)-1; i < j; i, j = i+1, j-1 {
		crumbs[i], crumbs[j] = crumbs[j], crumbs[i]
	}
	writeJSON(w, map[string]any{"node": n, "children": children, "total": len(filtered), "allChildren": len(ids), "offset": offset, "top": top, "remainder": remainder, "crumbs": crumbs, "runID": a.runID, "clones": a.clonePage(id, q)})
}

type cloneLocation struct {
	ID   uint32 `json:"id"`
	Path string `json:"path"`
}

type clonePage struct {
	Locations []cloneLocation `json:"locations"`
	Total     int             `json:"total"`
	Offset    int             `json:"offset"`
}

// clonePage is called with the app lock held. Group members are added in node ID order.
func (a *app) clonePage(id uint32, q url.Values) *clonePage {
	key, ok := a.cloneByNode[id]
	if !ok {
		return nil
	}
	group := a.cloneGroups[key]
	total := len(group) - 1 // The selected file is not a destination.
	offset := boundedInt(q.Get("cloneOffset"), 0, 0, total)
	end := min(offset+100, total)
	page := &clonePage{Locations: make([]cloneLocation, 0, end-offset), Total: total, Offset: offset}
	selected := sort.Search(len(group), func(i int) bool { return group[i] >= id })
	for i := offset; i < end; i++ {
		index := i
		if i >= selected {
			index++
		}
		peer := group[index]
		page.Locations = append(page.Locations, cloneLocation{ID: peer, Path: a.path(peer)})
	}
	return page
}

func init() { log.SetFlags(0) }
