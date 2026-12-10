package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

// DevOptions configures Serve.
type DevOptions struct {
	Dir  string // project directory holding index.html
	Base string // URL path the app is served under, as for Build
	// Addr is host:port. When the port is taken, the next free one of the
	// following ten is used unless StrictPort is set.
	Addr       string
	StrictPort bool
	Env        []string // as for Build
	Logf       func(format string, args ...any)
	// Ready is called with the app's URL once the first build is done and
	// the server listens.
	Ready func(url string)
	// Proxies forward requests to other servers, such as the Go API the app
	// calls, so that the page and the API share an origin as in production.
	// Those without a Target forward to Go.
	Proxies []Proxy
	// Go, when set, is a Go program to build, run and restart on changes.
	// It needs a proxy without a Target, which is how requests reach it,
	// or Assets.
	Go *GoServer
	// Assets, when set, routes as Cloudflare does for a Worker (Go) with
	// static assets (the app): requests that match no file of the app go
	// to the Worker.
	Assets *AssetRouting
}

// AssetRouting is how Cloudflare answers requests that match no static
// asset, from wrangler.jsonc's assets.not_found_handling.
type AssetRouting struct {
	// Navigation is what navigations (Sec-Fetch-Mode: navigate) that match
	// no file get: NavigateApp (the app's index.html), Navigate404 (the
	// nearest 404.html of public/, with status 404), or NavigateWorker.
	// Other requests that match no file always go to the Worker.
	Navigation string
}

const (
	NavigateWorker = ""
	NavigateApp    = "single-page-application"
	Navigate404    = "404-page"
)

// Proxy forwards the requests whose URL path is Path or below it
// (Path + "/...") to Target, or to DevOptions.Go when Target is nil, keeping
// the path: with Path "/api" and Target
// http://localhost:8080, /api/todos goes to http://localhost:8080/api/todos.
// The Host header stays the dev server's, as Vite does by default, so that
// the API sees the origin the browser uses (CSRF checks, absolute URLs);
// X-Forwarded-* are set. WebSocket upgrades and streamed responses pass
// through.
type Proxy struct {
	Path   string
	Target *url.URL

	goRun *goRunner // set by Serve for a proxy to DevOptions.Go
}

// ParseProxy reads "/path=target" as for gofront dev --proxy. The target is
// a URL, or ":port" for http://localhost:port. A bare "/path" has no target:
// it goes to the program of --go.
func ParseProxy(s string) (Proxy, error) {
	prefix, target, hasTarget := strings.Cut(s, "=")
	prefix = strings.TrimRight(prefix, "/")
	if !strings.HasPrefix(prefix, "/") {
		return Proxy{}, fmt.Errorf("proxy %q: the path must start with / and not be / itself", s)
	}
	if prefix == eventsPath || strings.HasPrefix(eventsPath, prefix+"/") {
		return Proxy{}, fmt.Errorf("proxy %q: %s is the dev server's own", s, eventsPath)
	}
	if !hasTarget {
		return Proxy{Path: prefix}, nil
	}
	if strings.HasPrefix(target, ":") {
		target = "http://localhost" + target
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Proxy{}, fmt.Errorf("proxy %q: the target must be an http(s) URL or :port", s)
	}
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return Proxy{}, fmt.Errorf("proxy %q: the target is a server, without a path: the request path is kept as it is", s)
	}
	u.Path = ""
	return Proxy{Path: prefix, Target: u}, nil
}

func (p Proxy) matches(urlPath string) bool {
	return urlPath == p.Path || strings.HasPrefix(urlPath, p.Path+"/")
}

