package npm

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeRegistry serves packuments built from "name@version" -> manifest, and
// version documents at /name/version. Like the real registry, the
// abbreviated packument leaves out "libc"; only the version document has it.
func fakeRegistry(t *testing.T, latest map[string]string, versions map[string]Manifest) *Registry {
	t.Helper()
	docs := map[string]*Packument{}
	full := map[string]Manifest{} // "name/version" -> manifest
	for key, m := range versions {
		at := strings.LastIndex(key, "@")
		name, v := key[:at], key[at+1:]
		p := docs[name]
		if p == nil {
			p = &Packument{Name: name, DistTags: map[string]string{}, Versions: map[string]Manifest{}}
			docs[name] = p
		}
		m.Name, m.Version = name, v
		m.Dist.Tarball = "https://registry.example/" + name + "/-/" + v + ".tgz"
		m.Dist.Integrity = "sha512-" + name + v
		full[name+"/"+v] = m
		m.Libc = nil
		p.Versions[v] = m
	}
	for name, v := range latest {
		docs[name].DistTags["latest"] = v
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.Replace(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "%2f", "/", 1)
		if p, ok := docs[path]; ok {
			_ = json.NewEncoder(w).Encode(p)
			return
		}
		if m, ok := full[path]; ok {
			_ = json.NewEncoder(w).Encode(m)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewRegistry(srv.URL)
}

func versionsOf(lf *Lockfile) map[string]string {
	m := map[string]string{}
	for loc, p := range lf.Packages {
		if loc != "" {
			m[loc] = p.Version
		}
	}
	return m
}

func TestResolveHoistsAndNestsConflicts(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"a": "1.0.0", "b": "1.0.0", "c": "2.0.0"}, map[string]Manifest{
		"a@1.0.0": {Dependencies: map[string]string{"c": "^1.0.0"}},
		"b@1.0.0": {Dependencies: map[string]string{"c": "^1.0.0"}},
		"c@1.0.0": {},
		"c@1.5.0": {},
		"c@2.0.0": {},
	})
	lf, err := Resolve(context.Background(), reg, Project{
		Name:         "app",
		Dependencies: map[string]string{"a": "^1.0.0", "b": "^1.0.0", "c": "^2.0.0"},
	}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := versionsOf(lf)
	want := map[string]string{
		"node_modules/a":                "1.0.0",
		"node_modules/b":                "1.0.0",
		"node_modules/c":                "2.0.0",
		"node_modules/a/node_modules/c": "1.5.0",
		"node_modules/b/node_modules/c": "1.5.0",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}

func TestResolveFlags(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"app-dep": "1.0.0", "tool": "1.0.0", "shared": "1.0.0", "tool-linux": "1.0.0", "tool-linux-musl": "1.0.0", "tool-darwin": "1.0.0"}, map[string]Manifest{
		"app-dep@1.0.0": {Dependencies: map[string]string{"shared": "^1.0.0"}},
		"tool@1.0.0": {
			Dependencies:         map[string]string{"shared": "^1.0.0", "tool-linux": "1.0.0", "tool-linux-musl": "1.0.0", "tool-darwin": "1.0.0"},
			OptionalDependencies: map[string]string{"tool-linux": "1.0.0", "tool-linux-musl": "1.0.0", "tool-darwin": "1.0.0"},
		},
		"shared@1.0.0":          {},
		"tool-linux@1.0.0":      {OS: []string{"linux"}, Libc: []string{"glibc"}},
		"tool-linux-musl@1.0.0": {OS: []string{"linux"}, Libc: []string{"musl"}},
		"tool-darwin@1.0.0":     {OS: []string{"darwin"}},
	})
	lf, err := Resolve(context.Background(), reg, Project{
		Name:            "app",
		Dependencies:    map[string]string{"app-dep": "^1.0.0"},
		DevDependencies: map[string]string{"tool": "^1.0.0"},
	}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	type flags struct{ dev, opt, devOpt bool }
	check := func(loc string, want flags) {
		t.Helper()
		p := lf.Packages[loc]
		if p == nil {
			t.Fatalf("%s missing", loc)
		}
		if got := (flags{p.Dev, p.Optional, p.DevOptional}); got != want {
			t.Errorf("%s flags = %+v, want %+v", loc, got, want)
		}
	}
	check("node_modules/app-dep", flags{})
	check("node_modules/shared", flags{}) // reachable from production
	check("node_modules/tool", flags{dev: true})
	check("node_modules/tool-linux", flags{dev: true, opt: true})

	// The registry lists optional dependencies under dependencies as well;
	// the lock keeps them only as optional, as npm does.
	if _, ok := lf.Packages["node_modules/tool"].Dependencies["tool-linux"]; ok {
		t.Error("tool-linux should not be listed in tool's dependencies")
	}

	host := lf.ForPlatform(Platform{OS: "linux", Arch: "x64", Libc: "glibc"})
	if _, ok := host.Packages["node_modules/tool-darwin"]; ok {
		t.Error("ForPlatform(linux) kept the darwin build")
	}
	if _, ok := host.Packages["node_modules/tool-linux"]; !ok {
		t.Error("ForPlatform(linux) dropped the linux build")
	}
	// libc comes from the version document, not the abbreviated packument.
	if _, ok := host.Packages["node_modules/tool-linux-musl"]; ok {
		t.Error("ForPlatform(linux glibc) kept the musl build")
	}
}

func TestResolveInstallsRequiredPeers(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"plugin": "1.0.0", "host": "2.0.0", "extra": "1.0.0"}, map[string]Manifest{
		"plugin@1.0.0": {
			PeerDependencies:     map[string]string{"host": "^2.0.0", "extra": "^1.0.0"},
			PeerDependenciesMeta: map[string]PeerDepMeta{"extra": {Optional: true}},
		},
		"host@2.0.0":  {},
		"extra@1.0.0": {},
	})
	lf, err := Resolve(context.Background(), reg, Project{Name: "app", Dependencies: map[string]string{"plugin": "^1.0.0"}}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if lf.Packages["node_modules/host"] == nil {
		t.Error("required peer host was not installed")
	}
	if lf.Packages["node_modules/extra"] != nil {
		t.Error("optional peer extra was installed")
	}
}

