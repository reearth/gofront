// Package build bundles a frontend project with the esbuild Go API.
//
// The project layout follows Vite's conventions: index.html at the project
// root names the entry modules, public/ is copied as is, and the output goes
// to dist/ with hashed file names under dist/assets/.
package build

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// EnvPrefix marks the environment variables exposed to the frontend as
// import.meta.env.*. Anything else stays out of the bundle.
const EnvPrefix = "GOFRONT_PUBLIC_"

// Options configures Build.
type Options struct {
	Dir    string // project directory holding index.html
	OutDir string // output directory, relative to Dir unless absolute
	// Base is the URL path the site is served under, such as "/repo/" for a
	// GitHub Pages project site.
	Base string
	// SPAFallback also writes index.html as 404.html, which static hosts such
	// as GitHub Pages serve for unknown paths, so that deep links reach the
	// client-side router.
	SPAFallback bool
	// Target is TargetStatic (the default) or TargetWeb.
	Target    string
	Minify    bool
	Sourcemap bool
	// Env holds environment variables; those starting with EnvPrefix are
	// exposed. Typically os.Environ().
	Env []string
}

// Build targets.
const (
	// TargetStatic is for static hosts such as GitHub Pages.
	TargetStatic = "static"
	// TargetWeb is for embedding in a Go program served by the web package
	// (gofront/web). The output folder gets a .gitignore that keeps the
	// folder, and only that file, in the repository, so that
	// "//go:embed all:dist" compiles on a fresh clone before any build.
	TargetWeb = "web"
)

// webGitignore is the .gitignore of a TargetWeb build.
const webGitignore = `# Written by "gofront build --target web". Commit this file: it keeps this
# folder in the repository, so that //go:embed compiles before the frontend
# is built. The build output itself stays out of git.
*
!.gitignore
`

// File is one output file.
type File struct {
	Path string // relative to the output directory, slash-separated
	Size int64
}

// Result describes a build.
type Result struct {
	OutDir string
	Files  []File
}

// Build bundles the project.
func Build(opts Options) (*Result, error) {
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return nil, err
	}
	outDir := opts.OutDir
	if outDir == "" {
		outDir = "dist"
	}
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(dir, outDir)
	}
	if err := checkOutDir(dir, outDir); err != nil {
		return nil, err
	}
	base, err := checkBase(opts.Base)
	if err != nil {
		return nil, err
	}
	switch opts.Target {
	case "", TargetStatic:
	case TargetWeb:
		if opts.SPAFallback {
			return nil, fmt.Errorf("--spa-fallback is for static hosts; with --target web the Go server routes deep links to the app")
		}
	default:
		return nil, fmt.Errorf("unknown target %q (want %s or %s)", opts.Target, TargetStatic, TargetWeb)
	}

	htmlBytes, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return nil, err
	}
	html := string(htmlBytes)
	entries, err := findEntries(html)
	if err != nil {
		return nil, err
	}

	if err := clearOutDir(outDir); err != nil {
		return nil, err
	}
	// public/ first, so that a built file wins over a stray public file of the
	// same name.
	if err := copyDir(filepath.Join(dir, "public"), outDir); err != nil {
		return nil, err
	}

	define, err := defines(base, opts.Env, false)
	if err != nil {
		return nil, err
	}
	sourcemap := api.SourceMapNone
	if opts.Sourcemap {
		sourcemap = api.SourceMapLinked
	}
	bo := esbuildOptions(dir, outDir, base, entries, define)
	bo.EntryNames = "[name]-[hash]"
	bo.MinifyWhitespace, bo.MinifyIdentifiers, bo.MinifySyntax = opts.Minify, opts.Minify, opts.Minify
	bo.Sourcemap = sourcemap
	bo.Write = true
	res := api.Build(bo)
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("build failed with %d error(s)", len(res.Errors))
	}

	if err := matchOutputs(res.Metafile, dir, outDir, entries); err != nil {
		return nil, err
	}
	html = rewriteHTML(html, base, entries)
	if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(html), 0o644); err != nil {
		return nil, err
	}
	if opts.SPAFallback {
		if err := os.WriteFile(filepath.Join(outDir, "404.html"), []byte(html), 0o644); err != nil {
			return nil, err
		}
	}
	if opts.Target == TargetWeb {
		if err := os.WriteFile(filepath.Join(outDir, ".gitignore"), []byte(webGitignore), 0o644); err != nil {
			return nil, err
		}
	}
	return summarize(outDir)
}

