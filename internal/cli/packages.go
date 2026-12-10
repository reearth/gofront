package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/eukarya-inc/gofront/internal/build"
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
	reg, err := registry(e, *dir)
	if err != nil {
		return err
	}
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
	reg, err := registry(e, *dir)
	if err != nil {
		return err
	}
	return resolveAndInstall(ctx, e, *dir, reg, pj, installOptions{frozen: *frozen})
}

type installOptions struct {
	frozen           bool
	writePackageJSON bool // pj was changed in memory (add, remove, update --latest)
	// fresh names the packages to pick again even when the lock is in sync
	// (update); nil for none.
	fresh func(name string) bool
}

// resolveAndInstall brings package-lock.json in line with package.json, unless
// it already is, and installs it.
func resolveAndInstall(ctx context.Context, e *env, dir string, reg *npm.Registry, pj *pkgjson.File, opts installOptions) error {
	// npm names the lock after the directory when package.json has no name.
	fallback := dir
	if abs, err := filepath.Abs(dir); err == nil {
		fallback = filepath.Base(abs)
	}
	data, err := pj.Bytes()
	if err != nil {
		return err
	}
	proj, err := npm.ParseProject(data, fallback, func(f string, a ...any) { e.logf("warning: "+f, a...) })
	if err != nil {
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
	if prev == nil || !prev.InSync(proj) || opts.fresh != nil {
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
			Fresh: opts.fresh,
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
		reportChanges(e, prev, lf)
	} else if opts.writePackageJSON {
		if err := pj.Write(); err != nil {
			return err
		}
	}

	start := time.Now()
	res, err := npm.Install(dir, lf, npm.InstallOptions{
		Config: reg.Config,
		Logf: func(f string, a ...any) {
			// npmgo reports every package; keep only warnings.
			if line := fmt.Sprintf(f, a...); strings.Contains(line, "⚠") {
				e.logf("%s", strings.TrimSpace(line))
			}
		},
	})
	if err != nil {
		return err
	}
	if len(res.Removed) > 0 {
		e.logf("removed %d unused packages from node_modules", len(res.Removed))
	}
	if len(res.Scripts) > 0 {
		e.logf("note: install scripts never run (they need Node.js); skipped for %s", strings.Join(res.Scripts, ", "))
	}
	if err := build.WriteTestTypes(dir); err != nil {
		return err
	}
	e.logf("installed in %s", time.Since(start).Round(time.Millisecond))
	return nil
}

// registry returns a registry client configured as npm would be in dir:
// NPM_CONFIG_REGISTRY, then the project's and the user's .npmrc.
func registry(e *env, dir string) (*npm.Registry, error) {
	cfg, err := npm.LoadConfig(dir, e.getenv)
	if err != nil {
		return nil, err
	}
	return npm.NewRegistryConfig(cfg), nil
}

// reportChanges lists the project's own dependencies that the new lock adds,
// removes or moves to another version.
func reportChanges(e *env, prev, next *npm.Lockfile) {
	if prev == nil {
		return
	}
	version := func(lf *npm.Lockfile, name string) string {
		if p := lf.Packages["node_modules/"+name]; p != nil {
			return p.Version
		}
		return ""
	}
	names := map[string]bool{}
	for _, lf := range []*npm.Lockfile{prev, next} {
		root := lf.Packages[""]
		for _, g := range []map[string]string{root.Dependencies, root.DevDependencies, root.OptionalDependencies, root.PeerDependencies} {
			for n := range g {
				names[n] = true
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		before, after := version(prev, n), version(next, n)
		switch {
		case before == after:
		case before == "":
			e.logf("  + %s %s", n, after)
		case after == "":
			e.logf("  - %s %s", n, before)
		default:
			e.logf("  ~ %s %s -> %s", n, before, after)
		}
	}
}

func runRemove(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("remove", "<package>...", e)
	names, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		fs.Usage()
		return fmt.Errorf("%w: no packages given", errUsage)
	}
	pj, err := pkgjson.Read(filepath.Join(*dir, "package.json"))
	if err != nil {
		return err
	}
	for _, name := range names {
		from, err := pj.RemoveDep(name)
		if err != nil {
			return err
		}
		if len(from) == 0 {
			return fmt.Errorf("%s is not in package.json", name)
		}
	}
	reg, err := registry(e, *dir)
	if err != nil {
		return err
	}
	return resolveAndInstall(ctx, e, *dir, reg, pj, installOptions{writePackageJSON: true})
}

func runUpdate(ctx context.Context, e *env, args []string) error {
	flags, dir := newFlags("update", "[package...]", e)
	latest := flags.Bool("latest", false, "move direct dependencies to their latest versions even outside their ranges, and save ^<version> (peerDependencies keep theirs)")
	names, err := parse(flags, args)
	if err != nil {
		return err
	}
	pj, err := pkgjson.Read(filepath.Join(*dir, "package.json"))
	if err != nil {
		return err
	}
	reg, err := registry(e, *dir)
	if err != nil {
		return err
	}
	prev, err := npm.ReadLockfile(filepath.Join(*dir, "package-lock.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// directs maps each key of package.json's groups to the registry name it
	// installs (they differ for an alias) and its group and spec.
	type direct struct{ group, realName, spec string }
	directs := map[string][]direct{}
	for _, group := range pkgjson.Groups {
		deps, err := pj.Deps(group)
		if err != nil {
			return err
		}
		for name, spec := range deps {
			realName := name
			if rest, ok := strings.CutPrefix(spec, "npm:"); ok {
				realName, _ = npm.SplitArg(rest)
			}
			directs[name] = append(directs[name], direct{group, realName, spec})
		}
	}

	// The named packages, or with none every package, are picked again from
	// the registry; the others keep their locked versions. The resolver asks
	// by registry name, so an alias's key stands for its real package.
	fresh := func(string) bool { return true }
	selected := func(string) bool { return true }
	if len(names) > 0 {
		set, keys := map[string]bool{}, map[string]bool{}
		for _, n := range names {
			ds, inPackageJSON := directs[n]
			if !inPackageJSON && (*latest || prev == nil || !prev.Has(n)) {
				return fmt.Errorf("%s is not a dependency of this project", n)
			}
			set[n], keys[n] = true, true
			for _, d := range ds {
				set[d.realName] = true
			}
		}
		fresh = func(n string) bool { return set[n] }
		selected = func(n string) bool { return keys[n] }
	}

	write := false
	if *latest {
		// Each selected direct dependency gets ^<latest> in every group that
		// lists it, keeping an alias's "npm:" form. A locked version newer
		// than latest (a prerelease, say) is kept rather than downgraded.
		for _, name := range slices.Sorted(maps.Keys(directs)) {
			if !selected(name) {
				continue
			}
			for _, d := range directs[name] {
				if npm.CheckRegistrySpec(d.realName, d.spec) != nil {
					continue // file:, git and the like have no "latest"
				}
				m, err := reg.Pick(ctx, d.realName, "latest")
				if err != nil {
					return err
				}
				if prev != nil && npm.VersionLess(m.Version, prev.RootVersion(name)) {
					e.logf("%s: keeping %s, newer than latest (%s)", name, prev.RootVersion(name), m.Version)
					continue
				}
				prefix := ""
				if d.realName != name {
					prefix = "npm:" + d.realName + "@"
				}
				// An override that repeats the old spec word for word now
				// disagrees with it and fails, as in npm (EOVERRIDE); "$name"
				// follows along.
				if save := prefix + saveSpec("", m.Version, false); save != d.spec {
					if err := pj.SetSpec(d.group, name, save); err != nil {
						return err
					}
					write = true
				}
			}
		}
	}
	return resolveAndInstall(ctx, e, *dir, reg, pj, installOptions{writePackageJSON: write, fresh: fresh})
}
