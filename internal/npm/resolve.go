package npm

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
)

// Project is the part of package.json the resolver reads.
type Project struct {
	Name                 string
	Version              string
	Dependencies         map[string]string
	DevDependencies      map[string]string
	OptionalDependencies map[string]string
	// PeerDependencies are installed too, as npm 7+ does, except those that
	// PeerDependenciesMeta marks optional.
	PeerDependencies     map[string]string
	PeerDependenciesMeta map[string]PeerDepMeta
	Overrides            *Overrides
}

// specs returns every spec the project lists, the way "$name" overrides
// see them.
func (p Project) specs() map[string]string {
	m := map[string]string{}
	for _, g := range []map[string]string{p.PeerDependencies, p.DevDependencies, p.Dependencies, p.OptionalDependencies} {
		maps.Copy(m, g)
	}
	return m
}

// ResolveOptions configures Resolve.
type ResolveOptions struct {
	// Prev is the current lockfile, if any. Versions locked there are kept
	// when they still satisfy package.json, as `npm install` does.
	Prev *Lockfile
	// Warnf receives non-fatal problems, such as an optional dependency that
	// could not be resolved.
	Warnf func(format string, args ...any)
	// Fresh, when set, names the packages to pick from the registry again,
	// ignoring Prev, as for an update.
	Fresh func(name string) bool
}

type edgeKind int

const (
	edgeProd edgeKind = iota
	edgeDev
	edgeOptional
	edgePeer
)

type edge struct {
	from string // install location of the dependent; "" is the project
	name string // the name the dependent imports, which an alias may change
	spec string
	kind edgeKind
	// underOptional is set below an optional edge, where npm drops a failing
	// subtree with a warning instead of failing the install.
	underOptional bool
	scope         overrideScope // overrides that apply to the dependent's dependencies
	to            string        // install location it resolved to; "" when skipped
}

// target returns the package and range an edge asks for, looking through an
// "npm:real@range" alias.
func (e *edge) target() (name, spec string) {
	if n, s, ok := parseAlias(e.spec); ok {
		return n, s
	}
	return e.name, e.spec
}

func (e *edge) optional() bool { return e.kind == edgeOptional || e.underOptional }

type resolver struct {
	ctx   context.Context
	reg   *Registry
	opts  ResolveOptions
	nodes map[string]*LockPackage // install location -> package (flags unset)
	out   map[string][]*edge      // install location -> its dependencies
	fresh map[string]bool         // install locations picked from the registry
	prev  map[string][]*LockPackage
}

