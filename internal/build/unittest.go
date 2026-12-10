package build

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/eukarya-inc/gofront/internal/chrome"
	"github.com/evanw/esbuild/pkg/api"
)

// testRuntime is the gofront:test module that test files import.
//
//go:embed testruntime/runtime.js
var testRuntime string

// testFile matches the names of browser unit test files, as Vitest's
// default include does.
var testFile = regexp.MustCompile(`\.(test|spec)\.(ts|tsx|js|jsx|mts|mjs)$`)

// FindUnitTests returns the unit test files under dir (*.test.ts(x),
// *.spec.ts(x) and their JavaScript forms), relative to dir, slash-separated
// and sorted. node_modules, dist and hidden folders are left out.
func FindUnitTests(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != dir && (name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if testFile.MatchString(d.Name()) {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(files)
	return files, err
}

// UnitOptions configures RunUnitTests.
type UnitOptions struct {
	Dir    string   // project folder holding index.html
	Files  []string // test files, relative to Dir, as FindUnitTests gives them
	Env    []string // GOFRONT_PUBLIC_* variables become import.meta.env
	Stdout io.Writer
	// Timeout bounds each file, so that a page that never finishes fails
	// instead of hanging; the tests that finished by then are reported. 0
	// means five minutes. Each test has its own, shorter timeout as well.
	Timeout time.Duration
	// CI makes a test file with .only fail, as Vitest does when CI is set.
	CI bool
	// NamePattern, a JavaScript regular expression, runs only the tests
	// whose full names (suites and test, joined by spaces) match it.
	NamePattern string
}

// UnitResult counts the tests RunUnitTests ran.
type UnitResult struct {
	Passed, Failed, Skipped int
	// FailedFiles counts the files that did not run to the end (a bundle
	// that threw on load, a timeout).
	FailedFiles int
}

// OK tells whether every test passed.
func (r *UnitResult) OK() bool { return r.Failed == 0 && r.FailedFiles == 0 }

// RunUnitTests bundles each test file with the gofront:test runtime and
// runs it in its own tab of headless Chrome, as Vitest's browser mode does,
// printing a line for each file and the errors of failed tests. It returns
// an error only when it cannot run the tests (a build error, no Chrome);
// failed tests are in the result.
func RunUnitTests(ctx context.Context, opts UnitOptions) (*UnitResult, error) {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	start := time.Now()
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	opts.Dir = dir
	exe := chrome.Find()
	if exe == "" {
		return nil, errors.New("the frontend tests need Chrome or Chromium: install one, or set GOFRONT_CHROME to its binary")
	}
	assets, buildErrs, err := bundleTests(opts.Dir, opts.Files, opts.Env)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: unitHandler(opts.Dir, opts.Files, assets, opts.CI, opts.NamePattern)}
	go srv.Serve(ln)
	defer srv.Close()
	base := "http://" + ln.Addr().String()

	allocCtx, cancelAlloc := chrome.Allocator(ctx, exe)
	defer cancelAlloc()
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()
	if err := chromedp.Do(browserCtx); err != nil {
		return nil, fmt.Errorf("start Chrome (%s): %w", exe, err)
	}

	locate := sourceLocator(opts.Dir, assets)
	res := &UnitResult{}
	for i, f := range opts.Files {
		// A file that does not build fails alone: it may be another
		// runner's (Playwright's *.spec.ts, say), and the rest still run.
		var fr *fileResult
		if msg, ok := buildErrs[i]; ok {
			fr = &fileResult{Error: "build: " + msg}
		} else {
			fr = runTestFile(browserCtx, fmt.Sprintf("%s/__gofront__/t%d.html", base, i), opts.Timeout)
		}
		report(opts.Stdout, f, fr, res, locate)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	fmt.Fprintf(opts.Stdout, "frontend: %d passed, %d failed, %d skipped in %s (%s)\n",
		res.Passed, res.Failed, res.Skipped, count(len(opts.Files), "file"), time.Since(start).Round(time.Millisecond))
	return res, nil
}

// bundleTests builds each test file into assets/t<i>.js (and t<i>.css when
// it imports CSS), keyed by URL path, one build per file so that a file that
// does not build fails alone; its errors are in buildErrs.
func bundleTests(dir string, files []string, environ []string) (assets map[string][]byte, buildErrs map[int]string, err error) {
	define, err := modeDefines("/", environ, "test")
	if err != nil {
		return nil, nil, err
	}
	outDir := filepath.Join(dir, ".gofront-test") // nothing is written there
	assets = map[string][]byte{}
	buildErrs = map[int]string{}
	others := []api.Plugin{publicURLs("/"), wailsTypedEvents(dir)}
	for i, f := range files {
		r := api.Build(api.BuildOptions{
			AbsWorkingDir:       dir,
			EntryPointsAdvanced: []api.EntryPoint{{InputPath: "gofront-test-entry:" + f, OutputPath: "t" + strconv.Itoa(i)}},
			Bundle:              true,
			Format:              api.FormatESModule,
			Platform:            api.PlatformBrowser,
			// Headless Chrome only, and the mocks module awaits at its top level.
			Target:     api.ES2022,
			JSX:        api.JSXAutomatic,
			Outdir:     filepath.Join(outDir, "assets"),
			EntryNames: "[name]",
			AssetNames: "[name]-[hash]",
			PublicPath: "/assets/",
			Define:     define,
			Loader:     assetLoaders,
			// For the places of errors (sourceLocator); the sources are on
			// disk, so the map need not carry them.
			Sourcemap:      api.SourceMapLinked,
			SourcesContent: api.SourcesContentExclude,
			Plugins:        append([]api.Plugin{testModules(dir, define, others)}, others...),
			LogLevel:       api.LogLevelSilent,
		})
		if len(r.Errors) > 0 {
			msgs := api.FormatMessages(r.Errors, api.FormatMessagesOptions{Kind: api.ErrorMessage})
			buildErrs[i] = strings.TrimSpace(strings.Join(msgs, ""))
			continue
		}
		for _, o := range r.OutputFiles {
			rel, err := filepath.Rel(outDir, o.Path)
			if err != nil {
				return nil, nil, err
			}
			assets["/"+filepath.ToSlash(rel)] = o.Contents
		}
	}
	return assets, buildErrs, nil
}

// testModules gives each test file an entry that loads the runtime, then
// the file's mocks (mocks.go), then the file, which defines its tests, and
// then runs them; and resolves gofront:test to the runtime. Loading the
// runtime first puts the global hooks in place before the file's own
// imports (Testing Library) look for them. A build holds one test file, so
// the plugin keeps that file's mocks. Other plugins (publicURLs,
// wailsTypedEvents) go in plugins, for finding what a mocked module exports.
func testModules(dir string, define map[string]string, plugins []api.Plugin) api.Plugin {
	// mocksModule marks the imports of the mocks module, which get the
	// real modules.
	type mocksModule struct{}
	type mock struct {
		spec    string
		exports []string
		cjs     bool
	}
	return api.Plugin{
		Name: "gofront-test",
		Setup: func(b api.PluginBuild) {
			eventCreate := eventCreateFile(dir)
			if p, err := filepath.EvalSymlinks(eventCreate); err == nil {
				eventCreate = p // as esbuild names it
			}
			// Set by the entry's OnLoad, before any other module resolves.
			var (
				file   string              // the test file's absolute path
				mocks  *fileMocks          // its vi.mock and vi.hoisted statements
				mocked = map[string]mock{} // resolved namespace:path -> mock
			)

			b.OnResolve(api.OnResolveOptions{Filter: `^gofront-test-entry:`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: strings.TrimPrefix(a.Path, "gofront-test-entry:"), Namespace: "gofront-test-entry"}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "gofront-test-entry"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				// As esbuild names it (with symbolic links resolved), to know
				// the file when it loads.
				r := b.Resolve("./"+a.Path, api.ResolveOptions{ResolveDir: dir, Kind: api.ResolveJSImportStatement, PluginData: skip{}})
				if len(r.Errors) > 0 {
					return api.OnLoadResult{}, fmt.Errorf("%s: %s", a.Path, r.Errors[0].Text)
				}
				file = r.Path
				src, err := os.ReadFile(file)
				if err != nil {
					return api.OnLoadResult{}, err
				}
				mocks, err = splitMocks(string(src), loaderOf(file))
				if err != nil {
					return api.OnLoadResult{}, fmt.Errorf("%s: %w", a.Path, err)
				}
				if mocks != nil {
					for _, spec := range mocks.specs {
						if err := addMock(b, dir, file, spec, define, plugins, func(key string, exports []string, cjs bool) {
							mocked[key] = mock{spec, exports, cjs}
						}); err != nil {
							return api.OnLoadResult{}, fmt.Errorf("%s: vi.mock(%q): %w", a.Path, spec, err)
						}
					}
				}
				q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
				js := "import \"gofront:test\";\n"
				if mocks != nil {
					js += "import " + q("./"+a.Path+mocksSuffix) + ";\n"
				}
				js += "import " + q("./"+a.Path) + ";\nimport { __run } from \"gofront:test\";\n__run();\n"
				return api.OnLoadResult{Contents: &js, ResolveDir: dir, Loader: api.LoaderJS}, nil
			})

			// The test file, without its mock statements, and its mocks
			// module. esbuild resolves both as usual, so the file keeps its
			// tsconfig settings.
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "file"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				if a.Path != file || mocks == nil {
					return api.OnLoadResult{}, nil
				}
				q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
				self := q("./" + filepath.Base(file) + mocksSuffix)
				if a.Suffix != mocksSuffix {
					js := mocks.rewrite
					if len(mocks.names) > 0 {
						// At the end, so that line numbers (and a #! line)
						// stay; imports run first wherever they are.
						js += "\n;import { " + strings.Join(mocks.names, ", ") + " } from " + self + ";\n"
					}
					return api.OnLoadResult{Contents: &js, Loader: loaderOf(file)}, nil
				}
				// The statements keep their lines; what they need goes on
				// the first, and the factories run at the end.
				var js strings.Builder
				js.WriteString("import { vi as __vi, __mock, __settleMocks } from \"gofront:test\"; const __originals = {")
				for _, spec := range mocks.specs {
					fmt.Fprintf(&js, " %s: () => import(%s),", q(spec), q(spec))
				}
				js.WriteString(" }; const vi = { ...__vi, mock: (spec, factory) => __mock(spec, factory, __originals[spec]) }; ")
				js.WriteString(mocks.module)
				js.WriteString("\nawait __settleMocks();\n")
				out := js.String()
				return api.OnLoadResult{Contents: &out, Loader: loaderOf(file), PluginData: mocksModule{}}, nil
			})

			b.OnResolve(api.OnResolveOptions{Filter: `^gofront:test$`}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: "gofront:test", Namespace: "gofront-test"}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "gofront-test"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				js := testRuntime
				return api.OnLoadResult{Contents: &js, ResolveDir: dir, Loader: api.LoaderJS}, nil
			})

			// Every other import from a file: when it is a mocked module,
			// the mock. Esbuild then resolves the rest again, as usual.
			b.OnResolve(api.OnResolveOptions{Filter: `.*`, Namespace: "file"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				if len(mocked) == 0 {
					return api.OnResolveResult{}, nil
				}
				switch a.PluginData.(type) {
				case skip, mocksModule:
					return api.OnResolveResult{}, nil
				}
				// The event types that wailsTypedEvents adds to the Wails
				// runtime are part of it: when a factory loads the real
				// runtime, they get the real one too. The data models they
				// import are app code, and get the mock like the rest.
				if eventCreate != "" && a.Importer == eventCreate {
					return api.OnResolveResult{}, nil
				}
				// Returning r for a module that is not mocked would save
				// esbuild's second resolution, but a plugin's result loses
				// the file's tsconfig settings.
				r := b.Resolve(a.Path, api.ResolveOptions{Importer: a.Importer, Namespace: a.Namespace, ResolveDir: a.ResolveDir, Kind: a.Kind, With: a.With, PluginData: skip{}})
				if len(r.Errors) > 0 {
					return api.OnResolveResult{}, nil // esbuild reports it
				}
				m, ok := mocked[r.Namespace+":"+r.Path+r.Suffix]
				if !ok {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: m.spec, Namespace: "gofront-mock", PluginData: m}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "gofront-mock"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				m := a.PluginData.(mock)
				js := mockModule(m.spec, m.exports, m.cjs)
				return api.OnLoadResult{Contents: &js, ResolveDir: dir, Loader: api.LoaderJS}, nil
			})
		},
	}
}

