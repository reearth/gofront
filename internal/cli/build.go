package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/eukarya-inc/gofront/internal/build"
)

func runBuild(_ context.Context, e *env, args []string) error {
	fs, dir := newFlags("build", "", e)
	outDir := fs.String("outdir", "dist", "output `directory`, relative to the project")
	base := fs.String("base", "/", "URL `path` the site is served under, e.g. /repo/ for a GitHub Pages project site")
	target := fs.String("target", build.TargetStatic, "`static`: for static hosts; web: to embed in a Go program served by github.com/eukarya-inc/gofront/web")
	spa := fs.Bool("spa-fallback", false, "also write index.html as 404.html so that static hosts route deep links to the app")
	noMinify := fs.Bool("no-minify", false, "do not minify")
	sourcemap := fs.Bool("sourcemap", false, "write source maps")
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}

	start := time.Now()
	res, err := build.Build(build.Options{
		Dir:         *dir,
		OutDir:      *outDir,
		Base:        *base,
		SPAFallback: *spa,
		Target:      *target,
		Minify:      !*noMinify,
		Sourcemap:   *sourcemap,
		Env:         e.environ(),
	})
	if err != nil {
		return err
	}
	// Print paths relative to the current directory, as the user named -C.
	out := res.OutDir
	if abs, err := filepath.Abs(*dir); err == nil {
		if rel, err := filepath.Rel(abs, out); err == nil {
			out = filepath.Join(*dir, rel)
		}
	}
	for _, f := range res.Files {
		fmt.Fprintf(e.stdout, "  %-48s %s\n", filepath.ToSlash(filepath.Join(out, f.Path)), size(f.Size))
	}
	e.logf("built in %s", time.Since(start).Round(time.Millisecond))
	return nil
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
