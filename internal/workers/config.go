// Package workers builds, runs and deploys a Cloudflare Worker written in
// Go with github.com/syumai/workers-go, without Node.js: gofront builds the
// Wasm and its JavaScript glue, runs it in workerd (the npm package's native
// binary) for development, and uploads it through Cloudflare's API.
package workers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Config is the part of wrangler.jsonc (or wrangler.json, wrangler.toml) that gofront
// reads. It keeps Wrangler's names, so that a project can move to Wrangler
// later.
type Config struct {
	Name               string         `json:"name"`
	CompatibilityDate  string         `json:"compatibility_date"`
	CompatibilityFlags []string       `json:"compatibility_flags"`
	Vars               map[string]any `json:"vars"`
	Assets             *Assets        `json:"assets"`
	// WorkersDev publishes the Worker at <name>.<subdomain>.workers.dev; on
	// unless false.
	WorkersDev   *bool         `json:"workers_dev"`
	KVNamespaces []KVNamespace `json:"kv_namespaces"`
	D1Databases  []D1Database  `json:"d1_databases"`
	R2Buckets    []R2Bucket    `json:"r2_buckets"`

	// Path is the file the configuration came from.
	Path string `json:"-"`
	// Ignored lists the keys gofront does not read: top-level ones, and
	// those of a binding or of assets as "r2_buckets[].jurisdiction".
	Ignored []string `json:"-"`
}

// Assets are the static files Cloudflare serves in front of the Worker:
// gofront build's output.
type Assets struct {
	Directory        string `json:"directory"`
	Binding          string `json:"binding"`
	NotFoundHandling string `json:"not_found_handling"`
	HTMLHandling     string `json:"html_handling"`
	// RunWorkerFirst is true, false, or a list of path patterns ("/api/*",
	// "!/api/docs/*") whose requests go to the Worker before the assets.
	RunWorkerFirst json.RawMessage `json:"run_worker_first"`
}

type KVNamespace struct {
	Binding string `json:"binding"`
	ID      string `json:"id"`
}

type D1Database struct {
	Binding      string `json:"binding"`
	DatabaseID   string `json:"database_id"`
	DatabaseName string `json:"database_name"`
}

type R2Bucket struct {
	Binding    string `json:"binding"`
	BucketName string `json:"bucket_name"`
}

// ConfigFiles are the names LoadConfig looks for, in Wrangler's order.
var ConfigFiles = []string{"wrangler.json", "wrangler.jsonc", "wrangler.toml"}