// skip marks the resolutions the plugin asks esbuild for itself.
type skip struct{}

// addMock resolves spec from the test file, as an import and as a require
// (a package may give each its own file), and finds what the module
// exports; add gets each resolution's key.
func addMock(b api.PluginBuild, dir, file, spec string, define map[string]string, plugins []api.Plugin, add func(key string, exports []string, cjs bool)) error {
	var exports []string
	var cjs bool
	for i, kind := range []api.ResolveKind{api.ResolveJSImportStatement, api.ResolveJSRequireCall} {
		r := b.Resolve(spec, api.ResolveOptions{Importer: file, Namespace: "file", ResolveDir: filepath.Dir(file), Kind: kind, PluginData: skip{}})
		if len(r.Errors) > 0 {
			if i == 0 {
				return fmt.Errorf("%s", r.Errors[0].Text)
			}
			continue
		}
		if r.Namespace != "file" || r.External {
			return fmt.Errorf("only files can be mocked; this resolves to %s:%s", r.Namespace, r.Path)
		}
		if i == 0 {
			var err error
			if exports, cjs, err = moduleShape(dir, r.Path, define, plugins); err != nil {
				return err
			}
		}
		add(r.Namespace+":"+r.Path+r.Suffix, exports, cjs)
	}
	return nil
}