// esbuildOptions are the options build and dev share. Output goes under
// outDir/assets and is served from base + "assets/".
func esbuildOptions(dir, outDir, base string, entries []*entry, define map[string]string) api.BuildOptions {
	entryPoints := make([]string, len(entries))
	for i, e := range entries {
		entryPoints[i] = e.path
	}
	return api.BuildOptions{
		AbsWorkingDir: dir,
		EntryPoints:   entryPoints,
		Bundle:        true,
		// No code splitting yet: with it, CSS imported from a lazily loaded
		// chunk becomes a file that nothing loads (Vite injects it at
		// runtime). Dynamic import() still works; it stays in the one bundle.
		Splitting:  false,
		Format:     api.FormatESModule,
		Platform:   api.PlatformBrowser,
		Target:     api.ES2020,
		JSX:        api.JSXAutomatic,
		Outdir:     filepath.Join(outDir, "assets"),
		EntryNames: "[name]",
		ChunkNames: "chunk-[hash]",
		AssetNames: "[name]-[hash]",
		PublicPath: base + "assets/",
		Define:     define,
		Loader:     assetLoaders,
		Plugins:    []api.Plugin{publicURLs(base), wailsTypedEvents(dir)},
		Metafile:   true,
		LogLevel:   api.LogLevelWarning,
	}
}

// checkBase normalizes base, refusing what is not a URL path.
func checkBase(base string) (string, error) {
	if strings.Contains(base, "://") || strings.HasPrefix(base, ".") {
		return "", fmt.Errorf("--base %q: give a URL path such as /repo/; full URLs and relative bases are not supported", base)
	}
	return NormalizeBase(base), nil
}

// NormalizeBase makes base start and end with "/". An empty base is "/".
func NormalizeBase(base string) string {
	base = "/" + strings.Trim(base, "/") + "/"
	if base == "//" {
		return "/"
	}
	return base
}

// assetLoaders makes imported images and fonts separate files, referenced by
// URL, as Vite does.
var assetLoaders = func() map[string]api.Loader {
	m := map[string]api.Loader{}
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico",
		".woff", ".woff2", ".ttf", ".otf", ".eot", ".mp3", ".mp4", ".webm", ".wasm"} {
		m[ext] = api.LoaderFile
	}
	return m
}()

var identifier = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

// publicURLs resolves root-relative url() references in CSS, such as
// url(/fonts/x.woff2), to files served from public/: they stay external and
// move under base. esbuild would otherwise look for them on disk and fail.
func publicURLs(base string) api.Plugin {
	return api.Plugin{
		Name: "gofront-public-urls",
		Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `^/[^/]`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind != api.ResolveCSSURLToken && args.Kind != api.ResolveCSSImportRule {
					return api.OnResolveResult{}, nil // let esbuild handle it
				}
				return api.OnResolveResult{Path: base + strings.TrimPrefix(args.Path, "/"), External: true}, nil
			})
		},
	}
}

// defines exposes the build mode and GOFRONT_PUBLIC_* variables as
// import.meta.env, plus process.env.NODE_ENV, which React and other libraries
// read to drop development-only code (or, in dev, to keep their warnings).
func defines(base string, environ []string, dev bool) (map[string]string, error) {
	mode := "production"
	if dev {
		mode = "development"
	}
	return modeDefines(base, environ, mode)
}