// reverseProxy forwards to p.Target, reporting an unreachable target in
// the response and the log.
func (p Proxy) reverseProxy(logf func(string, ...any)) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(p.Target)
			r.Out.Host = r.In.Host
			r.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
				return // the browser went away (a reload, say), not the server
			}
			logf("proxy %s %s -> %s: %v", r.Method, r.URL.Path, p.Target, err)
			http.Error(w, fmt.Sprintf("gofront dev: %s did not answer (%v). Is the server running?", p.Target, err), http.StatusBadGateway)
		},
	}
	if p.goRun == nil {
		return rp
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// While the Go server is being built or restarted, requests wait
		// for it rather than fail.
		if p.goRun.wait(r.Context()) != nil {
			return // the browser went away
		}
		rp.ServeHTTP(w, r)
	})
}

// eventsPath is where pages listen for reloads, outside any base.
const eventsPath = "/__gofront/events"

// devServer serves the latest build from memory. esbuild watches the files
// in the bundle; a poller watches index.html and public/, which esbuild
// does not see.
type devServer struct {
	dir, base, outDir string
	opts              DevOptions
	toGo              *Proxy // the Worker of DevOptions.Assets

	mu       sync.Mutex
	html     string            // index.html as last read
	entries  []*entry          // entries of html
	outputs  map[string]entry  // entry source path -> js and css of the last good build
	files    map[string][]byte // URL path -> built file
	buildErr string            // errors of the last build, "" when it succeeded
	goErr    string            // errors of the last go build or start of DevOptions.Go
	clients  map[chan event]struct{}
	esb      api.BuildContext
	running  []string // entry paths esb builds
}

type event struct{ name, data string }

// Serve runs the development server until ctx is done.
func Serve(ctx context.Context, opts DevOptions) error {
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return err
	}
	base, err := checkBase(opts.Base)
	if err != nil {
		return err
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	opts.Proxies = slices.Clone(opts.Proxies)
	bare := false
	for _, p := range opts.Proxies {
		if p.Target != nil {
			continue
		}
		if opts.Go == nil {
			return fmt.Errorf("proxy %s has no target: give one (%s=:8080), or run your server with --go", p.Path, p.Path)
		}
		bare = true
	}
	if opts.Assets != nil && opts.Go == nil {
		return errors.New("asset routing needs the Worker in DevOptions.Go")
	}
	if opts.Assets != nil && base != "/" {
		// On Cloudflare the assets are at / (deploy builds them so).
		return fmt.Errorf("--base %s: a Worker's assets are served at /", base)
	}
	var goRun *goRunner
	var toGo *Proxy // the Worker of asset routing
	if opts.Go != nil {
		if !bare && opts.Assets == nil {
			return errors.New("--go needs a --proxy without a target, such as --proxy /api, to route requests to the Go server")
		}
		goBin, err := exec.LookPath("go")
		if err != nil {
			return fmt.Errorf("go not found on PATH: %w", err)
		}
		port, err := freePort()
		if err != nil {
			return err
		}
		goRun = newGoRunner(dir, *opts.Go, port, opts.Env, goBin, opts.Logf)
		target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
		for i, p := range opts.Proxies {
			if p.Target == nil {
				opts.Proxies[i].Target = target
				opts.Proxies[i].goRun = goRun
			}
		}
		if opts.Assets != nil {
			toGo = &Proxy{Target: target, goRun: goRun}
		}
	}
	for _, p := range opts.Proxies {
		// The app lives at base and its files at base + "assets/".
		for _, own := range []string{base, base + "assets/"} {
			if strings.HasPrefix(own, p.Path+"/") {
				return fmt.Errorf("proxy %s would hide the app's own %s", p.Path, own)
			}
		}
	}
	s := &devServer{
		dir: dir, base: base, opts: opts, toGo: toGo,
		// Never written: esbuild runs with Write false. It only names the
		// output paths, which become URL paths under base.
		outDir:  filepath.Join(dir, ".gofront-dev"),
		files:   map[string][]byte{},
		outputs: map[string]entry{},
		clients: map[chan event]struct{}{},
	}
	if err := s.loadHTML(); err != nil {
		return err
	}
	if err := s.restart(); err != nil {
		return err
	}
	// Runs after the poller has stopped, so that no restart is under way.
	defer func() {
		s.mu.Lock()
		esb := s.esb
		s.mu.Unlock()
		esb.Dispose()
	}()

	lns, err := listen(opts.Addr, opts.StrictPort)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	srv := &http.Server{Handler: s.handler(done), ReadHeaderTimeout: 10 * time.Second}
	serveErr := make(chan error, len(lns))
	for _, ln := range lns {
		go func() { serveErr <- srv.Serve(ln) }()
	}

	if opts.Ready != nil {
		opts.Ready("http://" + displayAddr(opts.Addr, lns[0].Addr().String()) + base)
	}
	pollCtx, stopPoll := context.WithCancel(ctx)
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		s.poll(pollCtx)
	}()
	defer func() {
		stopPoll()
		<-polled
	}()
	if goRun != nil {
		goRun.onBuilt = s.goBuilt
		goRan := make(chan struct{})
		go func() {
			defer close(goRan)
			goRun.run(pollCtx)
		}()
		defer func() {
			stopPoll()
			<-goRan // the program is stopped
		}()
	}

	select {
	case <-ctx.Done():
	case err := <-serveErr:
		return err
	}
	close(done) // ends the event streams, which Shutdown would wait for
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srv.Close() // a client that does not let go; stopping is what was asked
	}
	return nil
}