// Resolve computes the dependency tree of a project and returns its lockfile.
//
// Placement follows npm's hoisting: each package goes as close to the project
// root as it can without conflicting with a different version already there,
// and without hiding the copy that an already resolved dependent uses. An
// existing copy is reused when a dependent can already see one that satisfies
// its range. Required peer dependencies are installed next to their dependent.
// Every platform's optional packages are kept in the lock, as npm does;
// install time decides which ones to unpack.
//
// Packages are placed in the order npm's resolver uses, so that the lock
// comes out as npm's would. Known gaps compared with npm: a placed copy is
// never replaced by a newer one that all its dependents accept (npm's
// REPLACE), a conflicting peer is reported as a warning rather than an
// error, a copy is shared across override scopes, and bundled dependencies
// get no lock entries.
func Resolve(ctx context.Context, reg *Registry, p Project, opts ResolveOptions) (*Lockfile, error) {
	if opts.Warnf == nil {
		opts.Warnf = func(string, ...any) {}
	}
	r := &resolver{ctx: ctx, reg: reg, opts: opts, nodes: map[string]*LockPackage{},
		out: map[string][]*edge{}, fresh: map[string]bool{}}
	r.indexPrev()

	// The project's own dependencies, all groups together in name order. A
	// name listed in several groups counts once: optionalDependencies
	// override dependencies, which override devDependencies. (npm may give
	// devDependencies precedence for a name in both; unverified, and npm warns
	// about such a package.json anyway.)
	if err := p.Overrides.checkRoot(p.specs()); err != nil {
		return nil, err
	}
	var scope overrideScope
	if p.Overrides != nil {
		scope = overrideScope{p.Overrides}
	}
	root := map[string]*edge{}
	for name, spec := range p.PeerDependencies {
		if !p.PeerDependenciesMeta[name].Optional {
			root[name] = &edge{name: name, spec: spec, kind: edgePeer}
		}
	}
	for name, spec := range p.DevDependencies {
		root[name] = &edge{name: name, spec: spec, kind: edgeDev}
	}
	for name, spec := range p.Dependencies {
		root[name] = &edge{name: name, spec: spec, kind: edgeProd}
	}
	for name, spec := range p.OptionalDependencies {
		root[name] = &edge{name: name, spec: spec, kind: edgeOptional}
	}
	for _, name := range slices.Sorted(maps.Keys(root)) {
		e := root[name]
		e.scope = scope
		r.out[""] = append(r.out[""], e)
		r.prefetch(e)
	}

	// The order decides which copy gets a hoisted slot, so it follows npm's
	// (Arborist's buildIdealTree): placed packages wait in a queue ordered by
	// their depth in node_modules, then by location in locale order, and each
	// one's dependencies are placed in name order.
	queue := []string{""}
	for len(queue) > 0 {
		slices.SortFunc(queue, compareLocations)
		loc := queue[0]
		queue = queue[1:]
		edges := slices.Clone(r.out[loc])
		slices.SortStableFunc(edges, func(a, b *edge) int { return localeCompare(a.name, b.name) })
		for _, e := range edges {
			placed, err := r.place(e)
			if err != nil {
				return nil, err
			}
			if placed != "" {
				queue = append(queue, placed)
			}
		}
	}

	r.fillLibc()

	lf := &Lockfile{
		Name: p.Name, Version: p.Version, LockfileVersion: 3, Requires: true,
		Packages: map[string]*LockPackage{"": {
			Name: p.Name, Version: p.Version,
			Dependencies:         nilIfEmpty(p.Dependencies),
			DevDependencies:      nilIfEmpty(p.DevDependencies),
			OptionalDependencies: nilIfEmpty(p.OptionalDependencies),
			PeerDependencies:     nilIfEmpty(p.PeerDependencies),
			PeerDependenciesMeta: p.PeerDependenciesMeta,
		}},
	}
	if len(lf.Packages[""].PeerDependenciesMeta) == 0 {
		lf.Packages[""].PeerDependenciesMeta = nil
	}
	r.setFlags(lf)
	return lf, nil
}

// place resolves one edge and returns the location of the package it added,
// or "" when an existing copy serves it.
func (r *resolver) place(e *edge) (string, error) {
	loc, err := r.placeEdge(e)
	if err != nil && e.optional() {
		r.opts.Warnf("skipping optional dependency %s@%s: %v", e.name, e.spec, err)
		return "", nil
	}
	return loc, err
}

func (r *resolver) placeEdge(e *edge) (string, error) {
	realName, realSpec := e.target()
	if err := checkSupported(realName, realSpec); err != nil {
		return "", err
	}
	// A peer is installed beside its dependent, so the search starts one level up.
	start := e.from
	if e.kind == edgePeer {
		start = parentLocation(e.from)
	}
	existing, loc := r.findSlot(e, start, realName, realSpec)
	if existing != "" {
		e.to = existing
		return "", nil
	}

	pkg, fresh, err := r.choose(realName, realSpec)
	if err != nil {
		if e.from != "" {
			return "", fmt.Errorf("%s (required by %s): %w", e.name, packageName(e.from), err)
		}
		return "", err
	}
	r.fresh[loc] = fresh
	// The lock names the real package only for an alias.
	pkg.Name = ""
	if realName != e.name {
		pkg.Name = realName
	}
	r.nodes[loc] = pkg
	e.to = loc

	// The lock keeps the specs the package declares; edges carry what the
	// overrides make of them. (A copy is reused by any edge it satisfies,
	// even one from another override scope, where npm would keep them apart;
	// that matters only when one package sits under two different rules.)
	scope := e.scope.below(realName)
	add := func(deps map[string]string, kind edgeKind, skip func(string) bool) {
		for _, name := range slices.Sorted(maps.Keys(deps)) {
			if skip != nil && skip(name) {
				continue
			}
			c := &edge{from: loc, name: name, spec: scope.spec(name, deps[name]), kind: kind,
				underOptional: e.optional(), scope: scope}
			r.out[loc] = append(r.out[loc], c)
			r.prefetch(c)
		}
	}
	// optionalDependencies override dependencies of the same name (a lock
	// written by another tool may still list them in both).
	add(pkg.Dependencies, edgeProd, func(n string) bool { _, ok := pkg.OptionalDependencies[n]; return ok })
	add(pkg.OptionalDependencies, edgeOptional, nil)
	// npm 7+ installs required peers; optional peers are left to the user.
	add(pkg.PeerDependencies, edgePeer, func(n string) bool { return pkg.PeerDependenciesMeta[n].Optional })
	return loc, nil
}

