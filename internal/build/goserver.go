package build

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eukarya-inc/gofront/internal/workers"
)

// GoServer is a Go program that the dev server builds, runs and restarts
// when its Go files change, such as the API the app calls. Proxies without
// a target forward to it.
//
// The program gets the port to listen on in $PORT, as on Cloud Run, and
// should listen on it on localhost or every interface. (The templates take
// every interface when $PORT is set, as Cloud Run needs, so in dev the API
// is reachable from the network too, as with --host 0.0.0.0.) It is stopped with
// an interrupt (on Windows, killed) and killed when it has not exited after
// five seconds.
type GoServer struct {
	// Package is the main package to build, as for go build, relative to
	// the project directory: "." or "./cmd/server".
	Package string
	// Stdout and Stderr receive the program's output and go build's
	// errors; nil discards them.
	Stdout, Stderr io.Writer
	// Worker, when set, makes the program a Cloudflare Worker: it is built
	// for js/wasm with its glue and run in workerd instead.
	Worker *Worker
}

// Worker runs a GoServer as a Cloudflare Worker (workers-go) in workerd.
type Worker struct {
	// Workerd is the path of the workerd binary.
	Workerd string
	// Config returns workerd's configuration for the modules built in
	// modulesDir, listening on addr. It is called on each build, so that
	// edits to the files of Watch count.
	Config func(modulesDir, addr string) (string, error)
	// Watch are more files whose changes rebuild the Worker, such as
	// wrangler.jsonc and .dev.vars.
	Watch []string
}

// goRunner builds and runs a GoServer, watching the Go files of the
// packages it is built from that belong to the main module or to modules
// replaced with a local folder, and the go.mod and go.sum of those modules.
type goRunner struct {
	dir     string
	opts    GoServer
	port    int
	env     []string
	goBin   string
	logf    func(string, ...any)
	onBuilt func(errMsg string) // "" when the program was restarted

	// firstDone ends the wait of requests sent before the first build is
	// done; newGoRunner sets it.
	firstDone func()

	mu   sync.Mutex
	proc *goProc       // the running program, nil when gofront stopped it
	up   chan struct{} // closed while no start is under way
}

func newGoRunner(dir string, opts GoServer, port int, env []string, goBin string, logf func(string, ...any)) *goRunner {
	g := &goRunner{dir: dir, opts: opts, port: port, env: env, goBin: goBin, logf: logf}
	g.opts.Package = cmp.Or(g.opts.Package, ".")
	g.firstDone = g.starting()
	return g
}

