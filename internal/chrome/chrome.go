// Package chrome finds and starts the headless Chrome that gofront's tests
// run in: the e2e package and the browser unit tests of gofront test.
package chrome

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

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
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(exe))
	if runtime.GOOS == "linux" {
		// Containers, CI runners and Ubuntu 24.04's AppArmor often deny the
		// user namespaces Chrome's sandbox needs. The tests load only the
		// app under test, so they run without it.
		opts = append(opts, chromedp.NoSandbox)
	}
	return chromedp.NewExecAllocator(ctx, opts...)
}