func TestResolveKeepsLockedVersions(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"a": "1.2.0"}, map[string]Manifest{"a@1.1.0": {}, "a@1.2.0": {}})
	prev := &Lockfile{LockfileVersion: 3, Packages: map[string]*LockPackage{
		"":               {},
		"node_modules/a": {Version: "1.1.0", Resolved: "https://registry.example/a/-/1.1.0.tgz", Integrity: "sha512-a1.1.0"},
	}}
	lf, err := Resolve(context.Background(), reg, Project{Name: "app", Dependencies: map[string]string{"a": "^1.0.0"}}, ResolveOptions{Prev: prev})
	if err != nil {
		t.Fatal(err)
	}
	if v := lf.Packages["node_modules/a"].Version; v != "1.1.0" {
		t.Errorf("a = %s, want the locked 1.1.0", v)
	}
	if reg.Requests() != 0 {
		t.Errorf("made %d registry requests, want 0", reg.Requests())
	}
}

func TestResolveSkipsUnresolvableOptional(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"a": "1.0.0"}, map[string]Manifest{
		"a@1.0.0": {OptionalDependencies: map[string]string{"gone": "^1.0.0"}},
	})
	var warnings []string
	lf, err := Resolve(context.Background(), reg, Project{Name: "app", Dependencies: map[string]string{"a": "^1.0.0"}},
		ResolveOptions{Warnf: func(f string, a ...any) { warnings = append(warnings, f) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(lf.Packages) != 2 || len(warnings) != 1 {
		t.Errorf("packages = %v, warnings = %v", versionsOf(lf), warnings)
	}
}

func TestPick(t *testing.T) {
	p := &Packument{
		DistTags: map[string]string{"latest": "1.2.0", "rc": "2.0.0-rc.1"},
		Versions: map[string]Manifest{"1.0.0": {}, "1.2.0": {}, "1.3.0": {}, "2.0.0-rc.1": {}},
	}
	for spec, want := range map[string]string{
		"":           "1.2.0", // latest wins when it satisfies
		"^1.0.0":     "1.2.0",
		">=1.3.0":    "1.3.0", // latest does not satisfy: highest match
		"rc":         "2.0.0-rc.1",
		"2.0.0-rc.1": "2.0.0-rc.1",
		"~1.0.0":     "1.0.0",
	} {
		m, err := pick(p, "x", spec)
		if err != nil {
			t.Errorf("pick(%q): %v", spec, err)
			continue
		}
		if m.Version != want {
			t.Errorf("pick(%q) = %s, want %s", spec, m.Version, want)
		}
	}
	if _, err := pick(p, "x", "^3.0.0"); err == nil {
		t.Error("pick(^3.0.0) should fail")
	}
}

func TestSplitArg(t *testing.T) {
	for arg, want := range map[string][2]string{
		"react":             {"react", ""},
		"react@^19":         {"react", "^19"},
		"@types/react":      {"@types/react", ""},
		"@types/react@19.1": {"@types/react", "19.1"},
		"typescript@rc":     {"typescript", "rc"},
		"cjs@npm:real@^1":   {"cjs", "npm:real@^1"},
	} {
		n, s := SplitArg(arg)
		if n != want[0] || s != want[1] {
			t.Errorf("SplitArg(%q) = %q, %q", arg, n, s)
		}
	}
}

func TestPlatformMatches(t *testing.T) {
	linux := Platform{OS: NodeOS("linux"), Arch: NodeArch("amd64"), Libc: "glibc"}
	win := Platform{OS: NodeOS("windows"), Arch: NodeArch("amd64")}
	mac := Platform{OS: NodeOS("darwin"), Arch: NodeArch("arm64")}
	for _, tc := range []struct {
		os, cpu, libc []string
		p             Platform
		want          bool
	}{
		{nil, nil, nil, linux, true},
		{[]string{"darwin"}, []string{"arm64"}, nil, mac, true},
		{[]string{"win32"}, []string{"x64"}, nil, win, true},
		{[]string{"linux"}, nil, nil, mac, false},
		{[]string{"!win32"}, nil, nil, linux, true},
		{[]string{"!win32"}, nil, nil, win, false},
		{[]string{"linux"}, []string{"x64"}, []string{"musl"}, linux, false},
		{[]string{"linux"}, []string{"x64"}, []string{"glibc"}, linux, true},
	} {
		if got := tc.p.Matches(tc.os, tc.cpu, tc.libc); got != tc.want {
			t.Errorf("%+v.Matches(%v, %v, %v) = %v", tc.p, tc.os, tc.cpu, tc.libc, got)
		}
	}
}

// A package placed later must not hide the copy that an earlier dependent
// resolved to. Here a@1 needs x@^1 (hoisted to the root) and its nested
// d@1 needs x@^2: x@2 has to go under d, not under a, where a would load it.
func TestResolveDoesNotHideEarlierCopies(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"a": "1.0.0", "d": "2.0.0", "x": "2.0.0"}, map[string]Manifest{
		"a@1.0.0": {Dependencies: map[string]string{"d": "^1.0.0", "x": "^1.0.0"}},
		"d@1.0.0": {Dependencies: map[string]string{"x": "^2.0.0"}},
		"d@2.0.0": {},
		"x@1.0.0": {},
		"x@2.0.0": {},
	})
	var warnings []string
	lf, err := Resolve(context.Background(), reg, Project{
		Name:         "app",
		Dependencies: map[string]string{"a": "^1.0.0", "d": "^2.0.0"},
	}, ResolveOptions{Warnf: func(f string, a ...any) { warnings = append(warnings, f) }})
	if err != nil {
		t.Fatal(err)
	}
	got := versionsOf(lf)
	want := map[string]string{
		"node_modules/a":                               "1.0.0",
		"node_modules/d":                               "2.0.0",
		"node_modules/x":                               "1.0.0",
		"node_modules/a/node_modules/d":                "1.0.0",
		"node_modules/a/node_modules/d/node_modules/x": "2.0.0",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if len(warnings) != 0 {
		t.Errorf("warnings: %v", warnings)
	}
}

func TestResolveAlias(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"string-width": "7.0.0"}, map[string]Manifest{
		"string-width@4.2.3": {},
		"string-width@7.0.0": {},
	})
	lf, err := Resolve(context.Background(), reg, Project{Name: "app", Dependencies: map[string]string{
		"string-width":     "^7.0.0",
		"string-width-cjs": "npm:string-width@^4.2.0",
	}}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p := lf.Packages["node_modules/string-width-cjs"]; p == nil || p.Name != "string-width" || p.Version != "4.2.3" {
		t.Errorf("alias entry = %+v", p)
	}
	if p := lf.Packages["node_modules/string-width"]; p == nil || p.Name != "" || p.Version != "7.0.0" {
		t.Errorf("real entry = %+v", p)
	}
}

