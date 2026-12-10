package build

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
