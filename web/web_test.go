package web

import (
	"compress/gzip"
	"io"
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

func TestHandlerGzip(t *testing.T) {
	big := strings.Repeat("console.log('hello');\n", 200)
	fsys := fstest.MapFS{
		"index.html":                  {Data: []byte("<html>small</html>")},
		"assets/main-AB12CD34.js":     {Data: []byte(big)},
		"assets/main-AB12CD34.js.map": {Data: []byte(`{"x":"` + strings.Repeat("a", 2000) + `"}`)},
		"photo.png":                   {Data: []byte(strings.Repeat("p", 4000))},
	}
	h := Handler(fsys, ".")
	get := func(path, accept string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := get("/assets/main-AB12CD34.js", "gzip, deflate, br")
	if rec.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") ||
		rec.Header().Get("Vary") != "Accept-Encoding" || rec.Header().Get("Cache-Control") != immutable {
		t.Fatalf("headers = %v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); string(b) != big {
		t.Error("gzip body differs")
	}
	gzTag := rec.Header().Get("ETag")

	plain := get("/assets/main-AB12CD34.js", "")
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != big || plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("identity: %v", plain.Header())
	}
	if tag := plain.Header().Get("ETag"); tag == gzTag || tag == "" {
		t.Errorf("ETags %s and %s", tag, gzTag)
	}
	if rec := get("/assets/main-AB12CD34.js", "gzip", "If-None-Match", gzTag); rec.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d", rec.Code)
	}
	for _, refuse := range []string{"gzip;q=0", "br", "*;q=0", "*, gzip;q=0", "identity"} {
		if rec := get("/assets/main-AB12CD34.js", refuse); rec.Header().Get("Content-Encoding") != "" {
			t.Errorf("Accept-Encoding %q got gzip", refuse)
		}
	}
	for _, accept := range []string{"GZIP", "br;q=1, gzip;q=0.5", "*", "x-gzip"} {
		if rec := get("/assets/main-AB12CD34.js", accept); rec.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("Accept-Encoding %q got no gzip", accept)
		}
	}

	if rec := get("/assets/main-AB12CD34.js.map", "gzip"); rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("source map: %v", rec.Header())
	}
	// Too small to pay, and not text.
	for _, p := range []string{"/", "/photo.png"} {
		if rec := get(p, "gzip"); rec.Header().Get("Content-Encoding") != "" || rec.Code != 200 {
			t.Errorf("%s: %d %v", p, rec.Code, rec.Header())
		}
	}
	if rec := get("/photo.png", "gzip"); rec.Header().Get("Vary") != "" {
		t.Errorf("Vary on an image: %v", rec.Header())
	}
}
