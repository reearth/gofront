package main

// Minimal npm dependency resolver for the Phase 0 spike.
// It reads package.json, resolves ranges against the npm registry, places
// packages with npm-style hoisting and writes a lockfileVersion 3
// package-lock.json that npmgo can install from.
//
// Deliberately out of scope for the spike: peerDependencies auto-install,
// optionalDependencies, overrides, aliases (npm:), git/file specs.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
)

const registry = "https://registry.npmjs.org"

type packageJSON struct {
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Dependencies    map[string]string `json:"dependencies,omitempty"`
	DevDependencies map[string]string `json:"devDependencies,omitempty"`
}

// Abbreviated registry metadata (Accept: application/vnd.npm.install-v1+json).
type packument struct {
	Name     string                      `json:"name"`
	DistTags map[string]string           `json:"dist-tags"`
	Versions map[string]packumentVersion `json:"versions"`
}

type packumentVersion struct {
	Version              string            `json:"version"`
	Dependencies         map[string]string `json:"dependencies,omitempty"`
	OptionalDependencies map[string]string `json:"optionalDependencies,omitempty"`
	PeerDependencies     map[string]string `json:"peerDependencies,omitempty"`
	HasInstallScript     bool              `json:"hasInstallScript,omitempty"`
	Dist                 struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

type registryClient struct {
	mu    sync.Mutex
	cache map[string]*packument
	hits  int
}

func (c *registryClient) get(name string) (*packument, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.cache[name]; ok {
		return p, nil
	}
	c.hits++
	req, err := http.NewRequest("GET", registry+"/"+strings.Replace(url.PathEscape(name), "%40", "@", 1), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.npm.install-v1+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s: registry returned %s", name, res.Status)
	}
	var p packument
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	c.cache[name] = &p
	return &p, nil
}

// pick returns the highest version satisfying spec, preferring dist-tags.latest
// when it satisfies (npm's behaviour).
func (c *registryClient) pick(name, spec string) (*packumentVersion, error) {
	p, err := c.get(name)
	if err != nil {
		return nil, err
	}
	if v, ok := p.DistTags[spec]; ok {
		pv := p.Versions[v]
		return &pv, nil
	}
	if spec == "" {
		spec = "*"
	}
	cons, err := semver.NewConstraint(spec)
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", name, spec, err)
	}
	if latest, ok := p.DistTags["latest"]; ok {
		if v, err := semver.NewVersion(latest); err == nil && cons.Check(v) {
			pv := p.Versions[latest]
			return &pv, nil
		}
	}
	var best *semver.Version
	for s := range p.Versions {
		v, err := semver.NewVersion(s)
		if err != nil || v.Prerelease() != "" || !cons.Check(v) {
			continue
		}
		if best == nil || v.GreaterThan(best) {
			best = v
		}
	}
	if best == nil {
		return nil, fmt.Errorf("%s: no version satisfies %q", name, spec)
	}
	pv := p.Versions[best.Original()]
	return &pv, nil
}

type lockPackage struct {
	Name             string            `json:"name,omitempty"`
	Version          string            `json:"version,omitempty"`
	Resolved         string            `json:"resolved,omitempty"`
	Integrity        string            `json:"integrity,omitempty"`
	Dev              bool              `json:"dev,omitempty"`
	HasInstallScript bool              `json:"hasInstallScript,omitempty"`
	Dependencies     map[string]string `json:"dependencies,omitempty"`
	DevDependencies  map[string]string `json:"devDependencies,omitempty"`
	PeerDependencies map[string]string `json:"peerDependencies,omitempty"`

	prodReachable bool
}

type lockfile struct {
	Name            string                  `json:"name"`
	Version         string                  `json:"version,omitempty"`
	LockfileVersion int                     `json:"lockfileVersion"`
	Requires        bool                    `json:"requires"`
	Packages        map[string]*lockPackage `json:"packages"`
}

// findSlot walks up from the parent's install location like Node's module
// resolution and returns the existing entry that satisfies spec, or the
// location where a new copy should go (hoisted as high as possible without
// conflicting).
func findSlot(pkgs map[string]*lockPackage, parent, name string, cons *semver.Constraints) (existing string, place string) {
	dir := parent
	place = ""
	for {
		key := path.Join(dir, "node_modules", name)
		if dir == "" {
			key = "node_modules/" + name
		}
		if p, ok := pkgs[key]; ok {
			v, err := semver.NewVersion(p.Version)
			if err == nil && (cons == nil || cons.Check(v)) {
				return key, ""
			}
			// conflict: must be placed below this level
			if place == "" {
				return "", nestedKey(parent, name)
			}
			return "", place
		}
		place = key
		if dir == "" {
			return "", place
		}
		dir = parentDir(dir)
	}
}

func nestedKey(parent, name string) string {
	if parent == "" {
		return "node_modules/" + name
	}
	return parent + "/node_modules/" + name
}

// parentDir returns the install location that owns dir's node_modules,
// e.g. "node_modules/a/node_modules/b" -> "node_modules/a", "node_modules/a" -> "".
func parentDir(dir string) string {
	i := strings.LastIndex(dir, "/node_modules/")
	if i < 0 {
		return ""
	}
	return dir[:i]
}

func resolve(dir string) (*lockfile, *registryClient, error) {
	b, err := os.ReadFile(path.Join(dir, "package.json"))
	if err != nil {
		return nil, nil, err
	}
	var pj packageJSON
	if err := json.Unmarshal(b, &pj); err != nil {
		return nil, nil, err
	}
	rc := &registryClient{cache: map[string]*packument{}}
	lf := &lockfile{Name: pj.Name, Version: pj.Version, LockfileVersion: 3, Requires: true,
		Packages: map[string]*lockPackage{"": {Name: pj.Name, Version: pj.Version, Dependencies: pj.Dependencies, DevDependencies: pj.DevDependencies}}}

	type job struct {
		parent, name, spec string
		prod               bool
	}
	var queue []job
	for _, n := range sortedKeys(pj.Dependencies) {
		queue = append(queue, job{"", n, pj.Dependencies[n], true})
	}
	for _, n := range sortedKeys(pj.DevDependencies) {
		queue = append(queue, job{"", n, pj.DevDependencies[n], false})
	}

	// Breadth-first so that shallower requirements claim the hoisted slots.
	for len(queue) > 0 {
		j := queue[0]
		queue = queue[1:]
		var cons *semver.Constraints
		if c, err := semver.NewConstraint(j.spec); err == nil {
			cons = c
		}
		existing, place := findSlot(lf.Packages, j.parent, j.name, cons)
		if existing != "" {
			p := lf.Packages[existing]
			if j.prod && !p.prodReachable {
				// Re-walk its dependencies as production.
				p.prodReachable = true
				for _, n := range sortedKeys(p.Dependencies) {
					queue = append(queue, job{existing, n, p.Dependencies[n], true})
				}
			}
			continue
		}
		pv, err := rc.pick(j.name, j.spec)
		if err != nil {
			return nil, nil, err
		}
		lf.Packages[place] = &lockPackage{
			Version: pv.Version, Resolved: pv.Dist.Tarball, Integrity: pv.Dist.Integrity,
			HasInstallScript: pv.HasInstallScript, Dependencies: pv.Dependencies,
			PeerDependencies: pv.PeerDependencies, prodReachable: j.prod,
		}
		for _, n := range sortedKeys(pv.Dependencies) {
			queue = append(queue, job{place, n, pv.Dependencies[n], j.prod})
		}
	}
	for k, p := range lf.Packages {
		if k != "" {
			p.Dev = !p.prodReachable
		}
	}
	return lf, rc, nil
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
