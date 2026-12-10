package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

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
	importPath := g.importPath(abs, cmp.Or(*module, name))
	vars := scaffold.Vars{Name: name, Binary: binaryName(importPath), ImportPath: importPath}
	written, kept, err := scaffold.Write(abs, *template, vars)
	if err != nil {
		return err
	}
	e.logf("wrote %d files for %s (template %s)", len(written), name, *template)
	for _, k := range kept {
		e.logf("kept the existing %s", k)
	}

	// From here on the files exist and init cannot simply be run again, so
	// a failure says how to finish by hand: the steps not yet done.
	info := scaffold.InfoOf(*template)
	front := filepath.Join(abs, filepath.FromSlash(info.Frontend))
	goStep := func(args ...string) initStep {
		return initStep{"go " + strings.Join(args, " "), func() error { return g.run(ctx, e, abs, args...) }}
	}
	steps := []initStep{{"go get -tool " + toolPackage + "@" + selfVersion(), func() error {
		return g.addTool(ctx, e, abs, cmp.Or(*module, name))
	}}}
	for _, args := range info.Get {
		// A module that requires the package already keeps its version
		// rather than being moved to @latest.
		if mod, ok := strings.CutSuffix(args[len(args)-1], "@latest"); ok && args[0] == "get" && g.gomod != "" {
			if v := g.moduleVersion(ctx, abs, mod); v != "" {
				e.logf("keeping %s %s of the module", mod, v)
				continue
			}
		}
		steps = append(steps, goStep(args...))
	}
	// The template's Go files import more than gofront (chromedp for an
	// end-to-end test, say), and tidy records those.
	if scaffold.HasGo(*template) {
		steps = append(steps, goStep("mod", "tidy"))
	}
	for _, args := range info.Go {
		steps = append(steps, goStep(args...))
	}
	install := "go tool gofront install"
	if info.Frontend != "" {
		install = "go tool gofront install -C " + filepath.ToSlash(info.Frontend)
	}
	if len(info.NPMFromGo) > 0 {
		var desc []string
		for _, pkg := range slices.Sorted(maps.Keys(info.NPMFromGo)) {
			desc = append(desc, fmt.Sprintf("set %s in %s to the version \"go list -m %s\" prints, without the v",
				pkg, filepath.ToSlash(filepath.Join(info.Frontend, "package.json")), info.NPMFromGo[pkg]))
		}
		steps = append(steps, initStep{strings.Join(desc, "\n  "), func() error {
			return g.alignNPM(ctx, abs, front, info.NPMFromGo)
		}})
	}
	if !*noInstall {
		steps = append(steps, initStep{install, func() error {
			pj, err := pkgjson.Read(filepath.Join(front, "package.json"))
			if err != nil {
				return err
			}
			reg, err := registry(e, front)
			if err != nil {
				return err
			}
			return resolveAndInstall(ctx, e, front, reg, pj, installOptions{})
		}})
	}
	for i, st := range steps {
		if err := st.run(); err != nil {
			var left []string
			for _, s := range steps[i:] {
				left = append(left, s.desc)
			}
			if *noInstall {
				left = append(left, install)
			}
			return finishByHand(err, dir, left...)
		}
	}

	e.logf("\nNext:")
	if cwd, err := os.Getwd(); err != nil || cwd != abs {
		e.logf("  cd %s", dir)
	}
	if *noInstall {
		e.logf("  %s", install)
	}
	for _, c := range info.Next {
		e.logf("  %s", c)
	}
	return nil
}

// initStep is a step of init after the files are written.
type initStep struct {
	desc string // the command that does it by hand
	run  func() error
}

// alignNPM sets the npm packages of the package.json in front to the
// versions of the Go modules they belong with, such as @wailsio/runtime to
// the version of Wails. A Go module at a commit (a pseudo-version) has no
// npm release of its own; its package gets "latest", as wails3 init does.
func (g *goEnv) alignNPM(ctx context.Context, abs, front string, npmFromGo map[string]string) error {
	path := filepath.Join(front, "package.json")
	pj, err := pkgjson.Read(path)
	if err != nil {
		return err
	}
	for pkg, mod := range npmFromGo {
		v := g.moduleVersion(ctx, abs, mod)
		if v == "" {
			return fmt.Errorf("go list -m %s: the module does not require it", mod)
		}
		spec := strings.TrimPrefix(v, "v")
		if pseudoVersion.MatchString(v) {
			spec = "latest"
		}
		if err := pj.SetSpec(pkgjson.Dependencies, pkg, spec); err != nil {
			return err
		}
	}
	return pj.Write()
}

var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}(\+incompatible)?$`)

// moduleVersion returns the version of mod that the module of dir
// requires, "" when it does not require it.
func (g *goEnv) moduleVersion(ctx context.Context, dir, mod string) string {
	cmd := exec.CommandContext(ctx, g.bin, "list", "-m", "-f", "{{.Version}}", mod)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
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
	run := func(args ...string) error { return g.run(ctx, e, dir, args...) }
	if g.gomod == "" {
		if err := run("mod", "init", module); err != nil {
			return err
		}
	} else if filepath.Dir(g.gomod) != dir {
		e.logf("adding gofront to the module of %s", g.gomod)
	}
	return run("get", "-tool", toolPackage+"@"+selfVersion())
}

// run runs the go command in dir.
func (g *goEnv) run(ctx context.Context, e *env, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, g.bin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = e.stderr, e.stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// importPath is the import path of the package in dir. newModule is the
// module path a new go.mod gets.
func (g *goEnv) importPath(dir, newModule string) string {
	if g.gomod == "" {
		return newModule
	}
	root := filepath.Dir(g.gomod)
	b, err := os.ReadFile(g.gomod)
	m := moduleLine.FindSubmatch(b)
	rel, relErr := filepath.Rel(root, dir)
	if err != nil || m == nil || relErr != nil {
		return filepath.Base(dir)
	}
	if r, e1 := filepath.EvalSymlinks(root); e1 == nil {
		if d, e2 := filepath.EvalSymlinks(dir); e2 == nil {
			if r2, e3 := filepath.Rel(r, d); e3 == nil {
				rel = r2 // macOS's /var and /private/var
			}
		}
	}
	return path.Join(strings.Trim(string(m[1]), `"`), filepath.ToSlash(rel))
}

// binaryName is the name go build gives the program of importPath: its
// last element, skipping a major version suffix (example.com/app/v2 builds
// "app").
func binaryName(importPath string) string {
	if base := path.Base(importPath); majorSuffix.MatchString(base) && path.Dir(importPath) != "." {
		return path.Base(path.Dir(importPath))
	}
	return path.Base(importPath)
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

var majorSuffix = regexp.MustCompile(`^v[2-9][0-9]*$`)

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
