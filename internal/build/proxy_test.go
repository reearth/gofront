package build

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeProxy(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "api "+r.Method+" "+r.URL.Path+" host="+r.Host)
	}))
	defer api.Close()
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close() // nothing listens there now

	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":  `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`,
		"src/main.ts": "console.log(1);",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var proxies []Proxy
	for _, s := range []string{"/api=" + api.URL, "/down/=" + dead.URL} {
		p, err := ParseProxy(s)
		if err != nil {
			t.Fatal(err)
		}
		proxies = append(proxies, p)
	}

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, DevOptions{Dir: dir, Addr: "127.0.0.1:0", Proxies: proxies, Ready: func(u string) { ready <- u }})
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
		<-served
	}()
	base = strings.TrimSuffix(base, "/")

	do := func(method, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	host := strings.TrimPrefix(base, "http://")
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api", "api GET /api host=" + host},
		{"POST", "/api/todos?x=1", "api POST /api/todos host=" + host},
	} {
		if code, body := do(c.method, c.path); code != 200 || body != c.want {
			t.Errorf("%s %s = %d %q, want %q", c.method, c.path, code, body, c.want)
		}
	}
	// /apis is not below /api: it is a client-side route of the app.
	if code, body := do("GET", "/apis"); code != 200 || !strings.Contains(body, "<script") {
		t.Errorf("GET /apis = %d %q", code, body)
	}
	if code, body := do("GET", "/down/x"); code != http.StatusBadGateway || !strings.Contains(body, "Is the server running?") {
		t.Errorf("GET /down/x = %d %q", code, body)
	}
}

func TestParseProxy(t *testing.T) {
	p, err := ParseProxy("/api/=:8080")
	if err != nil || p.Path != "/api" || p.Target.String() != "http://localhost:8080" {
		t.Errorf("ParseProxy = %+v, %v", p, err)
	}
	if p, err := ParseProxy("/api/"); err != nil || p.Path != "/api" || p.Target != nil {
		t.Errorf("bare ParseProxy = %+v, %v", p, err)
	}
	for _, bad := range []string{"api", "/", "api=:8080", "/=:8080", "//=:8080", "/api=http://h/v1", "/api=ftp://x", "/api=localhost:8080", "/__gofront=:8080", "/__gofront/events=:1"} {
		if _, err := ParseProxy(bad); err == nil {
			t.Errorf("ParseProxy(%q) succeeded", bad)
		}
	}
}

func TestServeProxyHidingApp(t *testing.T) {
	for _, c := range []struct{ base, proxy string }{{"/app/", "/app=:1"}, {"/", "/assets=:1"}} {
		p, err := ParseProxy(c.proxy)
		if err != nil {
			t.Fatal(err)
		}
		err = Serve(context.Background(), DevOptions{Dir: t.TempDir(), Base: c.base, Addr: "127.0.0.1:0", Proxies: []Proxy{p}})
		if err == nil || !strings.Contains(err.Error(), "would hide") {
			t.Errorf("base %s, proxy %s: %v", c.base, c.proxy, err)
		}
	}
}

func TestServeProxyNeedsGo(t *testing.T) {
	bare, _ := ParseProxy("/api")
	err := Serve(context.Background(), DevOptions{Dir: t.TempDir(), Addr: "127.0.0.1:0", Proxies: []Proxy{bare}})
	if err == nil || !strings.Contains(err.Error(), "--go") {
		t.Errorf("bare proxy without --go: %v", err)
	}
	withTarget, _ := ParseProxy("/api=:1")
	err = Serve(context.Background(), DevOptions{Dir: t.TempDir(), Addr: "127.0.0.1:0", Proxies: []Proxy{withTarget}, Go: &GoServer{}})
	if err == nil || !strings.Contains(err.Error(), "without a target") {
		t.Errorf("--go without a bare proxy: %v", err)
	}
}
