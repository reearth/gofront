package e2e

import (
	"io"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/web"
)

func TestBrowser(t *testing.T) {
	url := Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<!doctype html><button onclick="this.textContent='clicked'">click</button>`)
	}))
	ctx := Browser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(url),
		chromedp.Click(chromedp.CSS("button")),
	); err != nil {
		t.Fatal(err)
	}
	text, err := chromedp.Run(ctx, chromedp.Text(chromedp.CSS("button")))
	if err != nil {
		t.Fatal(err)
	}
	if text != "clicked" {
		t.Errorf("button text = %q", text)
	}
}

func TestServeNotBuilt(t *testing.T) {
	t.Setenv("GOFRONT_TEST", "")
	skipped := false
	t.Run("unbuilt", func(t *testing.T) {
		defer func() { skipped = t.Skipped() }()
		Serve(t, web.Handler(fstest.MapFS{"dist/.gitignore": {}}, "dist"))
	})
	if !skipped {
		t.Error("a test against an unbuilt frontend was not skipped")
	}
}
