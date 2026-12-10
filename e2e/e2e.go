// Package e2e runs end-to-end tests of a gofront app in headless Chrome,
// written as Go tests with chromedp:
//
//	func TestCounter(t *testing.T) {
//		url := e2e.Serve(t, web.Handler(os.DirFS("."), "dist"))
//		ctx := e2e.Browser(t)
//		if err := chromedp.Do(ctx,
//			chromedp.Navigate(url),
//			chromedp.Click(chromedp.CSS("button.counter")),
//		); err != nil {
//			t.Fatal(err)
//		}
//		text, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("button.counter")))
//		...
//	}
//
// Build the frontend before go test: "go tool gofront build", or go generate
// for a Go server that embeds it. Chrome or Chromium must be installed;
// GOFRONT_CHROME names the binary when it is not in a usual place. Without
// Chrome or the built frontend, the tests are skipped, and fail when CI is
// set (as CI services set it) or GOFRONT_E2E=1, so that a CI run does not
// pass without them.
package e2e

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/internal/chrome"
	"github.com/eukarya-inc/gofront/web"
)

// Timeout bounds the context Browser returns, so that a selector that never
// matches fails the test instead of hanging until go test's own timeout.
var Timeout = 2 * time.Minute

// Serve serves h on a local address for the duration of the test and
// returns its URL, without a trailing slash.
//
// When h serves a frontend that is not built yet (web.Handler's 503), the
// test stops at once, rather than waiting for page elements that never
// come: skipped, or failed in CI (see the package documentation).
func Serve(t testing.TB, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	if res, err := http.Get(srv.URL + "/"); err == nil {
		res.Body.Close()
		if res.Header.Get(web.NotBuiltHeader) != "" {
			stop(t, "the frontend is not built: run \"go tool gofront build\" (or go generate) first")
		}
	}
	return srv.URL
}

// ServeProgram builds the Go main package pkg (relative to the test's
// folder, as for go build) with buildFlags, runs it with the number of a
// free port in the environment variable portEnv, and returns its URL, without
// a trailing slash, once it listens there. The program is interrupted (on
// Windows, killed) when the test ends, and its output goes to the test log.
//
// The program inherits the test's environment, which can change what it
// does (a Wails app, for one, follows FRONTEND_DEVSERVER_URL); clear such
// variables with t.Setenv first. On Linux the program dies with the test
// binary; elsewhere a test binary that is killed leaves it running.
//
// It is for programs that serve the app themselves, such as a Wails app in
// server mode:
//
//	url := e2e.ServeProgram(t, ".", "WAILS_SERVER_PORT", "-tags", "server")
//
// As Serve does, it stops the test when the frontend is not built, when the
// program answers / with web.Handler's 503 or with 404. A program that
// answers with a page of its own then (Wails does) needs RequireBuilt.
func ServeProgram(t testing.TB, pkg, portEnv string, buildFlags ...string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("go not found on PATH: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "app")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command(goBin, append(append([]string{"build"}, buildFlags...), "-o", bin, pkg)...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, out)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()

	// Another process may take the port before the program does; the
	// program then fails to listen and the test says so.
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), portEnv+"="+port)
	cmd.SysProcAttr = sysProcAttr()
	log := &logWriter{t: t}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var waitErr error // set before exited closes
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		if runtime.GOOS == "windows" {
			cmd.Process.Kill()
		} else {
			cmd.Process.Signal(os.Interrupt)
		}
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
		log.close()
	})

	url := "http://localhost:" + port
	client := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	for {
		res, err := client.Get(url + "/")
		if err == nil {
			res.Body.Close()
			if res.Header.Get(web.NotBuiltHeader) != "" || res.StatusCode == http.StatusNotFound {
				stop(t, "the frontend is not built: run \"go tool gofront build\" (or go generate) first")
			}
			return url
		}
		select {
		case <-exited:
			t.Fatalf("%s exited before listening on $%s: %v", pkg, portEnv, waitErr)
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s does not listen on $%s (%s) after 30s", pkg, portEnv, port)
		}
	}
}

// logWriter passes a program's output to the test log, line by line, until
// the test's cleanup closes it.
type logWriter struct {
	t      testing.TB
	mu     sync.Mutex
	buf    []byte
	closed bool
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.t.Log(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *logWriter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.t.Log(string(w.buf))
	}
	w.closed = true
}

// RequireBuilt stops the test, as Serve does for an unbuilt frontend, when
// the file at path (the built index.html, say) does not exist.
func RequireBuilt(t testing.TB, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		stop(t, "the frontend is not built ("+path+" is missing): run \"go tool gofront build\" (or go generate) first")
	}
}

// stop skips the test, or fails it in CI.
func stop(t testing.TB, msg string) {
	t.Helper()
	if strict() {
		t.Fatal(msg)
	}
	t.Skip(msg)
}

// strict tells whether a test that cannot run must fail: with GOFRONT_E2E=1,
// or CI set to anything but false (GOFRONT_E2E=0 overrides it).
func strict() bool {
	switch os.Getenv("GOFRONT_E2E") {
	case "1":
		return true
	case "0":
		return false
	}
	ci := os.Getenv("CI")
	return ci != "" && !strings.EqualFold(ci, "false") && ci != "0"
}

// Browser starts headless Chrome for the test and returns a chromedp context
// for its first tab. Chrome stops when the test ends.
func Browser(t testing.TB) context.Context {
	t.Helper()
	exe := FindChrome()
	if exe == "" {
		stop(t, "Chrome not found: install Chrome or Chromium, or set GOFRONT_CHROME to its binary")
	}
	ctx, cancelAlloc := chrome.Allocator(context.Background(), exe)
	ctx, cancelTab := chromedp.NewContext(ctx, chromedp.WithErrorf(t.Logf))
	t.Cleanup(func() {
		cancelTab()
		cancelAlloc()
	})
	// The first run starts Chrome and must not have a deadline, which would
	// stop the browser itself; the deadline goes on a context derived after.
	if err := chromedp.Do(ctx); err != nil {
		t.Fatalf("start Chrome (%s): %v (run it by hand with --headless to see why)", exe, err)
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	t.Cleanup(cancel)
	return ctx
}

// FindChrome returns the Chrome or Chromium binary to use, or "".
// GOFRONT_CHROME, when set, must name an existing file.
func FindChrome() string { return chrome.Find() }
