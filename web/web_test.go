package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/index.html":               {Data: []byte("<html>app</html>")},
		"dist/.gitignore":               {Data: []byte("*\n")},
		"dist/assets/main-AB12CD34.js":  {Data: []byte("console.log(1)")},
		"dist/assets/og.png":            {Data: []byte("png")},
		"dist/.well-known/security.txt": {Data: []byte("Contact: x")},
		"dist/favicon.svg":              {Data: []byte("<svg/>")},
		"dist/docs/guide.v1.html":       {Data: []byte("guide")},
	}
	h := Handler(fsys, "dist")
	get := func(method, path string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, c := range []struct {
		path, body, cache string
		code              int
	}{
		{"/", "<html>app</html>", "no-cache", 200},
		{"/index.html", "<html>app</html>", "no-cache", 200},
		{"/todos/3", "<html>app</html>", "no-cache", 200}, // client-side route
		{"/docs", "<html>app</html>", "no-cache", 200},    // a folder is not a page
		{"/assets/main-AB12CD34.js", "console.log(1)", immutable, 200},
		{"/assets/og.png", "png", "no-cache", 200}, // from public/: not hashed
		{"/.well-known/security.txt", "Contact: x", "no-cache", 200},
		{"/about.html", "<html>app</html>", "no-cache", 200}, // as in gofront dev
		{"/favicon.svg", "<svg/>", "no-cache", 200},
		{"/docs/guide.v1.html", "guide", "no-cache", 200},
		{"/assets/missing.js", "", "", 404},
		{"/.gitignore", "", "", 404},
		{"/docs/../index.html", "<html>app</html>", "no-cache", 200}, // cleaned
	} {
		rec := get(http.MethodGet, c.path)
		if rec.Code != c.code {
			t.Errorf("GET %s = %d, want %d", c.path, rec.Code, c.code)
			continue
		}
		if c.code != 200 {
			continue
		}
		if rec.Body.String() != c.body || rec.Header().Get("Cache-Control") != c.cache {
			t.Errorf("GET %s = %q (Cache-Control %q)", c.path, rec.Body, rec.Header().Get("Cache-Control"))
		}
	}

	etag := get(http.MethodGet, "/").Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if rec := get(http.MethodGet, "/", "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d, want 304", rec.Code)
	}
	if rec := get(http.MethodGet, "/favicon.svg", "Range", "bytes=1-2"); rec.Code != http.StatusPartialContent || rec.Body.String() != "sv" {
		t.Errorf("range = %d %q", rec.Code, rec.Body)
	}
	if rec := get(http.MethodHead, "/"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d bytes", rec.Code, rec.Body.Len())
	}
	if rec := get(http.MethodPost, "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", rec.Code)
	}

	// Not built yet: go build works, pages say what to do.
	empty := Handler(fstest.MapFS{"dist/.gitignore": {Data: []byte("*\n")}}, "dist")
	rec := httptest.NewRecorder()
	empty.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "gofront build --target web") || rec.Header().Get(NotBuiltHeader) == "" {
		t.Errorf("unbuilt = %d %q", rec.Code, rec.Body)
	}
}
