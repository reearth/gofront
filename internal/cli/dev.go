package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/eukarya-inc/gofront/internal/build"
	"github.com/eukarya-inc/gofront/internal/npm"
	"github.com/eukarya-inc/gofront/internal/tools"
	"github.com/eukarya-inc/gofront/internal/workers"
)

func runDev(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("dev", "", e)
	host := fs.String("host", "localhost", "`host` to listen on; 0.0.0.0 to reach it from other devices")
	port := fs.Int("port", 5173, "`port` to listen on; the next free one is used if it is taken")
	strictPort := fs.Bool("strict-port", false, "fail instead of moving to another port")
	base := fs.String("base", "/", "URL `path` the app is served under, as for build")
	var proxies []build.Proxy
	goPkg := fs.String("go", "", "build and run the Go main `package` (such as .) with $PORT set, restarting it when its Go files change; --proxy paths without a target go to it")
	workerPkg := fs.String("worker", "", "build the Go main `package` (such as .) as a Cloudflare Worker (workers-go) and run it in workerd, restarting it when its Go files, wrangler.jsonc or .dev.vars change; requests are routed to it as on Cloudflare, by assets.run_worker_first and not_found_handling")
	fs.Func("proxy", "forward `/path=target` (a URL or :port) and the paths below it to another server, such as your Go API; a bare /path goes to the server of --go; repeatable", func(v string) error {
		p, err := build.ParseProxy(v)
		if err == nil {
			proxies = append(proxies, p)
		}
		return err
	})
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}
	// wails3 dev runs the frontend's dev command with the port it has
	// reserved and points the app's window at it, so that port is a must.
	if v := e.getenv("WAILS_VITE_PORT"); v != "" && !flagSet(fs, "port") {
		p, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("WAILS_VITE_PORT %q: %w", v, err)
		}
		*port, *strictPort = p, true
	}
	var goServer *build.GoServer
	var assets *build.AssetRouting
	switch {
	case *goPkg != "" && *workerPkg != "":
		return fmt.Errorf("%w: --go and --worker cannot go together", errUsage)
	case *goPkg != "":
		goServer = &build.GoServer{Package: *goPkg, Stdout: e.stdout, Stderr: e.stderr}
	case *workerPkg != "":
		if *base != "/" {
			return fmt.Errorf("%w: --worker serves the app at /, as Cloudflare serves its assets", errUsage)
		}
		w, workerProxies, routing, err := devWorker(e, *dir)
		if err != nil {
			return err
		}
		assets = routing
		goServer = &build.GoServer{Package: *workerPkg, Stdout: e.stdout, Stderr: e.stderr, Worker: w}
		proxies = append(proxies, workerProxies...)
	}
	return build.Serve(ctx, build.DevOptions{
		Dir:        *dir,
		Base:       *base,
		Addr:       net.JoinHostPort(*host, strconv.Itoa(*port)),
		StrictPort: *strictPort,
		Env:        e.environ(),
		Proxies:    proxies,
		Go:         goServer,
		Assets:     assets,
		Logf:       e.logf,
		Ready: func(url string) {
			e.logf("gofront dev server ready at %s (Ctrl-C to stop)", url)
		},
	})
}

// devWorker reads the Worker's configuration in dir for dev --worker: how
// to run it in workerd, the paths that go to it first, and what the
// requests that match no file of the app get, as on Cloudflare.
func devWorker(e *env, dir string) (*build.Worker, []build.Proxy, *build.AssetRouting, error) {
	c, err := workers.LoadConfig(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(c.Ignored) > 0 {
		e.logf("%s: gofront does not read %s", filepath.Base(c.Path), strings.Join(c.Ignored, ", "))
	}
	// The routing below is read once: the Worker restarts when
	// wrangler.jsonc changes, but a change of run_worker_first or
	// not_found_handling needs dev to start again.
	if missing := workers.DevUnsupported(c); len(missing) > 0 {
		e.logf("warning: workerd alone cannot give %s in dev (Wrangler's Miniflare does); the Worker fails where it uses them", strings.Join(missing, ", "))
	}
	bin, err := tools.Find(dir, tools.Workerd, npm.HostPlatform())
	if err != nil {
		return nil, nil, nil, err
	}
	patterns, all, err := c.Assets.WorkerFirst()
	if err != nil {
		return nil, nil, nil, err
	}
	if all {
		return nil, nil, nil, errors.New("assets.run_worker_first is true: the Worker would serve the assets through its binding, which dev cannot give; list the Worker's paths instead, such as [\"/api/*\"]")
	}
	paths, err := workers.DevPaths(patterns)
	if err != nil {
		return nil, nil, nil, err
	}
	var proxies []build.Proxy
	for _, p := range paths {
		proxies = append(proxies, build.Proxy{Path: p})
	}
	devVarsFile := filepath.Join(dir, ".dev.vars")
	w := &build.Worker{
		Workerd: bin,
		Watch:   []string{c.Path, devVarsFile},
		Config: func(modulesDir, addr string) (string, error) {
			c, err := workers.LoadConfig(dir)
			if err != nil {
				return "", err
			}
			vars, err := workers.DevVars(dir)
			if err != nil {
				return "", err
			}
			mods, err := workers.Modules(modulesDir)
			if err != nil {
				return "", err
			}
			return workers.WorkerdConfig(c, mods, workers.DevBindings(c, vars), addr)
		},
	}
	if c.Assets != nil && c.Navigation() == build.NavigateWorker {
		e.logf("note: as on Cloudflare with this not_found_handling and compatibility_date, page loads that match no file (the app's routes) go to the Worker; dev has no assets binding for it to answer them with the page (not_found_handling: \"single-page-application\" serves the page instead)")
	}
	if h := c.Assets.HTMLMode(); h != "auto-trailing-slash" {
		e.logf("warning: dev serves HTML files as html_handling auto-trailing-slash does, not %s", h)
	}
	return w, proxies, &build.AssetRouting{Navigation: c.Navigation()}, nil
}

// flagSet reports whether the flag name was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
