package workers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestContentType(t *testing.T) {
	for p, want := range map[string]string{"/a.JS": "application/javascript", "/x.woff2": "font/woff2", "/LICENSE": "application/null"} {
		if got := contentType(p); got != want {
			t.Errorf("contentType(%s) = %s, want %s", p, got, want)
		}
	}
}

func TestAssetHash(t *testing.T) {
	// BLAKE3 of the empty input, from the reference test vectors.
	if got := assetHash(nil, "LICENSE"); got != "af1349b9f5f9a1a6a0404dea36dcc949" {
		t.Errorf("assetHash(empty) = %s", got)
	}
	if assetHash([]byte("a"), "x.js") == assetHash([]byte("a"), "x.css") {
		t.Error("the extension does not count")
	}
}

const acc = "0123456789abcdef0123456789abcdef"

// fakeAPI is enough of Cloudflare's API for Deploy.
type fakeAPI struct {
	mu       sync.Mutex
	calls    []string
	manifest map[string]map[string]any
	uploaded map[string]string // hash -> decoded content
	meta     map[string]any
	modules  map[string]string // part name -> content type
	enabled  []bool            // the workers.dev settings asked for
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	ok := func(result any) {
		json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": result})
	}
	auth := r.Header.Get("Authorization")
	switch {
	case r.URL.Path == "/accounts/"+acc+"/workers/scripts/app/assets-upload-session":
		if auth != "Bearer token" {
			w.WriteHeader(403)
			return
		}
		var body struct {
			Manifest map[string]map[string]any `json:"manifest"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.manifest = body.Manifest
		// Ask for every file but /cached.txt, in two buckets.
		var buckets [][]string
		for p, e := range body.Manifest {
			if p != "/cached.txt" {
				buckets = append(buckets, []string{e["hash"].(string)})
			}
		}
		ok(map[string]any{"jwt": "upload-jwt", "buckets": buckets})
	case r.URL.Path == "/accounts/"+acc+"/workers/assets/upload":
		if auth != "Bearer upload-jwt" || r.URL.Query().Get("base64") != "true" {
			w.WriteHeader(403)
			return
		}
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			dec, _ := base64.StdEncoding.DecodeString(string(b))
			f.uploaded[p.FormName()] = string(dec)
		}
		ok(map[string]any{"jwt": "completion-jwt"})
	case r.Method == http.MethodPut && r.URL.Path == "/accounts/"+acc+"/workers/scripts/app":
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FormName() == "metadata" {
				json.Unmarshal(b, &f.meta)
			} else {
				f.modules[p.FormName()] = p.Header.Get("Content-Type")
			}
		}
		ok(map[string]any{})
	case r.URL.Path == "/accounts/"+acc+"/workers/scripts/app/subdomain":
		var body struct {
			Enabled bool `json:"enabled"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.enabled = append(f.enabled, body.Enabled)
		ok(map[string]any{"enabled": body.Enabled})
	case r.URL.Path == "/accounts/"+acc+"/workers/subdomain":
		ok(map[string]any{"subdomain": "team"})
	default:
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": 10007, "message": "not found"}}})
	}
}

func TestDeploy(t *testing.T) {
	dir := t.TempDir()
	mods := filepath.Join(dir, "mods")
	assets := filepath.Join(dir, "dist")
	for p, s := range map[string]string{
		"mods/worker.mjs":      "export default {}",
		"mods/runtime.mjs":     "export {}",
		"mods/app.wasm":        "\x00asm",
		"dist/index.html":      "<!doctype html>",
		"dist/assets/app-1.js": "console.log(1)",
		"dist/cached.txt":      "old",
		"dist/.gitignore":      "*",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	api := &fakeAPI{uploaded: map[string]string{}, modules: map[string]string{}}
	srv := httptest.NewServer(api)
	defer srv.Close()

	cfg, err := parseConfig([]byte(`{"name": "app", "compatibility_date": "2026-12-01",
		"vars": {"A": "x", "J": {"k": 1}},
		"kv_namespaces": [{"binding": "KV", "id": "kv1"}],
		"assets": {"directory": "./dist", "not_found_handling": "single-page-application", "run_worker_first": ["/api/*"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Deploy(context.Background(), DeployOptions{
		Config: cfg, ModulesDir: mods, AssetsDir: assets,
		AccountID: acc, Token: "token", API: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Assets != 3 || res.Uploaded != 2 || res.URL != "https://app.team.workers.dev" {
		t.Errorf("result = %+v", res)
	}
	if got := slices.Sorted(func(yield func(string) bool) {
		for k := range api.manifest {
			if !yield(k) {
				return
			}
		}
	}); !slices.Equal(got, []string{"/assets/app-1.js", "/cached.txt", "/index.html"}) {
		t.Errorf("manifest paths = %q", got)
	}
	if api.uploaded[assetHash([]byte("console.log(1)"), "app-1.js")] != "console.log(1)" {
		t.Errorf("uploaded = %q", api.uploaded)
	}
	if api.modules["worker.mjs"] != "application/javascript+module" || api.modules["app.wasm"] != "application/wasm" || len(api.modules) != 3 {
		t.Errorf("modules = %q", api.modules)
	}
	meta, _ := json.Marshal(api.meta)
	for _, want := range []string{
		`"main_module":"worker.mjs"`,
		`"jwt":"completion-jwt"`,
		`"not_found_handling":"single-page-application"`,
		`"run_worker_first":["/api/*"]`,
		`{"name":"A","text":"x","type":"plain_text"}`,
		`{"json":{"k":1},"name":"J","type":"json"}`,
		`{"name":"KV","namespace_id":"kv1","type":"kv_namespace"}`,
		`"keep_bindings":["secret_text","secret_key"]`,
	} {
		if !strings.Contains(string(meta), want) {
			t.Errorf("metadata lacks %s: %s", want, meta)
		}
	}

	if !slices.Equal(api.enabled, []bool{true}) {
		t.Errorf("workers.dev = %v", api.enabled)
	}

	// workers_dev: false takes it off workers.dev.
	off := false
	cfg.WorkersDev = &off
	res, err = Deploy(context.Background(), DeployOptions{Config: cfg, ModulesDir: mods, AccountID: " " + acc + "\n", Token: "token", API: srv.URL})
	if err != nil || res.URL != "" || !slices.Equal(api.enabled, []bool{true, false}) {
		t.Errorf("workers_dev false: %+v, %v, %v", res, err, api.enabled)
	}

	// What gofront would lose, or cannot apply, stops it before any call.
	calls := len(api.calls)
	for name, opts := range map[string]DeployOptions{
		"unsupported": {Config: &Config{Name: "app", CompatibilityDate: "2026-12-01", Ignored: []string{"durable_objects"}}},
		"name":        {Config: &Config{Name: "My App", CompatibilityDate: "2026-12-01"}},
		"account":     {Config: &Config{Name: "app", CompatibilityDate: "2026-12-01"}, AccountID: "acc"},
	} {
		if opts.AccountID == "" {
			opts.AccountID = acc
		}
		opts.ModulesDir, opts.Token, opts.API = mods, "token", srv.URL
		if _, err := Deploy(context.Background(), opts); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	os.WriteFile(filepath.Join(assets, "_redirects"), []byte("/a /b"), 0o644)
	if _, err := assetManifest(assets); err == nil || !strings.Contains(err.Error(), "_redirects") {
		t.Errorf("_redirects: %v", err)
	}
	if len(api.calls) != calls {
		t.Errorf("calls made: %q", api.calls[calls:])
	}

	// An API error comes back with its message.
	_, err = Deploy(context.Background(), DeployOptions{Config: &Config{Name: "other", CompatibilityDate: "2026-12-01"}, ModulesDir: mods, AccountID: acc, Token: "token", API: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "not found (code 10007)") {
		t.Errorf("err = %v", err)
	}
}
