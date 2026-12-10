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
// "go tool gofront test" builds the frontend first and then runs go test.
// Chrome or Chromium must be installed; GOFRONT_CHROME names the binary when
// it is not in a usual place. Without Chrome, tests are skipped under plain
// go test and fail under gofront test, which sets GOFRONT_TEST=1.
package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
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
// come: skipped under plain go test, failed under gofront test, which
// builds first.
func Serve(t testing.TB, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	if res, err := http.Get(srv.URL + "/"); err == nil {
		res.Body.Close()
		if res.Header.Get(web.NotBuiltHeader) != "" {
			stop(t, "the frontend is not built: run \"go tool gofront test\", which builds it first")
		}
	}
	return srv.URL
}

// stop skips the test, or fails it under gofront test.
func stop(t testing.TB, msg string) {
	t.Helper()
	if os.Getenv("GOFRONT_TEST") == "1" {
		t.Fatal(msg)
	}
	t.Skip(msg)
}

// Browser starts headless Chrome for the test and returns a chromedp context
// for its first tab. Chrome stops when the test ends.
func Browser(t testing.TB) context.Context {
	t.Helper()
	exe := FindChrome()
	if exe == "" {
		stop(t, "Chrome not found: install Chrome or Chromium, or set GOFRONT_CHROME to its binary")
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(exe))
	if runtime.GOOS == "linux" {
		// Containers, CI runners and Ubuntu 24.04's AppArmor often deny the
		// user namespaces Chrome's sandbox needs. The tests load only the
		// app under test, so they run without it.
		opts = append(opts, chromedp.NoSandbox)
	}
	ctx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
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
func FindChrome() string {
	if p := os.Getenv("GOFRONT_CHROME"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return ""
		}
		return p
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "headless-shell"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		paths = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if d := os.Getenv(env); d != "" {
				paths = append(paths, filepath.Join(d, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