// A failure anywhere below an optional dependency drops it with a warning,
// as npm does, instead of failing the whole resolve.
func TestResolveToleratesFailuresBelowOptional(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"native": "1.0.0"}, map[string]Manifest{
		"native@1.0.0": {Dependencies: map[string]string{"gone": "^1.0.0"}},
	})
	var warnings []string
	_, err := Resolve(context.Background(), reg, Project{Name: "app", OptionalDependencies: map[string]string{"native": "^1.0.0"}},
		ResolveOptions{Warnf: func(f string, a ...any) { warnings = append(warnings, f) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings = %v", warnings)
	}
}

func TestSatisfiesPrerelease(t *testing.T) {
	for _, tc := range []struct {
		version, spec string
		want          bool
	}{
		{"1.2.3-beta.2", "^1.2.3-beta.1", true},
		{"1.5.0-alpha.1", "^1.2.3-beta.1", false}, // other tuple: npm says no
		{"1.4.0", "^1.2.3-beta.1", true},
		{"1.5.0-beta", ">=1.0.0 <2.0.0-0", false},
		{"2.0.0-rc.1", "^1.0.0", false},
	} {
		if got := satisfies(tc.version, tc.spec); got != tc.want {
			t.Errorf("satisfies(%s, %s) = %v", tc.version, tc.spec, got)
		}
	}
}

func TestLockfileCheck(t *testing.T) {
	ok := &Lockfile{Packages: map[string]*LockPackage{
		"":               {Dependencies: map[string]string{"a": "^1"}},
		"node_modules/a": {Version: "1.0.0", Resolved: "https://r/a.tgz", Dependencies: map[string]string{"b": "^1"}},
		"node_modules/b": {Version: "1.0.0", Resolved: "https://r/b.tgz"},
	}}
	if err := ok.Check(); err != nil {
		t.Errorf("Check: %v", err)
	}
	delete(ok.Packages, "node_modules/b")
	if err := ok.Check(); err == nil {
		t.Error("Check accepted a lock missing b")
	}
	local := &Lockfile{Packages: map[string]*LockPackage{
		"":               {Dependencies: map[string]string{"a": "file:../a"}},
		"node_modules/a": {Link: true, Resolved: "../a"},
	}}
	if err := local.Check(); err == nil {
		t.Error("Check accepted a linked package")
	}
}

func TestInSync(t *testing.T) {
	lf := &Lockfile{Packages: map[string]*LockPackage{
		"":               {Dependencies: map[string]string{"a": "^1"}},
		"node_modules/a": {Version: "1.2.0", Dependencies: map[string]string{"b": "^1"}},
		"node_modules/b": {Version: "1.5.0"},
	}}
	deps := map[string]string{"a": "^1"}
	if !lf.InSync(Project{Dependencies: deps, DevDependencies: map[string]string{}}) {
		t.Error("same dependencies reported out of sync")
	}
	if lf.InSync(Project{Dependencies: map[string]string{"a": "^2"}}) {
		t.Error("changed range reported in sync")
	}
	if lf.InSync(Project{Dependencies: deps, DevDependencies: map[string]string{"b": "^1"}}) {
		t.Error("added devDependency reported in sync")
	}
	if lf.InSync(Project{Dependencies: deps, PeerDependencies: map[string]string{"c": "^1"}}) {
		t.Error("added peerDependency reported in sync")
	}

	ov := func(raw string) *Overrides {
		t.Helper()
		o, err := ParseOverrides([]byte(raw), deps)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if !lf.InSync(Project{Dependencies: deps, Overrides: ov(`{"b": "^1.5.0"}`)}) {
		t.Error("an override the lock satisfies reported out of sync")
	}
	if lf.InSync(Project{Dependencies: deps, Overrides: ov(`{"b": "2.0.0"}`)}) {
		t.Error("a new override reported in sync")
	}
	if lf.InSync(Project{Dependencies: deps, Overrides: ov(`{"a": {"b": "1.0.0"}}`)}) {
		t.Error("a new nested override reported in sync")
	}
	// The lock of a removed override still holds the overridden version.
	lf.Packages["node_modules/b"].Version = "2.0.0"
	if lf.InSync(Project{Dependencies: deps}) {
		t.Error("a lock built with a removed override reported in sync")
	}
}

func TestResolveOverrides(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"a": "1.0.0", "b": "1.0.0", "c": "2.0.0", "d": "1.0.0"}, map[string]Manifest{
		"a@1.0.0": {Dependencies: map[string]string{"c": "^1.0.0", "d": "^1.0.0"}},
		"b@1.0.0": {Dependencies: map[string]string{"c": "^1.0.0"}},
		"c@1.0.0": {},
		"c@1.5.0": {},
		"c@2.0.0": {},
		"d@1.0.0": {Dependencies: map[string]string{"c": "^1.0.0"}},
	})
	deps := map[string]string{"a": "^1.0.0", "b": "^1.0.0"}
	o, err := ParseOverrides([]byte(`{"c": "1.0.0", "a": {"c": "2.0.0"}}`), deps)
	if err != nil {
		t.Fatal(err)
	}
	lf, err := Resolve(context.Background(), reg, Project{Name: "app", Dependencies: deps, Overrides: o}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Below a, c is 2.0.0, for a itself and, through the inherited rule,
	// for d; a comes first, so that copy is hoisted. Elsewhere the
	// top-level rule gives 1.0.0, which b gets below it.
	want := map[string]string{
		"node_modules/a": "1.0.0", "node_modules/b": "1.0.0", "node_modules/c": "2.0.0",
		"node_modules/b/node_modules/c": "1.0.0", "node_modules/d": "1.0.0",
	}
	if got := versionsOf(lf); !maps.Equal(got, want) {
		t.Errorf("versions = %v, want %v", got, want)
	}
	// The lock keeps the declared ranges.
	if got := lf.Packages["node_modules/a"].Dependencies["c"]; got != "^1.0.0" {
		t.Errorf("a's dependency on c = %q, want the declared ^1.0.0", got)
	}
	if !lf.InSync(Project{Name: "app", Dependencies: deps, Overrides: o}) {
		t.Error("the resolved lock is out of sync with its own overrides")
	}

	if _, err := ParseOverrides([]byte(`{"c@1": "1.0.0"}`), deps); err == nil {
		t.Error("version-specific override accepted")
	}
	if _, err := ParseOverrides([]byte(`{"c": "$c"}`), deps); err == nil {
		t.Error("$c accepted without a project dependency on c")
	}
	bad, _ := ParseOverrides([]byte(`{"a": "2.0.0"}`), deps)
	if _, err := Resolve(context.Background(), reg, Project{Dependencies: deps, Overrides: bad}, ResolveOptions{}); err == nil {
		t.Error("an override that contradicts a direct dependency was accepted")
	}
}

func TestResolveRootPeers(t *testing.T) {
	reg := fakeRegistry(t, map[string]string{"react": "19.0.0", "extra": "1.0.0"}, map[string]Manifest{
		"react@19.0.0": {}, "extra@1.0.0": {},
	})
	lf, err := Resolve(context.Background(), reg, Project{
		Name:                 "lib",
		PeerDependencies:     map[string]string{"react": "^19.0.0", "extra": "^1.0.0"},
		PeerDependenciesMeta: map[string]PeerDepMeta{"extra": {Optional: true}},
	}, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p := lf.Packages["node_modules/react"]; p == nil || !p.Peer {
		t.Errorf("react = %+v, want it installed with peer: true", p)
	}
	if _, ok := lf.Packages["node_modules/extra"]; ok {
		t.Error("an optional peer was installed")
	}
	if lf.Packages[""].PeerDependencies["react"] != "^19.0.0" {
		t.Error("the root entry does not list its peerDependencies")
	}
}

func TestInSyncTagsAndSharedCopies(t *testing.T) {
	// A dist-tag accepts whatever version the lock has, as in npm.
	tagged := &Lockfile{Packages: map[string]*LockPackage{
		"":                {Dependencies: map[string]string{"ts": "next", "x": "*"}},
		"node_modules/ts": {Version: "7.1.0-dev.1"},
		"node_modules/x":  {Version: "2.0.0-beta.1", Dependencies: map[string]string{"y": "latest"}},
		"node_modules/y":  {Version: "1.0.0"},
	}}
	if !tagged.InSync(Project{Dependencies: map[string]string{"ts": "next", "x": "*"}}) {
		t.Error("a lock with dist-tag specs reported out of sync")
	}

	// d is shared by a, whose override gives c 2.0.0, and by b, under no
	// rule; d was resolved under a. The answer must not depend on which
	// dependent the check meets first.
	deps := map[string]string{"a": "^1", "b": "^1"}
	o, err := ParseOverrides([]byte(`{"a": {"c": "2.0.0"}}`), deps)
	if err != nil {
		t.Fatal(err)
	}
	shared := &Lockfile{Packages: map[string]*LockPackage{
		"":               {Dependencies: deps},
		"node_modules/a": {Version: "1.0.0", Dependencies: map[string]string{"d": "^1"}},
		"node_modules/b": {Version: "1.0.0", Dependencies: map[string]string{"d": "^1"}},
		"node_modules/d": {Version: "1.0.0", Dependencies: map[string]string{"c": "^1"}},
		"node_modules/c": {Version: "2.0.0"},
	}}
	for range 20 {
		if !shared.InSync(Project{Dependencies: deps, Overrides: o}) {
			t.Fatal("a copy shared across override scopes reported out of sync")
		}
	}

	// A dependency cycle through an overridden package ends.
	o2, _ := ParseOverrides([]byte(`{"a": {"b": "1.0.0"}}`), deps)
	cycle := &Lockfile{Packages: map[string]*LockPackage{
		"":               {Dependencies: deps},
		"node_modules/a": {Version: "1.0.0", Dependencies: map[string]string{"b": "^1"}},
		"node_modules/b": {Version: "1.0.0", Dependencies: map[string]string{"a": "^1"}},
	}}
	if !cycle.InSync(Project{Dependencies: deps, Overrides: o2}) {
		t.Error("a cyclic tree reported out of sync")
	}
}
