// End-to-end tests of the example in headless Chrome. Run them with
// "go tool gofront test", which builds dist/ first.
package app_test

import (
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/e2e"
	"github.com/eukarya-inc/gofront/web"
)

func TestCounter(t *testing.T) {
	url := e2e.Serve(t, web.Handler(os.DirFS("."), "dist"))
	ctx := e2e.Browser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(url+"/"),
		chromedp.Click(chromedp.CSS("button.counter")),
		chromedp.Click(chromedp.CSS("button.counter")),
	); err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("button.counter")))
	if err != nil {
		t.Fatal(err)
	}
	if text != "Clicked 2 times" {
		t.Errorf("counter = %q", text)
	}
}

// TestDeepLink opens a client-side route directly, as a reload or a shared
// link does, and follows a link from there.
func TestDeepLink(t *testing.T) {
	url := e2e.Serve(t, web.Handler(os.DirFS("."), "dist"))
	ctx := e2e.Browser(t)
	if err := chromedp.Do(ctx, chromedp.Navigate(url+"/stack/esbuild")); err != nil {
		t.Fatal(err)
	}
	h1, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("main h1")))
	if err != nil {
		t.Fatal(err)
	}
	if h1 != "esbuild" {
		t.Errorf("heading = %q", h1)
	}
	if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`main a[href="/stack"]`))); err != nil {
		t.Fatal(err)
	}
	h1, err = chromedp.Run(ctx, chromedp.Text(chromedp.CSS("main h1")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h1, "stack") {
		t.Errorf("heading after the link = %q", h1)
	}
}
