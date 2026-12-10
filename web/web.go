// Package web serves a frontend built by "gofront build --target web" from a
// Go program, typically from an embed.FS so that the program is a single
// binary:
//
//	//go:generate go tool gofront build --target web
//
//	//go:embed all:dist
//	var dist embed.FS
//
//	func main() {
//		mux := http.NewServeMux()
//		mux.HandleFunc("GET /api/hello", hello)
//		mux.Handle("/", web.Handler(dist, "dist"))
//		log.Fatal(http.ListenAndServe(":8080", mux))
//	}
//
// To serve the app under a path such as /app/, build with --base /app/ and
// mount the handler with http.StripPrefix("/app", ...).
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Handler serves the files of the build in fsys under dir ("." for the root
// of fsys).
//
//   - Files that esbuild named with a content hash (assets/<name>-<HASH>.<ext>)
//     are cached for a year; everything else, index.html first, is
//     revalidated on every request (with an ETag, so unchanged files cost a
//     304). A file you put in public/assets/ keeps its name and so is
//     revalidated too.
//   - A path without a file extension, or ending in .html, that names no
//     file gets index.html, so that client-side routes such as /todos/3 load
//     the app, as in gofront dev; other missing paths get 404.
//   - Dot files (the build's .gitignore) are not served, except under
//     /.well-known/.
//   - ETags are computed once per file, so fsys must not change while the
//     handler serves it: an embed.FS, or a build folder that is not rebuilt.
//   - Text files (HTML, JavaScript, CSS, JSON, SVG, source maps, WebAssembly
//     and the like) of 1 KiB or more are sent gzip-compressed to clients that
//     accept it. Each is compressed once, on its first request, and kept in
//     memory.
//   - Until the frontend is built, every page answers 503 saying so, which
//     lets "go build" and "go vet" work on a fresh clone. The response
//     carries the header NotBuiltHeader, which the e2e package checks.
func Handler(fsys fs.FS, dir string) http.Handler {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		// fs.Sub fails only for an invalid dir, a programming error.
		panic("web: " + err.Error())
	}
	return &handler{fsys: sub, tags: map[string]string{}, gz: map[string]*gzipped{}}
}

// NotBuiltHeader marks the 503 that Handler answers before the frontend is
// built.
const NotBuiltHeader = "Gofront-Not-Built"

type handler struct {
	fsys fs.FS

	mu   sync.Mutex
	tags map[string]string   // file name -> ETag
	gz   map[string]*gzipped // file name -> its compressed form
}

// immutable is the Cache-Control of hashed asset files.
const immutable = "public, max-age=31536000, immutable"

// hashed matches the names esbuild gives build outputs ([name]-[hash]).
var hashed = regexp.MustCompile(`^assets/.+-[A-Z0-9]{8}\.[a-z0-9]+$`)

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	for i, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") && !(i == 0 && part == ".well-known") {
			http.NotFound(w, r)
			return
		}
	}

	f, err := h.open(name)
	if errors.Is(err, fs.ErrNotExist) {
		if ext := path.Ext(name); ext != "" && ext != ".html" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		f, err = h.open(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set(NotBuiltHeader, "1")
		http.Error(w, "The frontend is not built: run \"go tool gofront build --target web\" (or go generate) and build the program again.",
			http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	if hashed.MatchString(name) {
		w.Header().Set("Cache-Control", immutable)
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	tag, err := h.etag(name, f)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	// An embed.FS has no modification times; the ETag does the revalidation.
	ctype, ok := compressible[path.Ext(name)]
	if !ok {
		w.Header().Set("ETag", tag)
		http.ServeContent(w, r, name, time.Time{}, f)
		return
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if ctype == "" {
		ctype = mime.TypeByExtension(path.Ext(name))
	}
	w.Header().Set("Content-Type", ctype)
	var gz []byte
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		if gz, err = h.gzip(name, f); err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
	}
	if gz == nil {
		w.Header().Set("ETag", tag)
		http.ServeContent(w, r, name, time.Time{}, f)
		return
	}
	// The compressed bytes are another representation, with an ETag of
	// their own, so that a cache never answers one with the other.
	w.Header().Set("ETag", strings.TrimSuffix(tag, `"`)+`-gz"`)
	w.Header().Set("Content-Encoding", "gzip")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(gz))
}

// compressible maps the extensions of text files to their Content-Type,
// "" for the one mime.TypeByExtension gives. Images other than SVG, fonts
// (WOFF2 is compressed already) and media are left as they are.
var compressible = map[string]string{
	".html":        "",
	".js":          "",
	".mjs":         "",
	".css":         "",
	".json":        "",
	".map":         "application/json",
	".svg":         "",
	".txt":         "",
	".xml":         "",
	".wasm":        "",
	".webmanifest": "application/manifest+json",
}

// minGzipSize is the size below which compressing is not worth a header.
const minGzipSize = 1024

// gzipped is a file compressed once, by the first request that wants it;
// requests at the same time wait for it rather than compress it again.
type gzipped struct {
	once sync.Once
	b    []byte // nil when compressing does not pay
	err  error
}

// gzip returns the compressed file, or nil when the file is too small or
// does not get smaller by a tenth.
func (h *handler) gzip(name string, f file) ([]byte, error) {
	h.mu.Lock()
	z, ok := h.gz[name]
	if !ok {
		z = &gzipped{}
		h.gz[name] = z
	}
	h.mu.Unlock()
	z.once.Do(func() { z.b, z.err = compress(f) })
	if z.err != nil {
		h.mu.Lock()
		delete(h.gz, name) // the next request tries again
		h.mu.Unlock()
		return nil, z.err
	}
	if z.b == nil {
		return nil, nil
	}
	return z.b, nil
}

func compress(f file) ([]byte, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if len(raw) < minGzipSize {
		return nil, nil
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(raw)
	zw.Close()
	if buf.Len() >= len(raw)*9/10 {
		return nil, nil
	}
	return buf.Bytes(), nil
}

// acceptsGzip reads an Accept-Encoding header: gzip is accepted when it is
// listed, or "*" is and gzip is not, with a q-value above 0.
func acceptsGzip(header string) bool {
	star := false
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(part, ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "x-gzip" && coding != "*" {
			continue
		}
		q := 1.0
		for p := range strings.SplitSeq(params, ";") {
			k, v, ok := strings.Cut(p, "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		if coding == "*" {
			star = q > 0
			continue
		}
		return q > 0
	}
	return star
}

// file is what ServeContent reads: the files of embed.FS and os.DirFS are
// seekable.
type file interface {
	fs.File
	io.ReadSeeker
}

// open opens a regular file; a folder or a file that cannot seek counts as
// missing.
func (h *handler) open(name string) (file, error) {
	f, err := h.fsys.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	rs, seekable := f.(file)
	if err != nil || !st.Mode().IsRegular() || !seekable {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return rs, nil
}

// etag returns the ETag of name, hashing f once and rewinding it.
func (h *handler) etag(name string, f file) (string, error) {
	h.mu.Lock()
	t, ok := h.tags[name]
	h.mu.Unlock()
	if ok {
		return t, nil
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	t = `"` + base64.RawURLEncoding.EncodeToString(sum.Sum(nil)[:12]) + `"`
	h.mu.Lock()
	h.tags[name] = t
	h.mu.Unlock()
	return t, nil
}
