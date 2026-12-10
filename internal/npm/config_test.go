package npm

import (
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.npmrc")
	if err := os.WriteFile(user, []byte(`
registry=https://mirror.example/npm/
@corp:registry=https://npm.corp.example/
//npm.corp.example/:_authToken=${CORP_TOKEN}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(dir, "app")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".npmrc"), []byte(`
; the project file wins over the user's
@corp:registry = "https://npm.corp.example/team/"
//npm.corp.example/team/:_auth=`+basicAuth("u", "p")+`
`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"NPM_CONFIG_USERCONFIG": user, "CORP_TOKEN": "secret"}
	{
		c := &Config{auth: map[string]string{}}
		c.parse([]byte("//a.example/:_authToken=${UNSET}\n//b.example/:_authToken=${UNSET?}\n"), func(string) string { return "" })
		if got := c.Auth("https://a.example/x"); got != "Bearer ${UNSET}" {
			t.Errorf("unset ${UNSET} = %q, want it kept as written", got)
		}
		if got := c.Auth("https://b.example/x"); got != "Bearer " {
			t.Errorf("unset ${UNSET?} = %q, want empty", got)
		}
	}
	cfg, err := LoadConfig(project, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Registry != "https://mirror.example/npm" {
		t.Errorf("Registry = %q", cfg.Registry)
	}
	if got := cfg.RegistryFor("@corp/ui"); got != "https://npm.corp.example/team" {
		t.Errorf("RegistryFor(@corp/ui) = %q", got)
	}
	if got := cfg.RegistryFor("react"); got != "https://mirror.example/npm" {
		t.Errorf("RegistryFor(react) = %q", got)
	}
	for url, want := range map[string]string{
		"https://npm.corp.example/team/@corp%2fui":            "Basic " + basicAuth("u", "p"), // the longer key
		"https://npm.corp.example/other/-/x.tgz":              "Bearer secret",
		"https://registry.npmjs.org/react":                    "",
		"https://npm.corp.example.evil.test/team/-/x.tgz":     "",
		"https://mirror.example/npm/react/-/react-19.0.0.tgz": "",
	} {
		if got := cfg.Auth(url); got != want {
			t.Errorf("Auth(%s) = %q, want %q", url, got, want)
		}
	}

	env["NPM_CONFIG_REGISTRY"] = "https://env.example/"
	cfg, _ = LoadConfig(project, func(k string) string { return env[k] })
	if cfg.Registry != "https://env.example" {
		t.Errorf("NPM_CONFIG_REGISTRY did not win: %q", cfg.Registry)
	}
}

func TestWithRegistry(t *testing.T) {
	lf := &Lockfile{Packages: map[string]*LockPackage{
		"":                     {},
		"node_modules/react":   {Resolved: DefaultRegistry + "/react/-/react-19.0.0.tgz"},
		"node_modules/@corp/x": {Resolved: "https://npm.corp.example/@corp/x/-/x-1.0.0.tgz"},
	}}
	cfg := &Config{Registry: "https://mirror.example/npm", Scopes: map[string]string{}}
	got := withRegistry(lf, cfg)
	if r := got.Packages["node_modules/react"].Resolved; r != "https://mirror.example/npm/react/-/react-19.0.0.tgz" {
		t.Errorf("react resolved = %s", r)
	}
	if r := got.Packages["node_modules/@corp/x"].Resolved; r != "https://npm.corp.example/@corp/x/-/x-1.0.0.tgz" {
		t.Errorf("a private URL was moved: %s", r)
	}
	if lf.Packages["node_modules/react"].Resolved == got.Packages["node_modules/react"].Resolved {
		t.Error("withRegistry changed the original lock")
	}
}

func TestPrefetchAuthenticated(t *testing.T) {
	tarball := []byte("private tarball")
	sum := sha512.Sum512(tarball)
	integrity := "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
	var sawAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = append(sawAuth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(tarball)
	}))
	defer srv.Close()

	cfg := &Config{Registry: DefaultRegistry, auth: map[string]string{nerfDart(srv.URL): "Bearer tok"}}
	lf := &Lockfile{Packages: map[string]*LockPackage{
		"":                     {},
		"node_modules/private": {Version: "1.0.0", Resolved: srv.URL + "/private/-/private-1.0.0.tgz", Integrity: integrity},
		"node_modules/public":  {Version: "1.0.0", Resolved: DefaultRegistry + "/public/-/public-1.0.0.tgz", Integrity: integrity},
	}}
	cache := t.TempDir()
	if err := prefetchAuthenticated(t.TempDir(), lf, cfg, cache); err != nil {
		t.Fatal(err)
	}
	path, _, _, _ := cachePath(cache, integrity)
	if b, err := os.ReadFile(path); err != nil || string(b) != string(tarball) {
		t.Errorf("cache file = %q, %v", b, err)
	}
	if !slices.Equal(sawAuth, []string{"Bearer tok"}) {
		t.Errorf("requests = %q, want one authenticated download (the public package is npmgo's)", sawAuth)
	}

	// A tampered tarball is not cached.
	tarball = []byte("tampered")
	lf.Packages["node_modules/private"].Integrity = "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))
	if err := prefetchAuthenticated(t.TempDir(), lf, cfg, cache); err == nil {
		t.Error("an integrity mismatch was accepted")
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"node_modules/keep/package.json",
		"node_modules/gone/package.json",
		"node_modules/@scope/keep/package.json",
		"node_modules/@scope/gone/package.json",
		"node_modules/@empty/gone/package.json",
		"node_modules/keep/node_modules/nested-gone/package.json",
		"node_modules/.cache/x",
		"node_modules/@types/gofront__test/index.d.ts",
		"node_modules/bundler/node_modules/inside/package.json",
		"packages/mine/package.json",
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A package with bundled dependencies, which the lock need not list, and
	// a scope folder linked to the user's own packages.
	if err := os.WriteFile(filepath.Join(dir, "node_modules/bundler/package.json"), []byte(`{"bundleDependencies":["inside"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../packages", filepath.Join(dir, "node_modules/@linked")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"keep": "../keep/package.json", "gone": "../gone/package.json"} {
		if err := os.Symlink(target, filepath.Join(bin, link)); err != nil {
			t.Fatal(err)
		}
	}
	lf := &Lockfile{Packages: map[string]*LockPackage{
		"": {}, "node_modules/keep": {}, "node_modules/@scope/keep": {}, "node_modules/bundler": {},
	}}
	removed, err := prune(dir, lf)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	want := []string{"node_modules/@empty/gone", "node_modules/@scope/gone", "node_modules/gone", "node_modules/keep/node_modules/nested-gone"}
	if !slices.Equal(removed, want) {
		t.Errorf("removed = %v, want %v", removed, want)
	}
	for _, p := range []string{"node_modules/keep", "node_modules/@scope/keep", "node_modules/.cache/x", "node_modules/.bin/keep",
		"node_modules/bundler/node_modules/inside", "packages/mine/package.json", "node_modules/@linked",
		"node_modules/@types/gofront__test/index.d.ts"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Errorf("%s was removed", p)
		}
	}
	for _, p := range []string{"node_modules/@empty", "node_modules/.bin/gone"} {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
}