// listen listens on addr. When the port cannot be used it moves on to the
// next ones, unless strict. For "localhost" it listens on both loopback
// addresses where IPv6 is available: a browser may resolve localhost to ::1,
// and another server holding [::1]:port must count as the port being taken.
// (Errors are not checked for "address in use": Windows has its own code.)
func listen(addr string, strict bool) ([]net.Listener, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("port %q: %w", portStr, err)
	}
	hosts := []string{host}
	if host == "localhost" {
		hosts = []string{"127.0.0.1"}
		if ln, err := net.Listen("tcp", "[::1]:0"); err == nil {
			ln.Close()
			hosts = append(hosts, "::1")
		}
	}
	tries := 11
	if strict || port == 0 {
		tries = 1
	}
	var firstErr error
	for i := range tries {
		lns, err := listenAll(hosts, port+i)
		if err == nil {
			return lns, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if tries > 1 {
		return nil, fmt.Errorf("ports %d to %d cannot be used: %w", port, port+tries-1, firstErr)
	}
	return nil, firstErr
}

// listenAll listens on port of every host, or on none. Port 0 picks a free
// port on the first host and uses it for the others.
func listenAll(hosts []string, port int) ([]net.Listener, error) {
	var lns []net.Listener
	for _, h := range hosts {
		ln, err := net.Listen("tcp", net.JoinHostPort(h, strconv.Itoa(port)))
		if err != nil {
			for _, l := range lns {
				l.Close()
			}
			return nil, err
		}
		port = ln.Addr().(*net.TCPAddr).Port
		lns = append(lns, ln)
	}
	return lns, nil
}

// displayAddr names the requested host with the port actually used, showing
// an unspecified host ("", 0.0.0.0, ::) as localhost.
func displayAddr(requested, actual string) string {
	host, _, err := net.SplitHostPort(requested)
	_, port, err2 := net.SplitHostPort(actual)
	if err != nil || err2 != nil {
		return actual
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

// loadHTML reads index.html and its entries.
func (s *devServer) loadHTML() error {
	b, err := os.ReadFile(filepath.Join(s.dir, "index.html"))
	if err != nil {
		return err
	}
	entries, err := findEntries(string(b))
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.html, s.entries = string(b), entries
	return nil
}

// restart starts an esbuild context for the entries of the current
// index.html, waits for its first build and then drops the previous context.
// When it fails the previous one keeps running, and the poller tries again on
// the next change.
func (s *devServer) restart() error {
	s.mu.Lock()
	entries := s.entries
	s.mu.Unlock()

	define, err := defines(s.base, s.opts.Env, true)
	if err != nil {
		return err
	}
	bo := esbuildOptions(s.dir, s.outDir, s.base, entries, define)
	bo.Sourcemap = api.SourceMapLinked
	// Without the hash that build uses, entries with the same file name in
	// different folders need their folder to stay apart.
	bo.EntryNames = "[dir]/[name]"
	bo.Write = false
	built := make(chan struct{})
	var once sync.Once
	var start time.Time
	bo.Plugins = append(bo.Plugins, api.Plugin{
		Name: "gofront-dev",
		Setup: func(b api.PluginBuild) {
			b.OnStart(func() (api.OnStartResult, error) {
				start = time.Now()
				return api.OnStartResult{}, nil
			})
			b.OnEnd(func(r *api.BuildResult) (api.OnEndResult, error) {
				first := false
				once.Do(func() { first = true })
				s.update(r, entries, first, time.Since(start))
				if first {
					close(built)
				}
				return api.OnEndResult{}, nil
			})
		},
	})
	esb, cerr := api.Context(bo)
	if cerr != nil {
		return fmt.Errorf("start esbuild: %s", cerr.Errors[0].Text)
	}
	if err := esb.Watch(api.WatchOptions{}); err != nil {
		esb.Dispose()
		return err
	}
	<-built // a watch always runs a first build
	s.mu.Lock()
	old := s.esb
	s.esb, s.running = esb, entryPaths(entries)
	s.mu.Unlock()
	if old != nil {
		old.Dispose()
	}
	return nil
}

func entryPaths(entries []*entry) []string {
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.path
	}
	return paths
}

// update takes a finished build: its files on success, its errors otherwise.
// Pages reload on every build but the first.
func (s *devServer) update(r *api.BuildResult, entries []*entry, first bool, took time.Duration) {
	if len(r.Errors) > 0 {
		msg := strings.Join(api.FormatMessages(r.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage}), "\n")
		s.mu.Lock()
		s.buildErr = msg
		pending := s.pendingErrors()
		s.mu.Unlock()
		s.broadcast(event{"build-error", pending})
		return // esbuild has logged the errors
	}
	files := map[string][]byte{}
	for _, f := range r.OutputFiles {
		rel, err := filepath.Rel(s.outDir, f.Path)
		if err != nil {
			continue
		}
		files[s.base+filepath.ToSlash(rel)] = f.Contents
	}
	filled := make([]*entry, len(entries))
	for i, e := range entries {
		filled[i] = &entry{path: e.path}
	}
	if err := matchOutputs(r.Metafile, s.dir, s.outDir, filled); err != nil {
		s.opts.Logf("%v", err)
		return
	}
	outputs := map[string]entry{}
	for _, e := range filled {
		outputs[e.path] = *e
	}
	s.mu.Lock()
	s.files, s.outputs, s.buildErr = files, outputs, ""
	s.mu.Unlock()
	if !first {
		s.opts.Logf("rebuilt in %s", took.Round(time.Millisecond))
		s.broadcast(event{"reload", ""})
	}
}

// goBuilt takes the outcome of building and starting DevOptions.Go: pages
// show the errors, or reload once the new program listens.
func (s *devServer) goBuilt(errMsg string) {
	s.mu.Lock()
	s.goErr = errMsg
	pending := s.pendingErrors()
	s.mu.Unlock()
	if errMsg != "" {
		s.broadcast(event{"build-error", pending})
		return
	}
	s.broadcast(event{"reload", ""})
}

// pendingErrors returns the errors pages are to show, "" when there are none.
// Call with s.mu held.
func (s *devServer) pendingErrors() string {
	var errs []string
	for _, e := range []string{s.buildErr, s.goErr} {
		if e != "" {
			errs = append(errs, e)
		}
	}
	return strings.Join(errs, "\n\n")
}

func (s *devServer) broadcast(ev event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		select {
		case c <- ev:
		default: // the page is not keeping up; it gets the next one
		}
	}
}