// wait returns once no start of the program is under way, so that requests
// sent while it restarts reach the new program instead of failing.
func (g *goRunner) wait(ctx context.Context) error {
	g.mu.Lock()
	up := g.up
	g.mu.Unlock()
	select {
	case <-up:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// starting marks a start as under way until the returned func is called.
func (g *goRunner) starting() (done func()) {
	up := make(chan struct{})
	g.mu.Lock()
	g.up = up
	g.mu.Unlock()
	return sync.OnceFunc(func() { close(up) })
}

type goProc struct {
	cmd       *exec.Cmd
	exited    chan struct{}
	err       error // set before exited closes
	listening atomic.Bool
}

// freePort returns a port that is free on 127.0.0.1 now; the program
// listens on it a moment later.
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func (g *goRunner) run(ctx context.Context) {
	defer g.firstDone()
	tmp, err := os.MkdirTemp("", "gofront-dev-go-")
	if err != nil {
		g.onBuilt(fmt.Sprintf("%s: %v", g.what(), err))
		return
	}
	defer os.RemoveAll(tmp) // the binaries of this run only
	defer g.stop()

	var files []string
	running := 1 // the binary slot of the running program
	for n := 0; ; n++ {
		files = g.watched(ctx, files)
		last := stampFiles(files)
		start := time.Now()
		// Builds go to the slot the running program was not started from,
		// so that a build never writes over the binary that runs.
		slot := 1 - running
		bin := filepath.Join(tmp, "server"+strconv.Itoa(slot)+exeSuffix())
		if g.opts.Worker != nil {
			bin = filepath.Join(tmp, "worker"+strconv.Itoa(slot)) // a folder of modules
		}
		if msg := g.build(ctx, bin); ctx.Err() != nil {
			return
		} else if msg != "" {
			if g.opts.Worker != nil {
				g.logf("the worker's build failed; fix it and save to try again")
			} else {
				g.logf("go build failed; fix it and save to try again")
			}
			g.onBuilt(msg)
		} else if err := g.restart(ctx, bin); ctx.Err() != nil {
			return
		} else if err != nil {
			g.logf("%s: %v", g.what(), err)
			g.onBuilt(fmt.Sprintf("%s: %v", g.what(), err))
		} else {
			running = slot
			if n == 0 {
				if g.opts.Worker != nil {
					g.logf("worker %s running in workerd on 127.0.0.1:%d", g.opts.Package, g.port)
				} else {
					g.logf("go server %s listening on 127.0.0.1:%d (PORT=%d)", g.opts.Package, g.port, g.port)
				}
			} else {
				g.logf("%s rebuilt and restarted in %s", g.what(), time.Since(start).Round(time.Millisecond))
			}
			g.onBuilt("")
		}
		g.firstDone()
		if !g.waitChange(ctx, files, last) {
			return
		}
	}
}

// what names the program in messages.
func (g *goRunner) what() string {
	if g.opts.Worker != nil {
		return "worker"
	}
	return "go server"
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// waitChange returns true once the files have changed and stayed the same
// for one poll, so that a save of several files builds once, and false when
// ctx is done.
func (g *goRunner) waitChange(ctx context.Context, files []string, last string) bool {
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	changed := false
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
		now := stampFiles(files)
		if now != last {
			changed, last = true, now
			continue
		}
		if changed {
			return true
		}
	}
}

// build runs go build and returns its errors, "" when it succeeded.
func (g *goRunner) build(ctx context.Context, bin string) string {
	if w := g.opts.Worker; w != nil {
		return g.buildWorker(ctx, w, bin)
	}
	cmd := exec.CommandContext(ctx, g.goBin, "build", "-o", bin, g.opts.Package)
	cmd.Dir, cmd.Env = g.dir, g.env
	out, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = err.Error()
	}
	if g.opts.Stderr != nil {
		fmt.Fprintln(g.opts.Stderr, msg)
	}
	return "go build " + g.opts.Package + ":\n" + msg
}

// buildWorker builds the Worker's modules into dir, with workerd's
// configuration beside them.
func (g *goRunner) buildWorker(ctx context.Context, w *Worker, dir string) string {
	fail := func(msg string) string {
		if g.opts.Stderr != nil {
			fmt.Fprintln(g.opts.Stderr, msg)
		}
		return msg
	}
	err := workers.Build(ctx, workers.BuildOptions{Dir: g.dir, Package: g.opts.Package, Out: dir, GoBin: g.goBin, Env: g.env})
	if err != nil {
		return fail("worker " + g.opts.Package + ": " + err.Error())
	}
	conf, err := w.Config(dir, net.JoinHostPort("127.0.0.1", strconv.Itoa(g.port)))
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "workerd.capnp"), []byte(conf), 0o644)
	}
	if err != nil {
		return fail("worker: " + err.Error())
	}
	return ""
}

// restart stops the running program, starts bin and waits until it listens.
// Requests to the program wait meanwhile.
func (g *goRunner) restart(ctx context.Context, bin string) error {
	done := g.starting()
	defer done()
	g.stop()
	cmd := exec.Command(bin)
	if w := g.opts.Worker; w != nil {
		// --verbose prints the Worker's uncaught errors; console output
		// shows without it.
		cmd = exec.Command(w.Workerd, "serve", filepath.Join(bin, "workerd.capnp"), "--verbose")
	}
	cmd.Dir = g.dir
	cmd.Env = append(slices.Clip(g.env), "PORT="+strconv.Itoa(g.port))
	if g.env == nil {
		cmd.Env = append(os.Environ(), "PORT="+strconv.Itoa(g.port))
	}
	cmd.Stdout, cmd.Stderr = g.opts.Stdout, g.opts.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	p := &goProc{cmd: cmd, exited: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.exited)
	}()
	g.mu.Lock()
	g.proc = p
	g.mu.Unlock()
	go func() {
		<-p.exited
		// A stop by gofront sets g.proc to nil first; anything else is the
		// program's own doing, which the next save rebuilds. A Ctrl-C in the
		// terminal reaches the program too, often before gofront has
		// cancelled ctx: wait a little so as not to report that exit. An
		// exit before listening is reported by waitListening.
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
		if p.listening.Load() && g.procIs(p) {
			g.logf("%s exited (%v); save a Go file to start it again", g.what(), exitText(p.err))
		}
	}()
	if err := g.waitListening(ctx, p); err != nil {
		return err
	}
	p.listening.Store(true)
	return nil
}