// loaderOf picks esbuild's loader for a source file by its extension.
func loaderOf(p string) api.Loader {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".ts", ".mts", ".cts":
		return api.LoaderTS
	case ".tsx":
		return api.LoaderTSX
	case ".jsx":
		return api.LoaderJSX
	}
	return api.LoaderJS
}

// unitHandler serves a page for each test file, the bundles, and public/ at
// the root, as the app sees it.
func unitHandler(dir string, files []string, assets map[string][]byte, ci bool, namePattern string) http.Handler {
	public := http.FileServer(http.Dir(filepath.Join(dir, "public")))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if name, ok := strings.CutPrefix(p, "/__gofront__/"); ok {
			i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "t"), ".html"))
			if err != nil || i < 0 || i >= len(files) || name != "t"+strconv.Itoa(i)+".html" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, unitPage(files[i], i, assets["/assets/t"+strconv.Itoa(i)+".css"] != nil, ci, namePattern))
			return
		}
		if b, ok := assets[p]; ok {
			ct := "application/octet-stream"
			switch path.Ext(p) {
			case ".js":
				ct = "text/javascript; charset=utf-8"
			case ".css":
				ct = "text/css; charset=utf-8"
			default:
				if c := mimeOf(p); c != "" {
					ct = c
				}
			}
			w.Header().Set("Content-Type", ct)
			w.Write(b)
			return
		}
		public.ServeHTTP(w, r)
	})
}