// poll watches index.html and public/, which esbuild does not watch.
func (s *devServer) poll(ctx context.Context) {
	last := s.stamp()
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := s.stamp()
		if now == last {
			continue
		}
		htmlChanged := now.html != last.html
		last = now
		if !htmlChanged {
			s.broadcast(event{"reload", ""})
			continue
		}
		if err := s.loadHTML(); err != nil {
			s.opts.Logf("index.html: %v", err)
			continue
		}
		s.mu.Lock()
		same := slices.Equal(entryPaths(s.entries), s.running)
		s.mu.Unlock()
		if !same { // other entry points: esbuild needs a new context
			if err := s.restart(); err != nil {
				s.opts.Logf("%v", err)
				continue
			}
		}
		s.broadcast(event{"reload", ""})
	}
}

type stamp struct {
	html   string // modification time and size
	public string
}

// stamp summarizes the modification times of index.html and public/. It
// walks all of public/ each time, which is cheap for the asset folders of a
// frontend; a large one would want a file system watcher.
func (s *devServer) stamp() stamp {
	var st stamp
	if fi, err := os.Stat(filepath.Join(s.dir, "index.html")); err == nil {
		st.html = fmt.Sprint(fi.ModTime().UnixNano(), fi.Size())
	}
	var b strings.Builder
	_ = filepath.WalkDir(filepath.Join(s.dir, "public"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", p, fi.ModTime().UnixNano(), fi.Size())
		}
		return nil
	})
	st.public = b.String()
	return st
}

