package build

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestServe(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", `<html><head><link rel="icon" href="/icon.svg"></head><body><script type="module" src="/src/main.ts"></script></body></html>`)
	write("src/main.ts", `import "./style.css"; console.log("dev=" + import.meta.env.DEV);`)
	write("src/style.css", `body { color: red }`)
	write("public/robots.txt", "User-agent: *")
	write("secret.txt", "secret")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "public", "leak.txt")); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, DevOptions{Dir: dir, Base: "/app/", Addr: "127.0.0.1:0", Ready: func(u string) { ready <- u }})
	}()
	var url string
	select {
	case url = <-ready:
	case err := <-served:
		t.Fatal(err)
	case <-time.After(20 * time.Second):
		t.Fatal("dev server did not start")
	}
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()
	root := strings.TrimSuffix(url, "/app/")

	get := func(path string) (int, string) {
		t.Helper()
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Get(root + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for _, path := range []string{"/app/", "/app/deep/route"} {
		code, body := get(path)
		for _, want := range []string{`src="/app/assets/main.js"`, `href="/app/assets/main.css"`, `href="/app/icon.svg"`, eventsPath} {
			if code != 200 || !strings.Contains(body, want) {
				t.Errorf("GET %s = %d, missing %s:\n%s", path, code, want, body)
			}
		}
	}
	if code, body := get("/app/assets/main.js"); code != 200 || !strings.Contains(body, `"dev=true"`) {
		t.Errorf("main.js = %d:\n%s", code, body)
	}
	if code, body := get("/app/robots.txt"); code != 200 || body != "User-agent: *" {
		t.Errorf("robots.txt = %d %q", code, body)
	}
	if code, _ := get("/app/missing.png"); code != 404 {
		t.Errorf("missing.png = %d, want 404", code)
	}
	for _, p := range []string{"/app/%2e%2e/secret.txt", "/app/..%2fsecret.txt", "/app/..%5csecret.txt", "/app/leak.txt"} {
		if code, body := get(p); code == 200 || strings.Contains(body, "secret") {
			t.Errorf("GET %s = %d %q: a file outside public/ was served", p, code, body)
		}
	}
	if code, _ := get("/"); code != http.StatusFound {
		t.Errorf("/ = %d, want a redirect to the base", code)
	}

	// A source change reaches open pages as a reload event.
	res, err := http.Get(root + eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	events := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				events <- name
			}
		}
	}()
	waitEvent := func(want string) {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case got := <-events:
				if got == want {
					return
				}
			case <-timeout:
				t.Fatalf("no %q event", want)
			}
		}
	}
	waitEvent("connected")
	write("src/main.ts", `console.log("edited");`)
	waitEvent("reload")
	if _, body := get("/app/assets/main.js"); !strings.Contains(body, "edited") {
		t.Errorf("main.js after the edit:\n%s", body)
	}
	write("src/main.ts", `console.log(;`)
	waitEvent("build-error")
	write("public/robots.txt", "changed")
	waitEvent("reload")

	// Another entry script in index.html restarts esbuild for it.
	write("src/other.ts", `console.log("other");`)
	write("index.html", `<html><head></head><body><script type="module" src="/src/other.ts"></script></body></html>`)
	waitEvent("reload")
	if _, body := get("/app/"); !strings.Contains(body, `src="/app/assets/other.js"`) {
		t.Errorf("page after the entry change:\n%s", body)
	}
	if _, body := get("/app/assets/other.js"); !strings.Contains(body, `"other"`) {
		t.Errorf("other.js:\n%s", body)
	}
}