// mimeOf guesses a Content-Type from a file name, for imported assets.
func mimeOf(p string) string {
	switch path.Ext(p) {
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".woff2":
		return "font/woff2"
	case ".wasm":
		return "application/wasm"
	}
	return ""
}

// unitPage is the page of one test file. Its inline script defines the
// promise gofront waits for, and settles it when the bundle fails to load or
// throws before the runtime starts running tests.
func unitPage(file string, i int, css, ci bool, namePattern string) string {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html><head><meta charset=\"utf-8\"><title>" + html.EscapeString(file) + "</title>\n")
	if css {
		fmt.Fprintf(&b, "<link rel=\"stylesheet\" href=\"/assets/t%d.css\">\n", i)
	}
	b.WriteString(`<script>
window.__gofrontDone = new Promise(function (resolve) {
  var done = false;
  window.__gofrontFinish = function (r) {
    if (!done) { done = true; resolve(JSON.stringify(r)); }
  };
});
window.addEventListener("error", function (e) {
  if (!window.__gofrontStarted) window.__gofrontFinish({ tests: [], error: String((e.error && e.error.stack) || e.message) });
});
window.addEventListener("unhandledrejection", function (e) {
  var r = e.reason;
  if (!window.__gofrontStarted) window.__gofrontFinish({ tests: [], error: "unhandled rejection: " + String((r && r.stack) || r) });
});
`)
	if ci {
		b.WriteString("window.__gofrontCI = true;\n")
	}
	if namePattern != "" {
		p, _ := json.Marshal(namePattern)
		// json.Marshal escapes <, so the pattern cannot end the script.
		fmt.Fprintf(&b, "window.__gofrontNamePattern = %s;\n", p)
	}
	b.WriteString("</script>\n")
	fmt.Fprintf(&b, "<script type=\"module\" src=\"/assets/t%d.js\" onerror=\"__gofrontFinish({tests: [], error: 'the test bundle did not load'})\"></script>\n", i)
	b.WriteString("</head><body></body></html>\n")
	return b.String()
}