func (s *devServer) handler(done <-chan struct{}) http.Handler {
	proxies := make([]http.Handler, len(s.opts.Proxies))
	for i, p := range s.opts.Proxies {
		proxies[i] = p.reverseProxy(s.opts.Logf)
	}
	var worker http.Handler
	if s.toGo != nil {
		rp := s.toGo.reverseProxy(s.opts.Logf)
		worker = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The Worker's own Cache-Control, not dev's no-store.
			w.Header().Del("Cache-Control")
			rp.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		for i, px := range s.opts.Proxies {
			if px.matches(p) {
				proxies[i].ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		if p == eventsPath {
			s.serveEvents(w, r, done)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if worker != nil {
				worker.ServeHTTP(w, r) // assets answer GET and HEAD only
				return
			}
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasPrefix(p, s.base) {
			if p+"/" == s.base || p == "/" {
				http.Redirect(w, r, s.base, http.StatusFound)
				return
			}
			http.Error(w, fmt.Sprintf("not found: the app is served under %s", s.base), http.StatusNotFound)
			return
		}

		s.mu.Lock()
		body, built := s.files[p]
		s.mu.Unlock()
		if built {
			serveBytes(w, r, p, body)
			return
		}
		rel := path.Clean("/" + strings.TrimPrefix(p, s.base))
		if rel != "/" && rel != "/index.html" {
			// OpenInRoot refuses paths that leave public/, including ones
			// with "\" that Windows reads as a separator. (Unlike build,
			// it also refuses symlinks pointing outside public/.)
			if f, err := os.OpenInRoot(filepath.Join(s.dir, "public"), strings.TrimPrefix(rel, "/")); err == nil {
				defer f.Close()
				if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
					http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
					return
				}
			}
		}
		if worker != nil && (rel == "/" || rel == "/index.html") {
			serveBytes(w, r, "index.html", []byte(s.page())) // an asset too
			return
		}
		if worker != nil && !strings.HasSuffix(rel, ".html") {
			// html_handling's default: /about is about.html or
			// about/index.html. (Its redirects, such as /about.html to
			// /about, are not reproduced.)
			for _, c := range []string{rel + ".html", rel + "/index.html"} {
				if f, err := os.OpenInRoot(filepath.Join(s.dir, "public"), strings.TrimPrefix(c, "/")); err == nil {
					defer f.Close()
					if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
						http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
						return
					}
				}
			}
		}
		if worker != nil {
			// Cloudflare: the Worker answers what no asset does, except
			// navigations under single-page-application or 404-page.
			// A file the app has not built yet goes there too, as on
			// Cloudflare; the page asks again once it reloads.
			navigate := r.Header.Get("Sec-Fetch-Mode") == "navigate"
			switch {
			case navigate && s.opts.Assets.Navigation == NavigateApp:
				serveBytes(w, r, "index.html", []byte(s.page()))
			case navigate && s.opts.Assets.Navigation == Navigate404:
				// The search starts in the folder the URL names.
				from := path.Dir(rel)
				if strings.HasSuffix(p, "/") {
					from = rel
				}
				s.serve404(w, r, from)
			default:
				worker.ServeHTTP(w, r)
			}
			return
		}
		// Paths without an extension are client-side routes: they get the
		// app, as with --spa-fallback on a static host.
		if ext := path.Ext(rel); ext != "" && ext != ".html" {
			http.NotFound(w, r)
			return
		}
		serveBytes(w, r, "index.html", []byte(s.page()))
	})
}

