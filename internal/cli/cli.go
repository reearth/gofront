// Package cli implements the gofront command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/eukarya-inc/gofront/internal/tools"
)

type command struct {
	name    string
	summary string
	run     func(ctx context.Context, env *env, args []string) error
}

// env carries what commands share: output streams and process environment.
type env struct {
	stdout, stderr io.Writer
	getenv         func(string) string
	environ        func() []string
}

func (e *env) logf(format string, args ...any) {
	fmt.Fprintf(e.stderr, format+"\n", args...)
}

var commands []command

func init() {
	commands = []command{
		{"add", "add npm packages to package.json and install them", runAdd},
		{"remove", "remove packages from package.json and node_modules", runRemove},
		{"update", "move packages to the newest versions their ranges allow (--latest: beyond them)", runUpdate},
		{"install", "install the packages of package-lock.json (resolving it first if needed)", runInstall},
		{"init", "create a React + TypeScript project and make gofront its Go tool", runInit},
		{"dev", "serve the app with live reload while you edit", runDev},
		{"build", "bundle the app into dist/ for deployment", runBuild},
		{"check", "type-check with TypeScript 7 (native tsc from node_modules)", runCheck},
		{"lint", "check lint rules and formatting with Biome", runLint},
		{"fmt", "format and sort imports with Biome", runFmt},
		{"test", "run the frontend's unit tests in headless Chrome", runTest},
		{"deploy", "build the app and its Go Worker and deploy them to Cloudflare Workers (configured by wrangler.jsonc or wrangler.toml)", runDeploy},
		{"version", "print the gofront version", runVersion},
	}
}

// errUsage marks errors whose message is usage help: they exit with 2.
var errUsage = errors.New("usage")

// errFlags marks flag errors the flag package has already reported.
var errFlags = errors.New("invalid flags")

// Run executes gofront with args (without the program name) and returns the
// process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	// The first Ctrl-C cancels the context. npmgo and esbuild do not take a
	// context, so stop catching the signal then: a second Ctrl-C exits at once.
	// dev also takes SIGTERM (from a process manager), to stop the Go server
	// it runs; other commands keep dying of it at once.
	sigs := []os.Signal{os.Interrupt}
	if len(args) > 0 && args[0] == "dev" {
		sigs = append(sigs, syscall.SIGTERM)
	}
	ctx, stop := signal.NotifyContext(context.Background(), sigs...)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	e := &env{stdout: stdout, stderr: stderr, getenv: os.Getenv, environ: os.Environ}

	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(stdout)
		return 0
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		err := c.run(ctx, e, args[1:])
		var exit *tools.ExitError
		switch {
		case err == nil:
			return 0
		case errors.Is(err, flag.ErrHelp):
			return 0
		case errors.As(err, &exit): // the tool has printed its own errors
			return exit.Code
		case errors.Is(err, errFlags): // the flag package has printed the problem
			return 2
		case errors.Is(err, errUsage):
			fmt.Fprintln(stderr, err)
			return 2
		default:
			fmt.Fprintf(stderr, "gofront %s: %v\n", c.name, err)
			return 1
		}
	}
	fmt.Fprintf(stderr, "gofront: unknown command %q\n\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "gofront develops and builds TypeScript / React frontends with Go as the only SDK.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage: gofront <command> [flags] [args]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, `Run "gofront <command> -h" for the flags of a command. check, lint and fmt`)
	fmt.Fprintln(w, `take only a leading -C dir and pass the other arguments to tsc or biome.`)
}

// newFlags returns a flag set with the -C flag every command accepts.
func newFlags(name, args string, e *env) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dir := fs.String("C", ".", "run in `dir` instead of the current directory")
	fs.Usage = func() {
		fmt.Fprintf(e.stderr, "Usage: gofront %s [flags] %s\n\nFlags:\n", name, args)
		fs.PrintDefaults()
	}
	return fs, dir
}

// parse parses flags that may come before, between or after positional
// arguments ("gofront add react -D"), which flag.Parse alone does not allow.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, errFlags
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		if rest[0] == "--" {
			return append(positional, rest[1:]...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// parseNoArgs parses flags of a command that takes no positional arguments.
func parseNoArgs(fs *flag.FlagSet, args []string) error {
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		fs.Usage()
		return fmt.Errorf("%w: unexpected argument %q", errUsage, rest[0])
	}
	return nil
}

func runVersion(_ context.Context, e *env, args []string) error {
	fs, _ := newFlags("version", "", e)
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}
	v := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		v = bi.Main.Version
	}
	fmt.Fprintln(e.stdout, "gofront", v)
	return nil
}
