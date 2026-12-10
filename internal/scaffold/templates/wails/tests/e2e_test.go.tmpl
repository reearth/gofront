// Package tests drives the app in headless Chrome: the page, the bindings
// and the Go services together. Run it with
//
//	go tool gofront test -frontend frontend -tags purego ./...
//
// which builds the page first. It runs the app as Wails's server build
// (-tags server), which serves the window's content over HTTP, so neither a
// window nor a C compiler is needed. It lives in its own package so that it
// is not a test of package main, whose test binary would be the desktop
// build of the app.
package tests

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/e2e"
)

func TestGreet(t *testing.T) {
	// Without the page, Wails serves a default page of its own.
	e2e.RequireBuilt(t, "../frontend/dist/index.html")
	// Set by wails3 dev, these would point the app at the dev server or
	// another address.
	t.Setenv("FRONTEND_DEVSERVER_URL", "")
	t.Setenv("WAILS_SERVER_HOST", "")
	// purego too: on Linux, some Wails packages use cgo and GTK even in the
	// server build unless it is set.
	url := e2e.ServeProgram(t, "..", "WAILS_SERVER_PORT", "-tags", "server,purego")
	ctx := e2e.Browser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(url+"/"),
		chromedp.SendKeys(chromedp.CSS(`input[aria-label="Your name"]`), "Wails"),
		chromedp.Click(chromedp.CSS(`button[type="submit"]`)),
		chromedp.WaitVisible(chromedp.CSS("p.greeting")),
	); err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("p.greeting")))
	if err != nil {
		t.Fatal(err)
	}
	if text != "Hello, Wails!" {
		t.Errorf("greeting = %q", text)
	}
}
