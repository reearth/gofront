package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eukarya-inc/gofront/internal/build"
	"github.com/eukarya-inc/gofront/internal/workers"
)

// runDeploy builds the frontend and the Go Worker and uploads both to
// Cloudflare Workers, as wrangler deploy does.
func runDeploy(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("deploy", "", e)
	pkg := fs.String("worker", ".", "the Go main `package` of the Worker (workers-go)")
	dryRun := fs.Bool("dry-run", false, "build everything and show what would be uploaded, without calling Cloudflare")
	fs.Usage = func() {
		fmt.Fprint(e.stderr, `Usage: gofront deploy [flags]

Deploys the project to Cloudflare Workers, the only target for now, as
Wrangler's configuration says: wrangler.json, wrangler.jsonc or
wrangler.toml. It builds the frontend into the configuration's
assets.directory (when there is an index.html), builds the
Go Worker for js/wasm with workers-go's glue, uploads the assets and the
Worker, and publishes it at workers.dev (or, with workers_dev: false, takes
it off there). Keys of the configuration that gofront would drop, such as
Durable Objects or routes, stop it: deploy those with Wrangler.

CLOUDFLARE_API_TOKEN (a token that may edit Workers) and
CLOUDFLARE_ACCOUNT_ID say where to.

Flags:
`)
		fs.PrintDefaults()
	}
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}
	cfg, err := workers.LoadConfig(*dir)
	if err != nil {
		return fmt.Errorf("deploy goes to Cloudflare Workers, the only target for now: %w", err)
	}
	if u := cfg.Unsupported(); len(u) > 0 {
		return fmt.Errorf("%s has %s, which gofront does not deploy: the upload would drop them from the Worker on Cloudflare; deploy it with Wrangler, or remove them", filepath.Base(cfg.Path), strings.Join(u, ", "))
	}
	token, account := e.getenv("CLOUDFLARE_API_TOKEN"), e.getenv("CLOUDFLARE_ACCOUNT_ID")
	if !*dryRun && (token == "" || account == "") {
		return errors.New("set CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID (or use --dry-run)")
	}
	start := time.Now()

	// The assets: the frontend, built where wrangler.jsonc says.
	var assetsDir string
	if a := cfg.Assets; a != nil && a.Directory != "" {
		assetsDir = filepath.FromSlash(a.Directory)
		if !filepath.IsAbs(assetsDir) {
			assetsDir = filepath.Join(filepath.Dir(cfg.Path), assetsDir)
		}
		if _, err := os.Stat(filepath.Join(*dir, "index.html")); err == nil {
			rel, err := filepath.Rel(*dir, assetsDir)
			if err != nil {
				return err
			}
			res, err := build.Build(build.Options{Dir: *dir, OutDir: rel, Base: "/", Target: build.TargetStatic, Minify: true, Env: childEnv(e)})
			if err != nil {
				return err
			}
			e.logf("frontend: %d files built into %s", len(res.Files), filepath.ToSlash(rel))
		}
		if _, err := os.Stat(assetsDir); err != nil {
			return fmt.Errorf("assets.directory: %w", err)
		}
	}

	// The Worker.
	tmp, err := os.MkdirTemp("", "gofront-worker-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	mods := filepath.Join(tmp, "worker")
	if err := workers.Build(ctx, workers.BuildOptions{Dir: *dir, Package: *pkg, Out: mods, Env: childEnv(e)}); err != nil {
		return err
	}
	// Cloudflare limits the whole upload: every module, compressed.
	names, err := workers.Modules(mods)
	if err != nil {
		return err
	}
	var all []byte
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(mods, n))
		if err != nil {
			return err
		}
		all = append(all, b...)
	}
	gz := gzipSize(all)
	e.logf("worker: %s (%s gzipped)", size(int64(len(all))), size(gz))
	if gz > 3<<20 {
		e.logf("warning: Workers Free takes up to 3 MiB gzipped (Paid: 10 MiB)")
	}

	if *dryRun {
		e.logf("dry run: would deploy %s; built in %s", cfg.Name, time.Since(start).Round(time.Millisecond))
		return nil
	}
	res, err := workers.Deploy(ctx, workers.DeployOptions{
		Config:     cfg,
		ModulesDir: mods,
		AssetsDir:  assetsDir,
		AccountID:  account,
		Token:      token,
		Logf:       e.logf,
	})
	if err != nil {
		return err
	}
	if res.URL != "" {
		e.logf("deployed %s in %s: %s", cfg.Name, time.Since(start).Round(time.Millisecond), res.URL)
	} else {
		e.logf("deployed %s in %s", cfg.Name, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

func gzipSize(b []byte) int64 {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	w.Write(b)
	w.Close()
	return int64(buf.Len())
}

// childEnv is the environment of the builds deploy runs, which run code of
// the project and its modules: without the Cloudflare credentials.
func childEnv(e *env) []string {
	var out []string
	for _, kv := range e.environ() {
		if !strings.HasPrefix(kv, "CLOUDFLARE_") {
			out = append(out, kv)
		}
	}
	return out
}