type testResult struct {
	Name  []string `json:"name"`
	State string   `json:"state"` // pass, fail or skip
	Error string   `json:"error"`
	MS    int      `json:"ms"`
}

type fileResult struct {
	Tests   []testResult `json:"tests"`
	Error   string       `json:"error"`
	console []string
	took    time.Duration
}

// runTestFile opens the page of a test file in a new tab and waits for its
// results, carrying out userEvent's input as it asks.
func runTestFile(browserCtx context.Context, url string, timeout time.Duration) *fileResult {
	start := time.Now()
	fr := &fileResult{}
	tabCtx, cancel := chromedp.NewContext(browserCtx)
	defer cancel()
	if err := chromedp.Do(tabCtx); err != nil {
		fr.Error = "open a tab: " + err.Error()
		return fr
	}
	// The listener keeps its lines apart from fr until the end: chromedp may
	// still deliver an event while the tab closes.
	var mu sync.Mutex
	var lines []string
	closed := false
	// The listener must not run commands itself: input and dialogs go to
	// goroutines.
	_ = chromedp.Listen(tabCtx, func(ev any) {
		switch ev := ev.(type) {
		case *runtime.EventConsoleAPICalled:
			line := consoleLine(ev)
			// React's suggestion to install its DevTools is not the test's
			// output (Vitest runs tests in an iframe, where React stays quiet).
			if strings.Contains(line, "Download the React DevTools") {
				return
			}
			mu.Lock()
			if !closed {
				lines = append(lines, line)
			}
			mu.Unlock()
		case *page.EventJavascriptDialogOpening:
			// A dialog stops the page's scripts; dismiss it, as Vitest's
			// providers do, and say so in the output.
			mu.Lock()
			if !closed {
				lines = append(lines, fmt.Sprintf("%s dialog dismissed: %s", ev.Type, ev.Message))
			}
			mu.Unlock()
			go chromedp.Call(tabCtx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: false})
		case *runtime.EventBindingCalled:
			if ev.Name == "__gofrontCall" {
				go doInput(tabCtx, ev.Payload)
			}
		}
	})
	ctx, cancelT := context.WithTimeout(tabCtx, timeout)
	defer cancelT()
	var out string
	_, err := chromedp.Call(ctx, runtime.AddBinding, runtime.AddBindingParams{Name: "__gofrontCall"})
	if err == nil {
		err = chromedp.Do(ctx, chromedp.Navigate(url))
	}
	if err == nil {
		out, err = chromedp.Run(ctx, chromedp.Evaluate[string]("window.__gofrontDone", chromedp.EvalAwaitPromise))
	}
	fr.took = time.Since(start)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			fr.Error = fmt.Sprintf("the tests did not finish in %s (a test that never ends, or a loop that blocks the page)", timeout)
			// Report the tests that finished.
			pctx, cancelP := context.WithTimeout(tabCtx, 2*time.Second)
			if partial, err := chromedp.Run(pctx, chromedp.Evaluate[string]("JSON.stringify(window.__gofrontResults || [])")); err == nil {
				_ = json.Unmarshal([]byte(partial), &fr.Tests)
			}
			cancelP()
		} else {
			fr.Error = "the page stopped answering: " + err.Error() + " (did a test follow a link or submit a form?)"
		}
	} else if err := json.Unmarshal([]byte(out), fr); err != nil {
		fr.Error = "read the results: " + err.Error()
	}
	mu.Lock()
	closed = true
	fr.console = lines
	mu.Unlock()
	return fr
}

// doInput carries out one userEvent action as real input, and settles the
// page's promise for it.
func doInput(ctx context.Context, payload string) {
	var req struct {
		ID   int     `json:"id"`
		Op   string  `json:"op"`
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
		Text string  `json:"text"`
	}
	var err error
	if err = json.Unmarshal([]byte(payload), &req); err == nil {
		switch req.Op {
		case "click":
			err = chromedp.Do(ctx, chromedp.MouseClickXY(req.X, req.Y))
		case "dblclick":
			// Two clicks, the second counting 2, as a mouse sends them: the
			// page sees click, click and dblclick.
			err = chromedp.Do(ctx, chromedp.MouseClickXY(req.X, req.Y), chromedp.MouseClickXY(req.X, req.Y, chromedp.ClickCount(2)))
		case "hover":
			_, err = chromedp.Call(ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved, X: req.X, Y: req.Y})
		case "keys":
			err = chromedp.Do(ctx, chromedp.KeyEvent(req.Text))
		default:
			err = fmt.Errorf("unknown input %q", req.Op)
		}
	}
	msg := "null"
	if err != nil {
		b, _ := json.Marshal(err.Error())
		msg = string(b)
	}
	// The tab may be gone when the test has timed out; nothing waits then.
	_, _ = chromedp.Run(ctx, chromedp.Evaluate[any](fmt.Sprintf("__gofrontReply(%d, %s)", req.ID, msg)))
}

