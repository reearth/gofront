package npm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/eukarya-inc/gofront/internal/fsutil"
)

// Lockfile is a package-lock.json with lockfileVersion 3: only the "packages"
// section, keyed by install location ("" for the project itself).
type Lockfile struct {
	Name            string                  `json:"name"`
	Version         string                  `json:"version,omitempty"`
	LockfileVersion int                     `json:"lockfileVersion"`
	Requires        bool                    `json:"requires"`
	Packages        map[string]*LockPackage `json:"packages"`
}

// LockPackage is one entry of the "packages" section. Field order follows npm's
// output so that diffs against an npm-written lock stay small.
//
// npm also writes license, funding and deprecated, which the abbreviated
// registry metadata gofront reads does not carry; a lock rewritten by gofront
// drops them. They do not affect installs.
type LockPackage struct {
	Name                 string                 `json:"name,omitempty"`
	Version              string                 `json:"version,omitempty"`
	Resolved             string                 `json:"resolved,omitempty"`
	Integrity            string                 `json:"integrity,omitempty"`
	Link                 bool                   `json:"link,omitempty"`
	Dev                  bool                   `json:"dev,omitempty"`
	Optional             bool                   `json:"optional,omitempty"`
	DevOptional          bool                   `json:"devOptional,omitempty"`
	Peer                 bool                   `json:"peer,omitempty"`
	HasInstallScript     bool                   `json:"hasInstallScript,omitempty"`
	Dependencies         map[string]string      `json:"dependencies,omitempty"`
	DevDependencies      map[string]string      `json:"devDependencies,omitempty"`
	OptionalDependencies map[string]string      `json:"optionalDependencies,omitempty"`
	Bin                  map[string]string      `json:"bin,omitempty"`
	Engines              json.RawMessage        `json:"engines,omitempty"`
	OS                   []string               `json:"os,omitempty"`
	CPU                  []string               `json:"cpu,omitempty"`
	Libc                 []string               `json:"libc,omitempty"`
	PeerDependencies     map[string]string      `json:"peerDependencies,omitempty"`
	PeerDependenciesMeta map[string]PeerDepMeta `json:"peerDependenciesMeta,omitempty"`
}

// ErrOldLockfile is returned for lockfileVersion 1, which has no "packages"
// section. Callers resolve from scratch instead.
var ErrOldLockfile = errors.New("lockfileVersion 1 is not supported")

// ReadLockfile reads a lockfile. A missing file returns (nil, nil).
func ReadLockfile(path string) (*Lockfile, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lf Lockfile
	if err := json.Unmarshal(b, &lf); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if lf.LockfileVersion < 2 || lf.Packages == nil {
		return nil, fmt.Errorf("%s: %w", path, ErrOldLockfile)
	}
	return &lf, nil
}