// serve404 answers with the 404.html of public/ nearest to the folder from
// (in it or above), as Cloudflare's 404-page handling does, or a bare 404.
// The page comes as it is, without the reload client.
func (s *devServer) serve404(w http.ResponseWriter, r *http.Request, from string) {
	root, err := os.OpenRoot(filepath.Join(s.dir, "public"))
	if err == nil {
		defer root.Close()
		for d := from; ; d = path.Dir(d) {
			if b, err := root.ReadFile(strings.TrimPrefix(path.Join(d, "404.html"), "/")); err == nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusNotFound)
				if r.Method != http.MethodHead {
					w.Write(b)
				}
				return
			}
			if d == "/" || d == "." {
				break
			}
		}
	}
	http.NotFound(w, r)
}

// page returns index.html with the built entries and the reload client.
func (s *devServer) page() string {
	s.mu.Lock()
	entries := make([]*entry, len(s.entries))
	for i, e := range s.entries {
		out := s.outputs[e.path]
		entries[i] = &entry{tag: e.tag, path: e.path, js: out.js, css: out.css}
	}
	html := rewriteHTML(s.html, s.base, entries)
	s.mu.Unlock()
	if i := strings.Index(strings.ToLower(html), "</head>"); i >= 0 {
		return html[:i] + reloadClient + html[i:]
	}
	return reloadClient + html
}

func serveBytes(w http.ResponseWriter, r *http.Request, name string, body []byte) {
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func (s *devServer) serveEvents(w http.ResponseWriter, r *http.Request, done <-chan struct{}) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	c := make(chan event, 4)
	s.mu.Lock()
	s.clients[c] = struct{}{}
	pending := s.pendingErrors()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
	}()

	send := func(ev event) {
		fmt.Fprintf(w, "event: %s\n", ev.name)
		for line := range strings.SplitSeq(ev.data, "\n") {
			fmt.Fprintf(w, "data: %s\n", line)
		}
		fmt.Fprint(w, "\n")
		flusher.Flush()
	}
	send(event{"connected", ""})
	if pending != "" {
		send(event{"build-error", pending})
	}
	keepAlive := time.NewTicker(30 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case ev := <-c:
			send(ev)
		case <-keepAlive.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		case <-r.Context().Done():
			return
		case <-done:
			return
		}
	}
}

// reloadClient reloads the page after a rebuild, shows build errors over
// the page, and reloads when the server comes back after a restart.
const reloadClient = `<script type="module">
const es = new EventSource("` + eventsPath + `");
let lost = false;
es.addEventListener("connected", () => { if (lost) location.reload(); });
es.addEventListener("reload", () => location.reload());
es.addEventListener("build-error", (e) => {
  let box = document.getElementById("gofront-error");
  if (!box) {
    box = document.createElement("pre");
    box.id = "gofront-error";
    box.style.cssText = "position:fixed;inset:0;z-index:2147483647;margin:0;padding:24px;overflow:auto;" +
      "background:rgba(24,24,27,.94);color:#fca5a5;font:13px/1.5 ui-monospace,monospace;white-space:pre-wrap";
    document.body.append(box);
  }
  box.textContent = e.data;
});
es.onerror = () => { lost = true; };
</script>
`