// consoleLine renders a console call as the DevTools console would, roughly:
// format directives substituted (%c, for CSS, dropped), strings as they are
// and objects from Chrome's preview of them.
func consoleLine(ev *runtime.EventConsoleAPICalled) string {
	args := ev.Args
	var parts []string
	if len(args) > 0 && args[0].Type == runtime.RemoteObjectTypeString {
		// Substitute %s, %d, %o and the like with the arguments that follow.
		format := remoteString(args[0])
		args = args[1:]
		var b strings.Builder
		for i := 0; i < len(format); i++ {
			c := format[i]
			if c != '%' || i+1 == len(format) || !strings.ContainsRune("csdifoO%", rune(format[i+1])) {
				b.WriteByte(c)
				continue
			}
			i++
			switch verb := format[i]; {
			case verb == '%':
				b.WriteByte('%')
			case len(args) == 0:
				b.WriteByte('%')
				b.WriteByte(verb)
			default:
				if verb != 'c' {
					b.WriteString(remoteString(args[0]))
				}
				args = args[1:]
			}
		}
		parts = append(parts, b.String())
	}
	for _, a := range args {
		parts = append(parts, remoteString(a))
	}
	line := strings.Join(parts, " ")
	if t := string(ev.Type); t != "log" {
		line = t + ": " + line
	}
	return line
}

func remoteString(a *runtime.RemoteObject) string {
	switch {
	case a.Type == runtime.RemoteObjectTypeString:
		var s string
		if json.Unmarshal(a.Value, &s) == nil {
			return s
		}
		return string(a.Value)
	case a.Preview != nil:
		return previewString(a.Preview)
	case len(a.Value) > 0:
		return string(a.Value)
	case a.UnserializableValue != "":
		return string(a.UnserializableValue)
	case a.Description != "":
		return a.Description
	}
	return string(a.Type)
}

// previewString renders Chrome's abbreviated preview of an object, such as
// {a: 1, b: Array(2)} or [1, 2, 3].
func previewString(p *runtime.ObjectPreview) string {
	if p.Subtype == "node" || p.Subtype == "error" || p.Subtype == "regexp" || p.Subtype == "date" || p.Type == "function" {
		return p.Description
	}
	var items []string
	array := p.Subtype == runtime.ObjectPreviewSubtypeArray
	for _, prop := range p.Properties {
		v := prop.Value
		if prop.Type == "string" {
			v = strconv.Quote(v)
		}
		if prop.ValuePreview != nil && prop.ValuePreview.Subtype != runtime.ObjectPreviewSubtypeArray && prop.ValuePreview.Type == "object" {
			v = previewString(prop.ValuePreview)
		}
		if array {
			items = append(items, v)
		} else {
			items = append(items, prop.Name+": "+v)
		}
	}
	for _, e := range p.Entries {
		if e.Key != nil {
			items = append(items, previewString(e.Key)+" => "+previewString(e.Value))
		} else {
			items = append(items, previewString(e.Value))
		}
	}
	if p.Overflow {
		items = append(items, "…")
	}
	body := strings.Join(items, ", ")
	switch {
	case array:
		return "[" + body + "]"
	case p.Description != "" && p.Description != "Object":
		return p.Description + " {" + body + "}"
	}
	return "{" + body + "}"
}

