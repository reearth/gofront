package cli

import (
	"context"
	"flag"
	"fmt"
	"net"
	"strconv"

	"github.com/eukarya-inc/gofront/internal/build"
)

func runDev(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("dev", "", e)
	host := fs.String("host", "localhost", "`host` to listen on; 0.0.0.0 to reach it from other devices")
	port := fs.Int("port", 5173, "`port` to listen on; the next free one is used if it is taken")
	strictPort := fs.Bool("strict-port", false, "fail instead of moving to another port")
	base := fs.String("base", "/", "URL `path` the app is served under, as for build")
	var proxies []build.Proxy
	goPkg := fs.String("go", "", "build and run the Go main `package` (such as .) with $PORT set, restarting it when its Go files change; --proxy paths without a target go to it")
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
	if *goPkg != "" {
		goServer = &build.GoServer{Package: *goPkg, Stdout: e.stdout, Stderr: e.stderr}
	}
	return build.Serve(ctx, build.DevOptions{
		Dir:        *dir,
		Base:       *base,
		Addr:       net.JoinHostPort(*host, strconv.Itoa(*port)),
		StrictPort: *strictPort,
		Env:        e.environ(),
		Proxies:    proxies,
		Go:         goServer,
		Logf:       e.logf,
		Ready: func(url string) {
			e.logf("gofront dev server ready at %s (Ctrl-C to stop)", url)
		},
	})
}

// flagSet reports whether the flag name was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
