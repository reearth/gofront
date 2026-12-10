package cli

import (
	"context"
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
	fs.Func("proxy", "forward `/path=target` (a URL or :port) and the paths below it to another server, such as your Go API; repeatable", func(v string) error {
		p, err := build.ParseProxy(v)
		if err == nil {
			proxies = append(proxies, p)
		}
		return err
	})
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}
	return build.Serve(ctx, build.DevOptions{
		Dir:        *dir,
		Base:       *base,
		Addr:       net.JoinHostPort(*host, strconv.Itoa(*port)),
		StrictPort: *strictPort,
		Env:        e.environ(),
		Proxies:    proxies,
		Logf:       e.logf,
		Ready: func(url string) {
			e.logf("gofront dev server ready at %s (Ctrl-C to stop)", url)
		},
	})
}