// report prints a file's outcome like go test does: one line when it
// passes, and the errors and console output when it does not.
func report(w io.Writer, file string, fr *fileResult, res *UnitResult, locate func(stack string) string) {
	var pass, fail, skip int
	for _, t := range fr.Tests {
		switch t.State {
		case "pass":
			pass++
		case "fail":
			fail++
		default:
			skip++
		}
	}
	res.Passed += pass
	res.Failed += fail
	res.Skipped += skip
	took := fr.took.Round(time.Millisecond)
	if fr.Error == "" && fail == 0 {
		extra := ""
		if skip > 0 {
			extra = fmt.Sprintf(", %d skipped", skip)
		}
		fmt.Fprintf(w, "ok   %s (%s%s) %s\n", file, count(pass, "test"), extra, took)
		return
	}
	fmt.Fprintf(w, "FAIL %s %s\n", file, took)
	for _, t := range fr.Tests {
		if t.State == "fail" {
			fmt.Fprintf(w, "  ✗ %s\n", strings.Join(t.Name, " > "))
			writeIndented(w, "      ", withLocation(t.Error, locate))
		}
	}
	if fr.Error != "" {
		res.FailedFiles++
		writeIndented(w, "    ", withLocation(fr.Error, locate))
	}
	if len(fr.console) > 0 {
		fmt.Fprintln(w, "  console:")
		for _, l := range fr.console {
			writeIndented(w, "    ", l)
		}
	}
}

// stackFrame matches a line of a V8 stack trace, such as
// "    at f (http://127.0.0.1:1234/assets/t0.js:10:5)".
var stackFrame = regexp.MustCompile(`^\s+at .*(:\d+:\d+\)?|\(native\)|<anonymous>\)?)$`)

// trimStack drops the stack frames of an error, which point into the
// bundle rather than the test's source.
func trimStack(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if stackFrame.MatchString(l) {
			continue
		}
		keep = append(keep, l)
	}
	return strings.TrimRight(strings.Join(keep, "\n"), "\n")
}

// withLocation is the errors of s without their stack frames, each with the
// place in the test's sources where it happened, when one is found. An
// error ends with its frames, so a line after a frame starts the next.
func withLocation(s string, locate func(string) string) string {
	var out, msg, frames []string
	flush := func() {
		out = append(out, msg...)
		if loc := locate(strings.Join(frames, "\n")); loc != "" {
			out = append(out, "  at "+loc)
		}
		msg, frames = nil, nil
	}
	for _, l := range strings.Split(s, "\n") {
		if stackFrame.MatchString(l) {
			frames = append(frames, l)
			continue
		}
		if len(frames) > 0 {
			flush()
		}
		msg = append(msg, l)
	}
	flush()
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// bundleFrame matches the place in a test bundle that a stack frame names.
var bundleFrame = regexp.MustCompile(`/assets/t(\d+)\.js:(\d+):(\d+)\)?$`)

// sourceLocator returns a function that finds, in a stack trace, the first
// frame in the test's own sources (not the runtime's, not node_modules), as
// path:line:column relative to dir.
func sourceLocator(dir string, assets map[string][]byte) func(string) string {
	maps := map[string]*sourceMap{}
	// The map's paths are relative to the output folder as bundleTests
	// names it, and lead to the sources with symbolic links resolved.
	mapDir := filepath.Join(dir, ".gofront-test", "assets")
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return func(stack string) string {
		for _, l := range strings.Split(stack, "\n") {
			if !stackFrame.MatchString(l) {
				continue
			}
			f := bundleFrame.FindStringSubmatch(strings.TrimSpace(l))
			if f == nil {
				continue
			}
			key := "/assets/t" + f[1] + ".js.map"
			m, ok := maps[key]
			if !ok {
				if data := assets[key]; data != nil {
					m, _ = parseSourceMap(data)
				}
				maps[key] = m
			}
			if m == nil {
				continue
			}
			line, _ := strconv.Atoi(f[2])
			col, _ := strconv.Atoi(f[3])
			src, sl, sc, ok := m.lookup(line, col)
			if !ok {
				continue
			}
			// Other namespaces (the runtime, mocks) are written ns:path;
			// files as URL paths.
			if strings.Contains(src, ":") || strings.Contains(src, "node_modules/") {
				continue
			}
			if u, err := url.PathUnescape(src); err == nil {
				src = u
			}
			rel, err := filepath.Rel(dir, filepath.Join(mapDir, filepath.FromSlash(src)))
			// A package's own source map may name files outside it, which
			// are not the project's.
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
				continue
			}
			return fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), sl, sc)
		}
		return ""
	}
}

func writeIndented(w io.Writer, indent, s string) {
	for _, l := range strings.Split(s, "\n") {
		fmt.Fprintf(w, "%s%s\n", indent, l)
	}
}

// count writes n things, in the singular for one.
func count(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}
