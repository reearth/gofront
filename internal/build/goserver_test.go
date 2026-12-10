package build

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const goServerSource = `package main

import (
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/api/v", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(VERSION)) })
	http.ListenAndServe("localhost:"+os.Getenv("PORT"), nil)
}
`

// syncBuffer is a log the dev server and the test share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestServeGo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go program")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`)
	write("src/main.ts", "console.log(1);")
	write("go.mod", "module example.com/app\n\ngo 1.26\n")
	write("main.go", strings.Replace(goServerSource, "VERSION", `"v1"`, 1))
	write("version.go", "package main\n")

	api, _ := ParseProxy("/api")
	var log syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, DevOptions{
			Dir: dir, Addr: "127.0.0.1:0", Env: os.Environ(),
			Proxies: []Proxy{api},
			Go:      &GoServer{Stdout: &log, Stderr: &log},
			Logf:    func(f string, a ...any) { log.Write(fmt.Appendf(nil, f+"\n", a...)) },
			Ready:   func(u string) { ready <- u },
		})
	}()
	var base string
	select {
	case base = <-ready:
	case err := <-served:
		t.Fatal(err)
	case <-time.After(20 * time.Second):
		t.Fatal("dev server did not start")
	}
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()

	waitFor := func(want string) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		var got string
		for time.Now().Before(deadline) {
			if res, err := http.Get(base + "api/v"); err == nil {
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if got = string(b); got == want {
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("GET /api/v = %q, want %q\nlog:\n%s", got, want, log.String())
	}
	waitFor("v1")

	// A change in another file of the package, and a new file.
	write("main.go", strings.Replace(goServerSource, "VERSION", "version", 1))
	write("version.go", "package main\n\nconst version = \"v2\"\n")
	waitFor("v2")
	write("extra.go", "package main\n\nfunc init() { http.HandleFunc(\"/api/extra\", nil) }\n") // does not compile
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(log.String(), "go build failed") {
		if time.Now().After(deadline) {
			t.Fatalf("no build error\nlog:\n%s", log.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitFor("v2") // the last good program keeps running
	write("extra.go", "package main\n\nconst _ = version\n")
	write("version.go", "package main\n\nconst version = \"v3\"\n")
	waitFor("v3")
}

func TestStampFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+time.Now().String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go")
	before := stampFiles([]string{dir})
	for _, name := range []string{"package.json", "main_test.go", ".#main.go", "_x.go"} {
		write(name)
	}
	if stampFiles([]string{dir}) != before {
		t.Error("a file other than a Go source changed the stamp")
	}
	write("main.go") // saved in place
	if stampFiles([]string{dir}) == before {
		t.Error("an edit of main.go did not change the stamp")
	}
}

func TestServeAssetRouting(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go program")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":             `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`,
		"src/main.ts":            "console.log(1);",
		"public/about.html":      "about",
		"public/404.html":        "missing",
		"public/a/b/404.html":    "missing b",
		"public/docs/index.html": "docs",
		"public/v1.2.html":       "v1.2",
		"public/robots.txt":      "robots",
		"go.mod":                 "module example.com/app\n\ngo 1.26\n",
		"main.go": `package main

import (
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		w.Write([]byte("worker " + r.Method + " " + r.URL.Path))
	})
	http.ListenAndServe("localhost:"+os.Getenv("PORT"), nil)
}
`,
	} {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The assets are at /, as on Cloudflare.
	if err := Serve(context.Background(), DevOptions{Dir: dir, Base: "/app/", Go: &GoServer{}, Assets: &AssetRouting{}}); err == nil {
		t.Error("a base other than / is accepted")
	}
	var log syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	served := make(chan error, 1)
	api, _ := ParseProxy("/api") // run_worker_first
	go func() {
		served <- Serve(ctx, DevOptions{
			Dir: dir, Addr: "127.0.0.1:0", Env: os.Environ(),
			Proxies: []Proxy{api},
			Go:      &GoServer{Stdout: &log, Stderr: &log},
			Assets:  &AssetRouting{Navigation: NavigateApp},
			Logf:    func(f string, a ...any) { log.Write(fmt.Appendf(nil, f+"\n", a...)) },
			Ready:   func(u string) { ready <- u },
		})
	}()
	var base string
	select {
	case base = <-ready:
	case err := <-served:
		t.Fatal(err)
	case <-time.After(20 * time.Second):
		t.Fatal("dev server did not start")
	}
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()

	var cacheControl []string
	get := func(method, p string, navigate bool) string {
		t.Helper()
		req, _ := http.NewRequest(method, base+strings.TrimPrefix(p, "/"), nil)
		if navigate {
			req.Header.Set("Sec-Fetch-Mode", "navigate")
		}
		client := &http.Client{Timeout: 60 * time.Second}
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v\nlog:\n%s", method, p, err, log.String())
		}
		defer res.Body.Close()
		cacheControl = res.Header.Values("Cache-Control")
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	// The Worker's first build.
	for deadline := time.Now().Add(60 * time.Second); !strings.HasPrefix(get("GET", "/api/x", false), "worker"); {
		if time.Now().After(deadline) {
			t.Fatalf("the Worker did not start\nlog:\n%s", log.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, c := range []struct {
		method, path string
		navigate     bool
		want         string
	}{
		{"GET", "/api/x", false, "worker GET /api/x"}, // fetch: no asset, so the Worker
		{"GET", "/feed.json", false, "worker GET /feed.json"},
		{"POST", "/about", false, "worker POST /about"}, // assets answer GET only
		{"GET", "/todos/1", true, "/assets/main.js"},    // a navigation gets the app
		{"GET", "/", false, "/assets/main.js"},
		{"GET", "/about", false, "about"},                 // html_handling: about.html
		{"GET", "/docs", false, "docs"},                   // docs/index.html
		{"GET", "/v1.2", false, "v1.2"},                   // v1.2.html
		{"GET", "/robots.txt", true, "robots"},            // public/ comes first
		{"GET", "/todos/1", false, "worker GET /todos/1"}, // not a navigation
	} {
		if got := get(c.method, c.path, c.navigate); !strings.Contains(got, c.want) {
			t.Errorf("%s %s (navigate %v) = %q, want %q", c.method, c.path, c.navigate, got, c.want)
		}
	}

	// The Worker's Cache-Control, alone, through the fallback.
	get("GET", "/nope", false)
	if !slices.Equal(cacheControl, []string{"max-age=60"}) {
		t.Errorf("Cache-Control = %q", cacheControl)
	}
	if got := get("HEAD", "/nope", false); got != "" {
		t.Errorf("HEAD = %q", got)
	}

	// 404-page: the nearest 404.html.
	s := &devServer{dir: dir}
	for from, want := range map[string]string{"/a/b": "missing b", "/a/b/c": "missing b", "/a": "missing", "/": "missing"} {
		rec := httptest.NewRecorder()
		s.serve404(rec, httptest.NewRequest("GET", "/x", nil), from)
		if rec.Code != 404 || rec.Body.String() != want {
			t.Errorf("serve404 from %s = %d %q, want %q", from, rec.Code, rec.Body.String(), want)
		}
	}
}
