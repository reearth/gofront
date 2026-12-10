package main

import (
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/e2e"
)

// TestTodos drives the page in headless Chrome against the real handler:
// the embedded build and the API together. Run it with
// "go tool gofront test", which builds the page first.
func TestTodos(t *testing.T) {
	url := e2e.Serve(t, newHandler(newStore()))
	ctx := e2e.Browser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(url+"/"),
		chromedp.WaitVisible(chromedp.CSS("p.empty")),
		chromedp.SendKeys(chromedp.CSS(`input[aria-label="New todo"]`), "Buy milk"),
		chromedp.Click(chromedp.CSS(`button[type="submit"]`)),
		chromedp.WaitVisible(chromedp.CSS("li.todo")),
		chromedp.Click(chromedp.CSS(`li.todo input[type="checkbox"]`)),
		chromedp.WaitVisible(chromedp.CSS("li.todo.done")),
	); err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("li.todo.done label")))
	if err != nil {
		t.Fatal(err)
	}
	if text != "Buy milk" {
		t.Errorf("todo = %q", text)
	}
	if err := chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`button[aria-label="Delete Buy milk"]`)),
		chromedp.WaitVisible(chromedp.CSS("p.empty")),
	); err != nil {
		t.Fatal(err)
	}
}