// findSlot walks up from start the way Node resolves modules. It returns the
// location of a visible copy that satisfies the edge, or else where to put a
// new copy: the highest free location below the first conflicting copy whose
// use would not hide another copy from a dependent resolved earlier.
func (r *resolver) findSlot(e *edge, start, realName, realSpec string) (existing, place string) {
	var free []string // deepest first
	for dir := start; ; dir = parentLocation(dir) {
		loc := childLocation(dir, e.name)
		if p, ok := r.nodes[loc]; ok {
			if nodeName(loc, p) == realName && satisfies(p.Version, realSpec) {
				return loc, ""
			}
			if len(free) == 0 {
				// The nearest copy conflicts and there is no room below it:
				// typically a peer that the project pins to another version.
				// npm fails here (ERESOLVE); keep the copy and say so.
				r.opts.Warnf("%s@%s required by %s conflicts with %s@%s; using the latter",
					e.name, e.spec, describe(e.from), nodeName(loc, p), p.Version)
				return loc, ""
			}
			break
		}
		free = append(free, loc)
		if dir == "" {
			break
		}
	}
	for i := len(free) - 1; i >= 0; i-- {
		if !r.hides(free[i], e.name) {
			return "", free[i]
		}
	}
	// Even the deepest slot hides another copy. That needs the tree to be
	// rearranged, which gofront does not do yet.
	r.opts.Warnf("placing %s for %s hides another copy of it; the tree may not match npm's", e.name, describe(e.from))
	return "", free[0]
}

// hides reports whether a new package at slot would come before the copy that
// an already resolved dependent found further up, changing what it loads.
func (r *resolver) hides(slot, name string) bool {
	dir := parentLocation(slot)
	inside := func(loc string) bool { // loc is dir itself or below it
		return dir == "" || loc == dir || strings.HasPrefix(loc, dir+"/node_modules/")
	}
	below := dir + "/node_modules/"
	if dir == "" {
		below = "node_modules/"
	}
	for from, edges := range r.out {
		if !inside(from) {
			continue
		}
		for _, e := range edges {
			// A copy below dir is found before the slot and stays visible.
			if e.name == name && e.to != "" && e.to != slot && !strings.HasPrefix(e.to, below) {
				return true
			}
		}
	}
	return false
}

// prefetch starts fetching what an edge needs from the registry, unless the
// previous lock already has it, so that an unchanged tree needs no requests.
func (r *resolver) prefetch(e *edge) {
	name, spec := e.target()
	if r.fromPrev(name, spec) == nil && checkSupported(name, spec) == nil {
		r.reg.Prefetch(r.ctx, name)
	}
}

// choose picks the version for name@spec: a satisfying version from the
// previous lock if there is one, otherwise the registry's choice (fresh).
func (r *resolver) choose(name, spec string) (pkg *LockPackage, fresh bool, err error) {
	if prev := r.fromPrev(name, spec); prev != nil {
		return prev, false, nil
	}
	m, err := r.reg.Pick(r.ctx, name, spec)
	if err != nil {
		return nil, false, err
	}
	// The registry lists optional dependencies under "dependencies" too; npm's
	// lock keeps them only under "optionalDependencies".
	deps := maps.Clone(m.Dependencies)
	for n := range m.OptionalDependencies {
		delete(deps, n)
	}
	return &LockPackage{
		Version:              m.Version,
		Resolved:             m.Dist.Tarball,
		Integrity:            m.Dist.Integrity,
		HasInstallScript:     m.HasInstallScript,
		Dependencies:         nilIfEmpty(deps),
		OptionalDependencies: nilIfEmpty(m.OptionalDependencies),
		Bin:                  binMap(name, m.Bin),
		Engines:              m.Engines,
		OS:                   m.OS,
		CPU:                  m.CPU,
		Libc:                 m.Libc,
		PeerDependencies:     nilIfEmpty(m.PeerDependencies),
		PeerDependenciesMeta: m.PeerDependenciesMeta,
	}, true, nil
}