// Marshal encodes the lockfile as npm does: two-space indent and a trailing
// newline. encoding/json sorts map keys, which puts "" first and the rest in
// byte order; npm uses a locale-aware order, which differs only for unusual
// names.
func (lf *Lockfile) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(lf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Write saves the lockfile to path.
func (lf *Lockfile) Write(path string) error {
	b, err := lf.Marshal()
	if err != nil {
		return err
	}
	return fsutil.WriteFile(path, b)
}

// InSync reports whether the lock was generated from p: its root entry lists
// the same dependencies, and every dependency resolves to a version that
// satisfies its spec once p's overrides apply, which an added, changed or
// removed override would break.
func (lf *Lockfile) InSync(p Project) bool {
	root := lf.Packages[""]
	if root == nil {
		return false
	}
	// len 0 on both sides counts as equal, so nil and {} match.
	if !maps.Equal(root.Dependencies, p.Dependencies) || !maps.Equal(root.DevDependencies, p.DevDependencies) ||
		!maps.Equal(root.OptionalDependencies, p.OptionalDependencies) || !maps.Equal(root.PeerDependencies, p.PeerDependencies) {
		return false
	}
	var scope overrideScope
	if p.Overrides != nil {
		scope = overrideScope{p.Overrides}
	}
	return lf.satisfied(scope)
}

// lockDep is one dependency of a lock entry.
type lockDep struct {
	spec           string
	optional, peer bool
}

// deps lists what the entry at loc depends on. For the project, a name in
// several groups counts once, with the precedence Resolve gives it.
func (lf *Lockfile) deps(loc string) map[string]lockDep {
	p := lf.Packages[loc]
	m := map[string]lockDep{}
	for name, spec := range p.PeerDependencies {
		if !p.PeerDependenciesMeta[name].Optional {
			m[name] = lockDep{spec: spec, peer: true}
		}
	}
	if loc == "" {
		for name, spec := range p.DevDependencies {
			m[name] = lockDep{spec: spec}
		}
	}
	for name, spec := range p.Dependencies {
		m[name] = lockDep{spec: spec}
	}
	for name, spec := range p.OptionalDependencies {
		m[name] = lockDep{spec: spec, optional: true}
	}
	return m
}

// satisfied checks every dependency of the tree. A copy can be shared by
// dependents under different override rules (gofront reuses it; so does npm
// through peers), so it first gathers every scope that reaches each copy,
// and a dependency passes when its version satisfies the spec under one of
// them. Peers are followed but not checked: a lock written with npm's
// legacy-peer-deps lacks them, and a conflicting peer is kept on purpose.
func (lf *Lockfile) satisfied(rootScope overrideScope) bool {
	type visit struct {
		loc   string
		scope overrideScope
	}
	scopes := map[string][]overrideScope{}
	seen := map[string]bool{}
	queue := []visit{{"", rootScope}}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		key := v.loc + "\x00" + scopeKey(v.scope)
		if seen[key] {
			continue
		}
		seen[key] = true
		scopes[v.loc] = append(scopes[v.loc], v.scope)
		for name, d := range lf.deps(v.loc) {
			if target := lf.lookup(v.loc, name); target != "" {
				realName := name
				if n, _, ok := parseAlias(v.scope.spec(name, d.spec)); ok {
					realName = n
				}
				queue = append(queue, visit{target, v.scope.below(realName)})
			}
		}
	}

	for loc, reaching := range scopes {
		for name, d := range lf.deps(loc) {
			if d.peer {
				continue
			}
			target := lf.lookup(loc, name)
			if target == "" {
				if d.optional {
					continue
				}
				return false
			}
			tp := lf.Packages[target]
			ok := false
			for _, sc := range reaching {
				spec := d.spec
				if loc != "" {
					spec = sc.spec(name, spec)
				}
				realName, realSpec := name, spec
				if n, s, isAlias := parseAlias(spec); isAlias {
					realName, realSpec = n, s
				}
				if nodeName(target, tp) == realName && versionValid(tp.Version, realSpec) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
	}
	return true
}

// scopeKey identifies a scope by the rule sets in it.
func scopeKey(s overrideScope) string {
	var b strings.Builder
	for _, o := range s {
		fmt.Fprintf(&b, "%p,", o)
	}
	return b.String()
}

// versionValid is npm's test of whether an installed version serves a spec:
// a dist-tag ("latest", "next") accepts any version, as does "*" (prereleases
// included); a range needs a satisfying version.
func versionValid(version, spec string) bool {
	if spec == "" || spec == "*" || !isRange(spec) {
		return true
	}
	return satisfies(version, spec)
}

// Check rejects locks that gofront cannot install and locks that are
// incomplete: an entry outside node_modules (workspaces, file: directories),
// a link or file:/git package, or a required dependency that the lock does not
// provide where Node would look for it, as after a bad merge.
func (lf *Lockfile) Check() error {
	for _, loc := range lf.locations() {
		p := lf.Packages[loc]
		if !strings.HasPrefix(loc, "node_modules/") || p.Link {
			return fmt.Errorf("package-lock.json: %s is a local package (workspace, link or file:), which is not supported yet", loc)
		}
		if p.Resolved != "" && !strings.HasPrefix(p.Resolved, "http://") && !strings.HasPrefix(p.Resolved, "https://") {
			return fmt.Errorf("package-lock.json: %s comes from %s; only registry packages are supported yet", loc, p.Resolved)
		}
	}
	for _, loc := range slices.Concat([]string{""}, lf.locations()) {
		p := lf.Packages[loc]
		// Peers are left out: a lock written with npm's legacy-peer-deps
		// legitimately lacks them.
		required := map[string]string{}
		maps.Copy(required, p.Dependencies)
		if loc == "" {
			maps.Copy(required, p.DevDependencies)
		}
		for name := range required {
			if _, ok := p.OptionalDependencies[name]; ok {
				continue
			}
			if lf.lookup(loc, name) == "" {
				return fmt.Errorf("package-lock.json is incomplete: %s needs %s; run gofront install without --frozen", describe(loc), name)
			}
		}
	}
	return nil
}

// lookup finds name from loc the way Node does and returns its location.
func (lf *Lockfile) lookup(loc, name string) string {
	for dir := loc; ; dir = parentLocation(dir) {
		if c := childLocation(dir, name); lf.Packages[c] != nil {
			return c
		}
		if dir == "" {
			return ""
		}
	}
}

// Platform is where packages get installed, in Node's terms.
type Platform struct {
	OS   string // process.platform: linux, darwin, win32, ...
	Arch string // process.arch: x64, arm64, ...
	Libc string // glibc or musl on Linux, "" elsewhere
}

// HostPlatform is the platform gofront runs on.
func HostPlatform() Platform {
	p := Platform{OS: NodeOS(runtime.GOOS), Arch: NodeArch(runtime.GOARCH)}
	if runtime.GOOS == "linux" {
		p.Libc = "glibc"
		// musl's dynamic loader is /lib/ld-musl-<arch>.so.1.
		if m, _ := filepath.Glob("/lib/ld-musl-*.so.1"); len(m) > 0 {
			p.Libc = "musl"
		}
	}
	return p
}

// ForPlatform returns a copy of the lock without the optional packages that do
// not run on p, such as the other platforms' builds of tsc or Biome. npm skips
// them at install time; npmgo does not, so gofront filters first.
func (lf *Lockfile) ForPlatform(p Platform) *Lockfile {
	out := *lf
	out.Packages = make(map[string]*LockPackage, len(lf.Packages))
	for k, pkg := range lf.Packages {
		if k != "" && (pkg.Optional || pkg.DevOptional) && !p.Matches(pkg.OS, pkg.CPU, pkg.Libc) {
			continue
		}
		out.Packages[k] = pkg
	}
	return &out
}

// Matches applies npm's os/cpu/libc lists, which may hold "!name"
// exclusions. A libc list only matches on Linux, as in npm.
func (p Platform) Matches(osList, cpuList, libcList []string) bool {
	return listMatches(osList, p.OS) && listMatches(cpuList, p.Arch) && listMatches(libcList, p.Libc)
}

// NodeOS maps GOOS to Node's process.platform.
func NodeOS(goos string) string {
	switch goos {
	case "windows":
		return "win32"
	case "illumos", "solaris":
		return "sunos"
	}
	return goos
}

// NodeArch maps GOARCH to Node's process.arch.
func NodeArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	case "ppc64le":
		return "ppc64"
	case "mips64le":
		return "mips64el"
	case "mipsle":
		return "mipsel"
	}
	return goarch
}

func listMatches(list []string, value string) bool {
	if len(list) == 0 {
		return true
	}
	allNegated := true
	for _, item := range list {
		if name, ok := strings.CutPrefix(item, "!"); ok {
			if name == value {
				return false
			}
			continue
		}
		allNegated = false
		if item == value {
			return true
		}
	}
	return allNegated
}

// locations returns the lock's install locations sorted, root excluded.
func (lf *Lockfile) locations() []string {
	keys := slices.Sorted(maps.Keys(lf.Packages))
	return slices.DeleteFunc(keys, func(k string) bool { return k == "" })
}

// RootVersion returns the version of name that the project itself sees
// (node_modules/<name>), or "".
func (lf *Lockfile) RootVersion(name string) string {
	if p := lf.Packages["node_modules/"+name]; p != nil {
		return p.Version
	}
	return ""
}

// Has reports whether any entry of the lock is the package name.
func (lf *Lockfile) Has(name string) bool {
	for loc, p := range lf.Packages {
		if loc != "" && nodeName(loc, p) == name {
			return true
		}
	}
	return false
}