func (g *goRunner) procIs(p *goProc) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.proc == p
}

func exitText(err error) string {
	if err == nil {
		return "exit status 0"
	}
	return err.Error()
}

// waitListening waits until the port accepts connections, for at most 30
// seconds: a program may connect to a database or migrate one first.
func (g *goRunner) waitListening(ctx context.Context, p *goProc) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(g.port))
	deadline := time.Now().Add(30 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.exited:
			if g.opts.Worker != nil {
				// workerd says why above: often a compatibility_date newer
				// than the workerd of node_modules supports.
				return fmt.Errorf("workerd exited (%v) before listening; see its message above (a compatibility_date newer than this workerd supports? then update workerd)", exitText(p.err))
			}
			return fmt.Errorf("%s exited (%v) before listening on $PORT", g.opts.Package, exitText(p.err))
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) && g.opts.Worker != nil {
			return fmt.Errorf("workerd does not listen on 127.0.0.1:%d after 30s", g.port)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s does not listen on $PORT (%d) after 30s; it should take its address from $PORT", g.opts.Package, g.port)
		}
	}
}

// stop ends the running program, if any.
func (g *goRunner) stop() {
	g.mu.Lock()
	p := g.proc
	g.proc = nil
	g.mu.Unlock()
	if p == nil {
		return
	}
	select {
	case <-p.exited:
		return
	default:
	}
	if runtime.GOOS == "windows" {
		p.cmd.Process.Kill() // Windows has no interrupt to send another process
	} else {
		p.cmd.Process.Signal(os.Interrupt)
	}
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		g.logf("%s did not stop within 5s; killing it", g.what())
		p.cmd.Process.Kill()
		<-p.exited
	}
}

// listedPackage is what go list -json tells about a package.
type listedPackage struct {
	Dir      string
	GoFiles  []string
	CgoFiles []string
	Module   *struct {
		Main    bool
		GoMod   string
		Replace *struct{ Version string }
	}
}

// watched lists the files to watch. When go list fails (a syntax error in
// a package clause, say) it keeps the previous list, or watches the
// package's folder and go.mod on the first run.
func (g *goRunner) watched(ctx context.Context, prev []string) []string {
	cmd := exec.CommandContext(ctx, g.goBin, "list", "-deps", "-json=Dir,GoFiles,CgoFiles,Module", g.opts.Package)
	cmd.Dir, cmd.Env = g.dir, g.env
	var extra []string
	if w := g.opts.Worker; w != nil {
		// The files of the js/wasm build.
		env := g.env
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = append(slices.Clip(env), "GOOS=js", "GOARCH=wasm")
		extra = w.Watch
	}
	out, err := cmd.Output()
	fallback := func() []string {
		if prev != nil {
			return prev
		}
		return append([]string{filepath.Join(g.dir, g.opts.Package), filepath.Join(g.dir, "go.mod")}, extra...)
	}
	if err != nil {
		return fallback()
	}
	var files []string
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return fallback()
		}
		m := p.Module
		if m == nil || !m.Main && (m.Replace == nil || m.Replace.Version != "") {
			continue // the standard library, or a module from the module cache
		}
		// For a file added or removed; stampFiles reads its Go files.
		files = append(files, p.Dir)
		for _, f := range slices.Concat(p.GoFiles, p.CgoFiles) {
			files = append(files, filepath.Join(p.Dir, f))
		}
		if m.GoMod != "" {
			files = append(files, m.GoMod, filepath.Join(filepath.Dir(m.GoMod), "go.sum"))
		}
	}
	files = append(files, extra...)
	slices.Sort(files)
	return slices.Compact(files)
}

// stampFiles summarizes the modification times and sizes of files. For a
// folder it takes those of its Go files other than tests: the folder's own
// time changes with any file saved by rename, such as package.json, which
// must not restart the server.
func stampFiles(files []string) string {
	var b strings.Builder
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil {
			fmt.Fprintf(&b, "%s -\n", f)
		} else if fi.IsDir() {
			entries, _ := os.ReadDir(f)
			for _, e := range entries {
				name := e.Name()
				if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
					continue
				}
				if fi, err := e.Info(); err == nil {
					fmt.Fprintf(&b, "%s %d %d\n", filepath.Join(f, name), fi.ModTime().UnixNano(), fi.Size())
				}
			}
		} else {
			fmt.Fprintf(&b, "%s %d %d\n", f, fi.ModTime().UnixNano(), fi.Size())
		}
	}
	return b.String()
}