// fillLibc looks up the libc field of the platform-specific packages picked
// from the registry, concurrently. Without it a Linux install would unpack
// both the glibc and the musl build of tools such as Biome.
func (r *resolver) fillLibc() {
	var wg sync.WaitGroup
	for loc, p := range r.nodes {
		if !r.fresh[loc] || (len(p.OS) == 0 && len(p.CPU) == 0) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := nodeName(loc, p)
			libc, err := r.reg.Libc(r.ctx, name, p.Version)
			if err != nil {
				r.opts.Warnf("could not read libc of %s@%s: %v", name, p.Version, err)
				return
			}
			p.Libc = libc // each goroutine owns its own node
		}()
	}
	wg.Wait()
}

// indexPrev groups the previous lock's registry packages by real name.
func (r *resolver) indexPrev() {
	r.prev = map[string][]*LockPackage{}
	if r.opts.Prev == nil {
		return
	}
	for loc, p := range r.opts.Prev.Packages {
		if loc == "" || p.Resolved == "" || p.Link {
			continue
		}
		name := nodeName(loc, p)
		r.prev[name] = append(r.prev[name], p)
	}
}

func (r *resolver) fromPrev(name, spec string) *LockPackage {
	if r.opts.Fresh != nil && r.opts.Fresh(name) {
		return nil
	}
	var best *LockPackage
	var bestV *semver.Version
	for _, p := range r.prev[name] {
		if !satisfies(p.Version, spec) {
			continue
		}
		v, err := semver.NewVersion(p.Version)
		if err != nil {
			continue
		}
		if bestV == nil || v.GreaterThan(bestV) {
			best, bestV = p, v
		}
	}
	if best == nil {
		return nil
	}
	c := *best
	c.Dev, c.Optional, c.DevOptional, c.Peer = false, false, false, false
	return &c
}

// setFlags fills in the lock entries with npm's dev / optional / devOptional
// / peer flags. A package is "dev" when every path from the project to it
// starts at a devDependency, "optional" when every path passes an optional
// edge, "devOptional" when every path is one or the other but neither flag
// holds, and "peer" when every path passes a peer edge.
func (r *resolver) setFlags(lf *Lockfile) {
	type state struct{ dev, opt, peer bool }
	reached := map[string]map[state]bool{}
	var walk func(loc string, s state)
	walk = func(loc string, s state) {
		if reached[loc][s] {
			return
		}
		if reached[loc] == nil {
			reached[loc] = map[state]bool{}
		}
		reached[loc][s] = true
		for _, e := range r.out[loc] {
			if e.to != "" {
				walk(e.to, state{s.dev, s.opt || e.kind == edgeOptional, s.peer || e.kind == edgePeer})
			}
		}
	}
	for _, e := range r.out[""] {
		if e.to != "" {
			walk(e.to, state{dev: e.kind == edgeDev, opt: e.kind == edgeOptional, peer: e.kind == edgePeer})
		}
	}

	for loc, p := range r.nodes {
		seen := reached[loc]
		some := func(f func(state) bool) bool {
			for s := range seen {
				if f(s) {
					return true
				}
			}
			return false
		}
		p.Dev = !some(func(s state) bool { return !s.dev })
		p.Optional = !some(func(s state) bool { return !s.opt })
		p.DevOptional = !p.Dev && !p.Optional && !some(func(s state) bool { return !s.dev && !s.opt })
		p.Peer = !some(func(s state) bool { return !s.peer })
		lf.Packages[loc] = p
	}
}

// nodeName returns the real package name of a lock entry: its "name" for an
// alias, otherwise the name its location implies.
func nodeName(loc string, p *LockPackage) string {
	if p.Name != "" {
		return p.Name
	}
	return packageName(loc)
}

func describe(loc string) string {
	if loc == "" {
		return "the project"
	}
	return packageName(loc)
}

func childLocation(dir, name string) string {
	if dir == "" {
		return "node_modules/" + name
	}
	return dir + "/node_modules/" + name
}

// parentLocation returns the location whose node_modules holds loc:
// "node_modules/a/node_modules/b" -> "node_modules/a", "node_modules/a" -> "".
func parentLocation(loc string) string {
	i := strings.LastIndex(loc, "/node_modules/")
	if i < 0 {
		return ""
	}
	return loc[:i]
}

// packageName returns the package name an install location implies.
func packageName(loc string) string {
	i := strings.LastIndex(loc, "node_modules/")
	if i < 0 {
		return loc
	}
	return loc[i+len("node_modules/"):]
}

func nilIfEmpty[M ~map[K]V, K comparable, V any](m M) M {
	if len(m) == 0 {
		return nil
	}
	return m
}
