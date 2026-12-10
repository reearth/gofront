package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/eukarya-inc/gofront/internal/npm"
	"github.com/eukarya-inc/gofront/internal/pkgjson"
	"github.com/eukarya-inc/gofront/internal/scaffold"
)

// toolPackage is what "go get -tool" records in the project's go.mod.
const toolPackage = "github.com/eukarya-inc/gofront/cmd/gofront"

func runInit(ctx context.Context, e *env, args []string) error {
	fs, _ := newFlags("init", "[dir]", e)
	template := fs.String("template", "react", "project `template`: "+strings.Join(scaffold.Templates(), ", "))
	module := fs.String("module", "", "module `path` for a new go.mod (default: the project name)")
	noInstall := fs.Bool("no-install", false, "write the files and go.mod but do not install packages")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 1 {
		fs.Usage()
		return fmt.Errorf("%w: give at most one directory", errUsage)
	}
	if err := scaffold.CheckTemplate(*template); err != nil {
		return err
	}
	// init takes the project directory as an argument; -C, which every
	// command accepts, is what a relative one is relative to.
	dir := fs.Lookup("C").Value.String()
	if len(rest) == 1 {
		if filepath.IsAbs(rest[0]) {
			dir = rest[0]
		} else {
			dir = filepath.Join(dir, rest[0])
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	name := scaffold.PackageName(filepath.Base(abs))

	// Everything that can be checked goes before the first file is written.
	g, err := probeGo(ctx, abs)
	if err != nil {
		return err
	}
	if g.gomod != "" && *module != "" {
		e.logf("warning: --module is ignored: %s is in the module of %s", dir, g.gomod)
	}

	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	written, kept, err := scaffold.Write(abs, *template, name)
	if err != nil {
		return err
	}
	e.logf("wrote %d files for %s (template %s)", len(written), name, *template)
	for _, k := range kept {
		e.logf("kept the existing %s", k)
	}

	// From here on the files exist and init cannot simply be run again, so
	// a failure says how to finish by hand.
	getTool := "go get -tool " + toolPackage + "@" + selfVersion()
	if err := g.addTool(ctx, e, abs, cmp.Or(*module, name)); err != nil {
		return finishByHand(err, dir, getTool, "go tool gofront install")
	}
	if !*noInstall {
		pj, err := pkgjson.Read(filepath.Join(abs, "package.json"))
		if err == nil {
			var reg *npm.Registry
			if reg, err = registry(e, abs); err == nil {
				err = resolveAndInstall(ctx, e, abs, reg, pj, installOptions{})
			}
		}
		if err != nil {
			return finishByHand(err, dir, "go tool gofront install")
		}
	}

	e.logf("\nNext:")
	if cwd, err := os.Getwd(); err != nil || cwd != abs {
		e.logf("  cd %s", dir)
	}
	if *noInstall {
		e.logf("  go tool gofront install")
	}
	e.logf("  go tool gofront dev")
	return nil
}

func finishByHand(err error, dir string, steps ...string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%v\n\nThe project files are written. To finish, run in %s:", err, dir)
	for _, s := range steps {
		fmt.Fprintf(&b, "\n  %s", s)
	}
	return errors.New(b.String())
}

// goEnv is what init needs to know about the Go setup around a directory.
type goEnv struct {
	bin   string
	gomod string // the go.mod that applies, "" when there is none
}

// probeGo finds the go command and the module dir would be in. dir may not
// exist yet; its nearest existing ancestor is asked instead.
func probeGo(ctx context.Context, dir string) (*goEnv, error) {
	bin, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Errorf("go is not on PATH: %w", err)
	}
	at := dir
	for {
		if _, err := os.Stat(at); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		at = filepath.Dir(at)
	}
	cmd := exec.CommandContext(ctx, bin, "env", "GOMOD", "GOWORK")
	cmd.Dir = at
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") // GOWORK may be an empty line
	if len(lines) != 2 {
		return nil, fmt.Errorf("go env: unexpected output %q", out)
	}
	gomod, gowork := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
	if gomod == os.DevNull {
		gomod = ""
	}
	// In a workspace that does not list the new module, "go get" refuses
	// to run there. Rather than edit someone's go.work, ask.
	if gowork != "" && gowork != "off" && gomod == "" {
		return nil, fmt.Errorf("%s is inside the Go workspace %s; run init with GOWORK=off for a project of its own, "+
			"or create the module and add it with \"go work use\" first", dir, gowork)
	}
	return &goEnv{bin: bin, gomod: gomod}, nil
}

// addTool makes gofront a tool of the module dir is in, creating a go.mod
// first when there is none, so that "go tool gofront" works there.
func (g *goEnv) addTool(ctx context.Context, e *env, dir, module string) error {
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, g.bin, args...)
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = e.stderr, e.stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
		}
		return nil
	}
	if g.gomod == "" {
		if err := run("mod", "init", module); err != nil {
			return err
		}
	} else if filepath.Dir(g.gomod) != dir {
		e.logf("adding gofront to the module of %s", g.gomod)
	}
	return run("get", "-tool", toolPackage+"@"+selfVersion())
}

// selfVersion is the version to record for gofront: the one running, when it
// was installed or run as a module version (go run ...@latest), else latest.
// A build from a modified checkout is stamped "+dirty"; without the suffix it
// names its commit, which go get can fetch once it is pushed.
func selfVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimSuffix(bi.Main.Version, "+dirty"); v != "" && v != "(devel)" {
			return v
		}
	}
	return "latest"
}