// LoadConfig reads the Worker's configuration in dir.
func LoadConfig(dir string) (*Config, error) {
	for _, name := range ConfigFiles {
		p := filepath.Join(dir, name)
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(name, ".toml") {
			if data, err = tomlToJSON(data); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
		}
		c, err := parseConfig(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		c.Path = p
		return c, nil
	}
	return nil, fmt.Errorf("no wrangler.jsonc, wrangler.json or wrangler.toml in %s: it configures the Worker, as for Wrangler", dir)
}

// tomlToJSON turns wrangler.toml into the JSON form of the configuration,
// which has the same keys. Dates written without quotes become strings.
func tomlToJSON(data []byte) ([]byte, error) {
	var v map[string]any
	if err := toml.Unmarshal(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")), &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// known are the top-level keys gofront reads, and those it has no use for
// but that do no harm ($schema, main).
var known = []string{
	"$schema", "main", "name", "compatibility_date", "compatibility_flags", "vars", "assets",
	"workers_dev", "kv_namespaces", "d1_databases", "r2_buckets",
}

// nested are the keys gofront reads in the objects of a top-level key.
var nested = map[string][]string{
	"assets":        {"directory", "binding", "not_found_handling", "html_handling", "run_worker_first"},
	"kv_namespaces": {"binding", "id"},
	"d1_databases":  {"binding", "database_id", "database_name"},
	"r2_buckets":    {"binding", "bucket_name"},
}

// harmless are the ignored keys that change neither the deployed Worker
// nor its bindings: Wrangler's bundling, its local dev and preview
// resources, and D1's migrations, which deploy does not apply either way.
var harmless = []string{
	"build", "dev", "rules", "no_bundle", "find_additional_modules", "base_dir",
	"preserve_file_names", "minify", "upload_source_maps", "tsconfig",
	"kv_namespaces[].preview_id", "r2_buckets[].preview_bucket_name",
	"d1_databases[].preview_database_id", "d1_databases[].migrations_dir",
	"d1_databases[].migrations_table",
}

// Unsupported lists the ignored keys that a deploy by gofront would lose:
// bindings it does not upload (Durable Objects, services, queues and so on),
// routes, environments and settings. The upload replaces the Worker's
// configuration, so deploy refuses them rather than drop them in
// production.
func (c *Config) Unsupported() []string {
	var out []string
	for _, k := range c.Ignored {
		if !slices.Contains(harmless, k) {
			out = append(out, k)
		}
	}
	return out
}

func parseConfig(data []byte) (*Config, error) {
	// Windows editors may start the file with a byte order mark.
	data, err := stripJSONC(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")))
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, err
	}
	for k, raw := range keys {
		if !slices.Contains(known, k) {
			c.Ignored = append(c.Ignored, k)
			continue
		}
		fields, ok := nested[k]
		if !ok {
			continue
		}
		var objs []map[string]json.RawMessage
		if k == "assets" {
			var o map[string]json.RawMessage
			json.Unmarshal(raw, &o)
			objs = append(objs, o)
		} else {
			json.Unmarshal(raw, &objs)
		}
		for _, o := range objs {
			for f := range o {
				name := k + "[]." + f
				if k == "assets" {
					name = k + "." + f
				}
				if !slices.Contains(fields, f) && !slices.Contains(c.Ignored, name) {
					c.Ignored = append(c.Ignored, name)
				}
			}
		}
	}
	slices.Sort(c.Ignored)
	if c.Name == "" {
		return nil, errors.New(`"name" is required: the Worker's name on Cloudflare`)
	}
	if c.CompatibilityDate == "" {
		return nil, errors.New(`"compatibility_date" is required, such as "2026-12-01"`)
	}
	return &c, nil
}

// WorkerFirst returns the path patterns that go to the Worker before the
// assets, and whether every request does (run_worker_first: true).
func (a *Assets) WorkerFirst() (patterns []string, all bool, err error) {
	if a == nil || len(a.RunWorkerFirst) == 0 {
		return nil, false, nil
	}
	if err := json.Unmarshal(a.RunWorkerFirst, &all); err == nil {
		return nil, all, nil
	}
	if err := json.Unmarshal(a.RunWorkerFirst, &patterns); err != nil {
		return nil, false, errors.New("assets.run_worker_first: want true, false or a list of paths")
	}
	return patterns, false, nil
}

// stripJSONC turns JSON with comments and trailing commas, as Wrangler
// accepts it, into JSON.
func stripJSONC(src []byte) ([]byte, error) {
	var out bytes.Buffer
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '"':
			j := i + 1
			for ; j < len(src) && src[j] != '"'; j++ {
				if src[j] == '\\' {
					j++
				}
			}
			if j >= len(src) {
				return nil, errors.New("unterminated string")
			}
			out.Write(src[i : j+1])
			i = j
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return nil, errors.New("unterminated comment")
			}
			i += end + 3
			out.WriteByte(' ')
		case c == ',':
			// Dropped when only space and comments come before } or ].
			rest, err := stripJSONC(src[i+1:])
			if err != nil {
				return nil, err
			}
			if t := bytes.TrimLeft(rest, " \t\r\n"); len(t) > 0 && (t[0] == '}' || t[0] == ']') {
				out.Write(rest)
				return out.Bytes(), nil
			}
			out.WriteByte(',')
			out.Write(rest)
			return out.Bytes(), nil
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes(), nil
}

// DevVars reads .dev.vars in dir, as Wrangler does (with dotenv): KEY=value
// lines, with # comments and optional quotes around values, in which double
// quotes expand \n and \r only. It returns nil when there
// is no file.
func DevVars(dir string) (map[string]string, error) {
	f, err := os.Open(filepath.Join(dir, ".dev.vars"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf(".dev.vars:%d: want KEY=value", n)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			if v[0] == '"' {
				v = strings.NewReplacer(`\n`, "\n", `\r`, "\r").Replace(v[1 : len(v)-1])
			} else {
				v = v[1 : len(v)-1]
			}
		} else {
			// A # after space starts a comment.
			for i := 1; i < len(v); i++ {
				if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
					v = strings.TrimSpace(v[:i])
					break
				}
			}
		}
		vars[k] = v
	}
	return vars, sc.Err()
}

// DevPaths turns the patterns of assets.run_worker_first into the paths that
// gofront dev sends to the Worker: "/api/*" and "/api" both become "/api",
// which covers /api and what is under it. Dev takes no other globs, no "!"
// exclusions and not "/*". On Cloudflare "/api/*" leaves /api itself to the
// assets; dev's proxies have no such form, and an app has no page there.
func DevPaths(patterns []string) ([]string, error) {
	var paths []string
	for _, p := range patterns {
		path, ok := strings.CutSuffix(p, "/*")
		if !ok {
			path = p
		}
		// "/*" (everything) would also send the page to the Worker, which
		// serves it through the assets binding dev does not have.
		if strings.HasPrefix(p, "!") || strings.Contains(path, "*") || !strings.HasPrefix(path, "/") || path == "/" {
			return nil, fmt.Errorf("assets.run_worker_first: dev takes paths such as \"/api/*\", not %q", p)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// Navigation is what Cloudflare gives a navigation (Sec-Fetch-Mode:
// navigate) that matches no asset: "single-page-application" (index.html)
// or "404-page" (the nearest 404.html), from assets.not_found_handling, or
// "" when it goes to the Worker. Navigations skip the Worker only from
// compatibility_date 2025-04-01 (assets_navigation_prefers_asset_serving);
// before, every request that matches no asset reaches it.
func (c *Config) Navigation() string {
	if c.Assets == nil {
		return ""
	}
	prefers := c.CompatibilityDate >= "2025-04-01"
	if slices.Contains(c.CompatibilityFlags, "assets_navigation_prefers_asset_serving") {
		prefers = true
	}
	if slices.Contains(c.CompatibilityFlags, "assets_navigation_has_no_effect") {
		prefers = false
	}
	switch h := c.Assets.NotFoundHandling; {
	case !prefers:
		return ""
	case h == "single-page-application" || h == "404-page":
		return h
	}
	return ""
}

// HTMLMode is assets.html_handling, "auto-trailing-slash" when unset.
func (a *Assets) HTMLMode() string {
	if a == nil || a.HTMLHandling == "" {
		return "auto-trailing-slash"
	}
	return a.HTMLHandling
}
