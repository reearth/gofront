package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/eukarya-inc/gofront/internal/npm"
	"github.com/eukarya-inc/gofront/internal/pkgjson"
)

func runAdd(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("add", "<package>[@<version or tag>]...", e)
	var dev, optional, exact bool
	fs.BoolVar(&dev, "D", false, "add to devDependencies")
	fs.BoolVar(&dev, "dev", false, "add to devDependencies")
	fs.BoolVar(&optional, "O", false, "add to optionalDependencies")
	fs.BoolVar(&optional, "optional", false, "add to optionalDependencies")
	fs.BoolVar(&exact, "E", false, "save the exact version instead of a ^ range")
	fs.BoolVar(&exact, "exact", false, "save the exact version instead of a ^ range")
	pkgs, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pkgs) == 0 {
		fs.Usage()
		return fmt.Errorf("%w: no packages given", errUsage)
	}
	if dev && optional {
		return fmt.Errorf("%w: -D and -O cannot be combined", errUsage)
	}

	pj, err := pkgjson.Read(filepath.Join(*dir, "package.json"))
	if err != nil {
		return err
	}
	reg := npm.NewRegistry(registryURL(e))
	for _, arg := range pkgs {
		name, _ := npm.SplitArg(arg)
		if err := npm.ValidName(name); err != nil {
			return err
		}
		reg.Prefetch(ctx, name)
	}
	for _, arg := range pkgs {
		name, spec := npm.SplitArg(arg)
		query := spec
		if query == "" {
			query = "latest"
		}
		m, err := reg.Pick(ctx, name, query)
		if err != nil {
			return err
		}
		// Without -D or -O, a package keeps the group it is already in, as
		// with npm; a new one goes to dependencies.
		group, err := pj.GroupOf(name)
		if err != nil {
			return err
		}
		switch {
		case dev:
			group = pkgjson.DevDependencies
		case optional:
			group = pkgjson.OptionalDependencies
		case group == "":
			group = pkgjson.Dependencies
		}
		save := saveSpec(spec, m.Version, exact)
		if err := pj.SetDep(group, name, save); err != nil {
			return err
		}
		e.logf("+ %s@%s (%s: %q)", name, m.Version, group, save)
	}
	// package.json is written only once the new tree resolves, so that a
	// failed add leaves the project as it was.
	return resolveAndInstall(ctx, e, *dir, reg, pj, installOptions{writePackageJSON: true})
}

// caretLike matches specs that npm saves as "^<resolved version>": a bare or
// partial version ("19", "19.1", "19.1.0", "1.x"), a caret range or "*".
var caretLike = regexp.MustCompile(`^(\^.*|v?\d+(\.(\d+|[xX*]))*(-[0-9A-Za-z.-]+)?|[*xX])$`)

// saveSpec returns what goes into package.json. Like npm, no spec, a dist-tag,
// a version or a caret range saves "^<resolved version>" (the exact version
// with -E), and any other range is kept as written. An alias keeps its
// "npm:<name>@" prefix.
func saveSpec(spec, version string, exact bool) string {
	if rest, ok := strings.CutPrefix(spec, "npm:"); ok {
		realName, realSpec := npm.SplitArg(rest)
		return "npm:" + realName + "@" + saveSpec(realSpec, version, exact)
	}
	if exact {
		return version
	}
	_, err := semver.NewConstraint(spec)
	isTag := err != nil
	if spec == "" || isTag || caretLike.MatchString(spec) {
		return "^" + version
	}
	return spec
}

func runInstall(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("install", "", e)
	frozen := fs.Bool("frozen", false, "fail instead of updating package-lock.json when it does not match package.json (for CI)")
	if err := parseNoArgs(fs, args); err != nil {
		return err
	}
	pj, err := pkgjson.Read(filepath.Join(*dir, "package.json"))
	if err != nil {
		return err
	}
	return resolveAndInstall(ctx, e, *dir, npm.NewRegistry(registryURL(e)), pj, installOptions{frozen: *frozen})
}

type installOptions struct {
	frozen           bool
	writePackageJSON bool // pj was changed in memory (add)
}

// resolveAndInstall brings package-lock.json in line with package.json, unless
// it already is, and installs it.
func resolveAndInstall(ctx context.Context, e *env, dir string, reg *npm.Registry, pj *pkgjson.File, opts installOptions) error {
	proj := npm.Project{Name: pj.Name(), Version: pj.Version()}
	if proj.Name == "" {
		// npm names the lock after the directory when package.json has no name.
		if abs, err := filepath.Abs(dir); err == nil {
			proj.Name = filepath.Base(abs)
		}
	}
	for _, key := range []string{"overrides", "workspaces", "peerDependencies", "bundleDependencies"} {
		if pj.Has(key) {
			e.logf("warning: package.json %q is not supported yet and is ignored", key)
		}
	}
	var err error
	if proj.Dependencies, err = pj.Deps(pkgjson.Dependencies); err != nil {
		return err
	}
	if proj.DevDependencies, err = pj.Deps(pkgjson.DevDependencies); err != nil {
		return err
	}
	if proj.OptionalDependencies, err = pj.Deps(pkgjson.OptionalDependencies); err != nil {
		return err
	}

	lockPath := filepath.Join(dir, "package-lock.json")
	prev, err := npm.ReadLockfile(lockPath)
	if errors.Is(err, npm.ErrOldLockfile) && !opts.frozen {
		e.logf("warning: %v; resolving from scratch", err)
		prev, err = nil, nil
	}
	if err != nil {
		return err
	}
	lf := prev
	if prev == nil || !prev.InSync(proj.Dependencies, proj.DevDependencies, proj.OptionalDependencies) {
		if opts.frozen {
			if prev == nil {
				return errors.New("package-lock.json is missing; run gofront install without --frozen and commit it")
			}
			return errors.New("package-lock.json does not match package.json; run gofront install without --frozen and commit it")
		}
		start := time.Now()
		lf, err = npm.Resolve(ctx, reg, proj, npm.ResolveOptions{
			Prev:  prev,
			Warnf: func(f string, a ...any) { e.logf("warning: "+f, a...) },
		})
		if err != nil {
			return err
		}
		if opts.writePackageJSON {
			if err := pj.Write(); err != nil {
				return err
			}
		}
		if err := lf.Write(lockPath); err != nil {
			return err
		}
		e.logf("resolved %d packages in %s", len(lf.Packages)-1, time.Since(start).Round(time.Millisecond))
	} else if opts.writePackageJSON {
		if err := pj.Write(); err != nil {
			return err
		}
	}

	start := time.Now()
	if err := npm.Install(dir, lf, npm.InstallOptions{
		Registry: registryURL(e),
		Logf: func(f string, a ...any) {
			// npmgo reports every package; keep only warnings.
			if line := fmt.Sprintf(f, a...); strings.Contains(line, "⚠") {
				e.logf("%s", strings.TrimSpace(line))
			}
		},
	}); err != nil {
		return err
	}
	e.logf("installed in %s", time.Since(start).Round(time.Millisecond))
	return nil
}

// registryURL honours npm's own setting so that mirrors keep working for
// metadata. Auth tokens, .npmrc and scoped registries are not read yet.
func registryURL(e *env) string {
	if u := e.getenv("NPM_CONFIG_REGISTRY"); u != "" {
		return u
	}
	return e.getenv("npm_config_registry")
}
