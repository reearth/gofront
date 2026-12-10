// Command phase0 is a throwaway spike that checks whether a React + TypeScript
// app can be dependency-resolved, installed and bundled with Go alone.
//
//	phase0 lock    <app>   package.json -> package-lock.json (v3)
//	phase0 install <app>   package-lock.json -> node_modules (npmgo)
//	phase0 build   <app>   src/main.tsx -> dist (esbuild Go API)
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/sopranoworks/npmgo"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: phase0 lock|install|build <app-dir>")
		os.Exit(2)
	}
	dir := os.Args[2]
	start := time.Now()
	var err error
	switch os.Args[1] {
	case "lock":
		err = cmdLock(dir)
	case "install":
		err = npmgo.Install(npmgo.Options{
			LockfilePath: filepath.Join(dir, "package-lock.json"),
			TargetDir:    filepath.Join(dir, "node_modules"),
		})
	case "build":
		err = cmdBuild(dir)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "%s done in %s\n", os.Args[1], time.Since(start).Round(time.Millisecond))
}

func cmdLock(dir string) error {
	lf, rc, err := resolve(dir)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "resolved %d packages (%d registry requests)\n", len(lf.Packages)-1, rc.hits)
	return os.WriteFile(filepath.Join(dir, "package-lock.json"), append(b, '\n'), 0o644)
}

var entryScript = regexp.MustCompile(`<script type="module" src="/?src/main\.tsx"></script>`)

func cmdBuild(dir string) error {
	out := filepath.Join(dir, "dist")
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	base := os.Getenv("BASE")
	if base == "" {
		base = "/"
	}
	res := api.Build(api.BuildOptions{
		AbsWorkingDir:     mustAbs(dir),
		EntryPoints:       []string{"src/main.tsx"},
		Bundle:            true,
		Outdir:            "dist/assets",
		EntryNames:        "[name]-[hash]",
		AssetNames:        "[name]-[hash]",
		Platform:          api.PlatformBrowser,
		Format:            api.FormatESModule,
		Target:            api.ES2022,
		JSX:               api.JSXAutomatic,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Sourcemap:         api.SourceMapLinked,
		Define:            map[string]string{"process.env.NODE_ENV": `"production"`},
		Loader:            map[string]api.Loader{".svg": api.LoaderFile, ".png": api.LoaderFile},
		Metafile:          true,
		Write:             true,
		LogLevel:          api.LogLevelWarning,
	})
	if len(res.Errors) > 0 {
		return fmt.Errorf("esbuild: %d errors", len(res.Errors))
	}

	// Find the emitted entry JS and CSS from the metafile.
	var meta struct {
		Outputs map[string]struct {
			EntryPoint string `json:"entryPoint"`
			CSSBundle  string `json:"cssBundle"`
			Bytes      int    `json:"bytes"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(res.Metafile), &meta); err != nil {
		return err
	}
	var js, css string
	for p, o := range meta.Outputs {
		if o.EntryPoint == "src/main.tsx" {
			js, css = p, o.CSSBundle
		}
		if !strings.HasSuffix(p, ".map") {
			fmt.Fprintf(os.Stderr, "  %-40s %7d bytes\n", p, o.Bytes)
		}
	}

	html, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return err
	}
	rel := func(p string) string { return base + strings.TrimPrefix(p, "dist/") }
	tags := fmt.Sprintf(`<script type="module" src="%s"></script>`, rel(js))
	if css != "" {
		tags = fmt.Sprintf(`<link rel="stylesheet" href="%s">`, rel(css)) + tags
	}
	if !entryScript.Match(html) {
		return fmt.Errorf("index.html: entry script tag not found")
	}
	html = entryScript.ReplaceAll(html, []byte(tags))
	if err := os.WriteFile(filepath.Join(out, "index.html"), html, 0o644); err != nil {
		return err
	}
	// GitHub Pages: deep links fall back to 404.html; underscore files need .nojekyll.
	if err := os.WriteFile(filepath.Join(out, "404.html"), html, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644)
}

func mustAbs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		panic(err)
	}
	return a
}
