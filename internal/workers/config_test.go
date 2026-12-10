package workers

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wrangler.jsonc"), []byte("\uFEFF"+`{
  // The Worker's name.
  "$schema": "node_modules/wrangler/config-schema.json",
  "name": "app", /* inline */
  "compatibility_date": "2026-12-01",
  "vars": { "URL": "https://x//y", "N": 2, },
  "assets": { "directory": "./dist", "run_worker_first": ["/api/*"], },
  "routes": [],
  "kv_namespaces": [{ "binding": "KV", "id": "1", "preview_id": "2" }],
  "r2_buckets": [{ "binding": "R", "bucket_name": "b", "jurisdiction": "eu" }],
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "app" || c.Vars["URL"] != "https://x//y" || c.Vars["N"] != float64(2) || c.Assets.Directory != "./dist" {
		t.Errorf("config = %+v", c)
	}
	if !slices.Equal(c.Ignored, []string{"kv_namespaces[].preview_id", "r2_buckets[].jurisdiction", "routes"}) {
		t.Errorf("ignored = %q", c.Ignored)
	}
	if u := c.Unsupported(); !slices.Equal(u, []string{"r2_buckets[].jurisdiction", "routes"}) {
		t.Errorf("unsupported = %q", u)
	}
	p, all, err := c.Assets.WorkerFirst()
	if err != nil || all || !slices.Equal(p, []string{"/api/*"}) {
		t.Errorf("WorkerFirst = %q, %v, %v", p, all, err)
	}

	for name, src := range map[string]string{
		"no name":  `{"compatibility_date": "2026-12-01"}`,
		"no date":  `{"name": "x"}`,
		"bad json": `{"name": "x",,}`,
	} {
		if _, err := parseConfig([]byte(src)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := LoadConfig(t.TempDir()); err == nil {
		t.Error("no error without a configuration")
	}
}

func TestDevVars(t *testing.T) {
	dir := t.TempDir()
	if v, err := DevVars(dir); v != nil || err != nil {
		t.Errorf("without a file: %v, %v", v, err)
	}
	os.WriteFile(filepath.Join(dir, ".dev.vars"), []byte("\uFEFF# secrets\nA=1\nexport B = two\t# note\nC=\"x\\\\y\\nz\"\nD='#raw'\nE=a#b\n"), 0o644)
	v, err := DevVars(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Inside double quotes only \n and \r expand, as with dotenv.
	want := map[string]string{"A": "1", "B": "two", "C": "x\\\\y\nz", "D": "#raw", "E": "a#b"}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("DevVars = %q, want %q", v, want)
	}
}

func TestWorkerdConfig(t *testing.T) {
	c := &Config{Name: "app", CompatibilityDate: "2026-12-01", CompatibilityFlags: []string{"nodejs_compat"}}
	got, err := WorkerdConfig(c, []string{"worker.mjs", "app.wasm"}, map[string]any{"S": "a\"b\n\x01", "J": map[string]any{"k": 1}}, "127.0.0.1:8787")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`address = "127.0.0.1:8787"`,
		`(name = "worker.mjs", esModule = embed "worker.mjs")`,
		`(name = "app.wasm", wasm = embed "app.wasm")`,
		`(name = "S", text = "a\"b\n\x01")`,
		`(name = "J", json = "{\"k\":1}")`,
		`compatibilityDate = "2026-12-01"`,
		`compatibilityFlags = ["nodejs_compat"]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("config lacks %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `name = "J"`) > strings.Index(got, `name = "S"`) {
		t.Error("bindings are not sorted")
	}
}

func TestDevPaths(t *testing.T) {
	got, err := DevPaths([]string{"/api/*", "/auth"})
	if err != nil || !slices.Equal(got, []string{"/api", "/auth"}) {
		t.Errorf("DevPaths = %q, %v", got, err)
	}
	for _, p := range []string{"!/api/x", "/api/*.json", "api/*", "/a/**", "/*", "/"} {
		if _, err := DevPaths([]string{p}); err == nil {
			t.Errorf("%s: no error", p)
		}
	}
}

func TestNavigation(t *testing.T) {
	for _, c := range []struct {
		date, handling string
		flags          []string
		want           string
	}{
		{"2026-12-01", "single-page-application", nil, "single-page-application"},
		{"2026-12-01", "404-page", nil, "404-page"},
		{"2026-12-01", "none", nil, ""},
		{"2026-12-01", "", nil, ""},
		{"2025-03-31", "single-page-application", nil, ""},
		{"2025-04-01", "single-page-application", nil, "single-page-application"},
		{"2025-03-31", "404-page", nil, ""},
		{"2025-03-31", "single-page-application", []string{"assets_navigation_prefers_asset_serving"}, "single-page-application"},
		{"2026-12-01", "single-page-application", []string{"assets_navigation_has_no_effect"}, ""},
	} {
		cfg := &Config{CompatibilityDate: c.date, CompatibilityFlags: c.flags, Assets: &Assets{NotFoundHandling: c.handling}}
		if got := cfg.Navigation(); got != c.want {
			t.Errorf("%s %s %v: %q, want %q", c.date, c.handling, c.flags, got, c.want)
		}
	}
	if (&Config{}).Navigation() != "" {
		t.Error("no assets")
	}
}

func TestLoadConfigTOML(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "wrangler.toml"), []byte(`name = "app"
compatibility_date = 2026-12-01 # a TOML date, without quotes
compatibility_flags = ["nodejs_compat"]

[vars]
GREETING = "hi"
LIMIT = 3

[assets]
directory = "./dist"
not_found_handling = "single-page-application"
run_worker_first = ["/api/*"]

[[kv_namespaces]]
binding = "KV"
id = "kv1"

[env.staging]
name = "app-staging"
`), 0o644)
	c, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "app" || c.CompatibilityDate != "2026-12-01" || c.Vars["GREETING"] != "hi" || c.Vars["LIMIT"] != float64(3) ||
		c.Assets.NotFoundHandling != "single-page-application" || len(c.KVNamespaces) != 1 || c.KVNamespaces[0].ID != "kv1" {
		t.Errorf("config = %+v", c)
	}
	if !slices.Equal(c.Ignored, []string{"env"}) || filepath.Base(c.Path) != "wrangler.toml" {
		t.Errorf("ignored = %q, path = %s", c.Ignored, c.Path)
	}

	// wrangler.json comes first, as for Wrangler.
	os.WriteFile(filepath.Join(dir, "wrangler.json"), []byte(`{"name": "json", "compatibility_date": "2026-12-01"}`), 0o644)
	if c, err := LoadConfig(dir); err != nil || c.Name != "json" {
		t.Errorf("with wrangler.json: %+v, %v", c, err)
	}

	os.WriteFile(filepath.Join(dir, "wrangler.toml"), []byte("name = "), 0o644)
	os.Remove(filepath.Join(dir, "wrangler.json"))
	if _, err := LoadConfig(dir); err == nil || !strings.Contains(err.Error(), "wrangler.toml") {
		t.Errorf("bad TOML: %v", err)
	}
}
