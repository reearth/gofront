// Package chrome finds and starts the headless Chrome that gofront's tests
// run in: the e2e package and the browser unit tests of gofront test.
package chrome

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/chromedp/chromedp"
)

// Find returns the Chrome or Chromium binary to use, or "".
// GOFRONT_CHROME, when set, must name an existing file.
func Find() string {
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

// Allocator returns a chromedp allocator context that starts the headless
// Chrome at exe.
func Allocator(ctx context.Context, exe string) (context.Context, context.CancelFunc) {
	// A cold first start on a CI runner (fonts, profile, disk) can take
	// longer than chromedp's 30s.
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(exe), chromedp.StartTimeout(60*time.Second))
	if runtime.GOOS == "linux" {
		// Containers, CI runners and Ubuntu 24.04's AppArmor often deny the
		// user namespaces Chrome's sandbox needs. The tests load only the
		// app under test, so they run without it.
		opts = append(opts, chromedp.NoSandbox)
	}
	return chromedp.NewExecAllocator(ctx, opts...)
}

// Start starts the headless Chrome at exe and returns the context of its
// first tab. A start that times out is tried once more: on CI runners the
// first start of a fresh Chrome has now and then hung without a word. The
// context must have no deadline, which would stop the browser itself.
func Start(ctx context.Context, exe string, opts ...chromedp.ContextOption) (context.Context, context.CancelFunc, error) {
	var err error
	for try := 0; try < 2; try++ {
		allocCtx, cancelAlloc := Allocator(ctx, exe)
		browserCtx, cancelBrowser := chromedp.NewContext(allocCtx, opts...)
		if err = chromedp.Do(browserCtx); err == nil {
			return browserCtx, func() { cancelBrowser(); cancelAlloc() }, nil
		}
		cancelBrowser()
		cancelAlloc()
		if !errors.Is(err, chromedp.ErrStartTimeout) || ctx.Err() != nil {
			break
		}
	}
	return nil, nil, err
}