// modeDefines is defines for a mode by name; the browser unit tests use
// "test", as Vitest does, which is a development build for React.
func modeDefines(base string, environ []string, mode string) (map[string]string, error) {
	dev := mode != "production"
	env := map[string]any{
		"MODE":     mode,
		"PROD":     !dev,
		"DEV":      dev,
		"BASE_URL": base,
	}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		// A name that is not an identifier cannot be read as
		// import.meta.env.NAME, and esbuild rejects it as a define key.
		if ok && strings.HasPrefix(k, EnvPrefix) && identifier.MatchString(k) {
			env[k] = v
		}
	}
	d := map[string]string{"process.env.NODE_ENV": `"` + mode + `"`}
	whole, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	// The whole object serves code that reads import.meta.env itself; the
	// individual keys let esbuild inline constants and drop dead branches.
	d["import.meta.env"] = string(whole)
	for k, v := range env {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		d["import.meta.env."+k] = string(b)
	}
	return d, nil
}

// matchOutputs records the built JS and CSS of each entry from the metafile.
func matchOutputs(metafile, dir, outDir string, entries []*entry) error {
	var meta struct {
		Outputs map[string]struct {
			EntryPoint string `json:"entryPoint"`
			CSSBundle  string `json:"cssBundle"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(metafile), &meta); err != nil {
		return err
	}
	// Metafile paths are relative to the working directory.
	rel := func(p string) (string, error) {
		r, err := filepath.Rel(outDir, filepath.Join(dir, filepath.FromSlash(p)))
		return filepath.ToSlash(r), err
	}
	for _, out := range slices.Sorted(maps.Keys(meta.Outputs)) {
		o := meta.Outputs[out]
		for _, e := range entries {
			if o.EntryPoint != e.path {
				continue
			}
			var err error
			if e.js, err = rel(out); err != nil {
				return err
			}
			if o.CSSBundle != "" {
				if e.css, err = rel(o.CSSBundle); err != nil {
					return err
				}
			}
		}
	}
	for _, e := range entries {
		if e.js == "" {
			return fmt.Errorf("no output found for entry point %s", e.path)
		}
	}
	return nil
}

// projectFiles are the paths of a project that the output directory, which a
// build removes first, must neither be nor lie inside.
var projectFiles = []string{"src", "public", "node_modules", ".git", "index.html",
	"package.json", "package-lock.json", "tsconfig.json", "go.mod", "go.sum"}

// checkOutDir refuses output directories that removing would hurt: the
// project itself, one of its ancestors, anything outside it, a source path
// or a regular file.
func checkOutDir(dir, outDir string) error {
	rel, err := filepath.Rel(dir, outDir)
	if err != nil {
		return err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("output directory %s must be inside the project directory %s", outDir, dir)
	}
	for _, keep := range projectFiles {
		if rel == keep || strings.HasPrefix(rel, keep+string(filepath.Separator)) {
			return fmt.Errorf("output directory %s would overwrite %s", outDir, keep)
		}
	}
	if st, err := os.Stat(outDir); err == nil && !st.IsDir() {
		return fmt.Errorf("output directory %s is a file", outDir)
	}
	return nil
}

func copyDir(src, dst string) error {
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			// WalkDir does not follow links; copy a linked directory's content.
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return copyDir(p, target)
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func summarize(outDir string) (*Result, error) {
	r := &Result{OutDir: outDir}
	err := filepath.WalkDir(outDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(outDir, p)
		if err != nil {
			return err
		}
		r.Files = append(r.Files, File{Path: filepath.ToSlash(rel), Size: info.Size()})
		return nil
	})
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Path < r.Files[j].Path })
	return r, err
}

// clearOutDir empties outDir but keeps its .gitignore, which a web build
// commits so that //go:embed has a folder to match: a failed build, or a
// static one in the same project, must not delete it.
func clearOutDir(outDir string) error {
	entries, err := os.ReadDir(outDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == ".gitignore" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(outDir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
