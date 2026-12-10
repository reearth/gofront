package workers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"lukechampine.com/blake3"
)

// API is Cloudflare's API, which Deploy talks to.
const API = "https://api.cloudflare.com/client/v4"

// DeployOptions says what Deploy uploads and where.
type DeployOptions struct {
	Config     *Config
	ModulesDir string // the built Worker (Build)
	AssetsDir  string // the static assets; "" for none
	AccountID  string
	Token      string // an API token that may edit Workers
	API        string // API when empty; a test server in tests
	Client     *http.Client
	Logf       func(format string, args ...any)
}

// Deployed is what Deploy made.
type Deployed struct {
	Assets, Uploaded int    // the static files, and those sent (the rest were there)
	URL              string // the workers.dev address; "" when not published there
}

var (
	scriptName = regexp.MustCompile(`^[a-z0-9_-]{1,63}$`)
	accountID  = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Deploy uploads the static assets and the Worker, and publishes the Worker
// at workers.dev, or takes it off there when the configuration says
// workers_dev: false, as wrangler deploy does.
func Deploy(ctx context.Context, opts DeployOptions) (*Deployed, error) {
	c := &client{api: opts.API, token: opts.Token, http: opts.Client}
	if c.api == "" {
		c.api = API
	}
	if c.http == nil {
		c.http = http.DefaultClient
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	cfg := opts.Config
	if !scriptName.MatchString(cfg.Name) {
		return nil, fmt.Errorf("name %q: a Worker's name is up to 63 lowercase letters, digits, - and _", cfg.Name)
	}
	if u := cfg.Unsupported(); len(u) > 0 {
		return nil, fmt.Errorf("%s has %s, which gofront does not deploy: the upload would drop them from the Worker on Cloudflare; deploy it with Wrangler, or remove them", filepath.Base(cfg.Path), strings.Join(u, ", "))
	}
	id := strings.TrimSpace(opts.AccountID)
	if !accountID.MatchString(id) {
		return nil, fmt.Errorf("account ID %q: want the 32 hex digits of the dashboard's Account ID", opts.AccountID)
	}
	account := "/accounts/" + id
	script := account + "/workers/scripts/" + cfg.Name
	res := &Deployed{}
	publish := cfg.WorkersDev == nil || *cfg.WorkersDev

	// The workers.dev subdomain first: without one the Worker would be
	// uploaded and then not reachable.
	var sub struct {
		Subdomain string `json:"subdomain"`
	}
	if publish {
		if err := c.do(ctx, http.MethodGet, account+"/workers/subdomain", "", nil, "", &sub); err != nil {
			return nil, fmt.Errorf("find the account's workers.dev subdomain (register one in the dashboard, under Workers & Pages, or set workers_dev: false): %w", err)
		}
		if sub.Subdomain == "" {
			return nil, errors.New("the account has no workers.dev subdomain: register one in the dashboard, under Workers & Pages, or set workers_dev: false")
		}
	}

	var assetsJWT string
	if opts.AssetsDir != "" {
		files, err := assetManifest(opts.AssetsDir)
		if err != nil {
			return nil, err
		}
		res.Assets = len(files)
		if assetsJWT, res.Uploaded, err = c.uploadAssets(ctx, account, script, opts.AssetsDir, files); err != nil {
			return nil, fmt.Errorf("upload the assets: %w", err)
		}
		logf("assets: %d files, %d uploaded", res.Assets, res.Uploaded)
	}

	body, contentType, err := scriptUpload(cfg, opts.ModulesDir, assetsJWT)
	if err != nil {
		return nil, err
	}
	if err := c.do(ctx, http.MethodPut, script, contentType, body, "", nil); err != nil {
		return nil, fmt.Errorf("upload the Worker: %w", err)
	}

	// false takes the Worker off workers.dev if an earlier deploy put it
	// there.
	enable, _ := json.Marshal(map[string]bool{"enabled": publish})
	if err := c.do(ctx, http.MethodPost, script+"/subdomain", "application/json", enable, "", nil); err != nil {
		return nil, fmt.Errorf("set the workers.dev address: %w", err)
	}
	if publish {
		res.URL = "https://" + cfg.Name + "." + sub.Subdomain + ".workers.dev"
	}
	return res, nil
}

type assetFile struct {
	path string // URL path, from /
	hash string
	size int64
}

// MaxAssetSize is the largest static file Cloudflare takes.
const MaxAssetSize = 25 << 20

// assetManifest lists the files of dir with their hashes, which Cloudflare
// compares with what it has: the first 32 hex digits of the BLAKE3 hash of
// the file's base64 and its extension, as Wrangler computes them.
func assetManifest(dir string) ([]assetFile, error) {
	var files []assetFile
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		switch filepath.ToSlash(rel) {
		case "_headers", "_redirects", ".assetsignore":
			// Wrangler reads these instead of serving them.
			return fmt.Errorf("%s: gofront does not apply %s yet; without it the file would be served as it is", p, rel)
		case ".gitignore", ".DS_Store":
			// gofront build keeps a .gitignore in dist/ (--target web).
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if len(data) > MaxAssetSize {
			return fmt.Errorf("%s is %d bytes; Cloudflare takes static files up to 25 MiB", p, len(data))
		}
		files = append(files, assetFile{
			path: "/" + filepath.ToSlash(rel),
			hash: assetHash(data, p),
			size: int64(len(data)),
		})
		return nil
	})
	return files, err
}

func assetHash(data []byte, name string) string {
	h := blake3.New(32, nil)
	io.WriteString(h, base64.StdEncoding.EncodeToString(data))
	io.WriteString(h, strings.TrimPrefix(path.Ext(filepath.ToSlash(name)), "."))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// uploadAssets sends Cloudflare the manifest, then the files it lacks, in
// the buckets it asks for, and returns the token that attaches them to the
// Worker.
func (c *client) uploadAssets(ctx context.Context, account, script, dir string, files []assetFile) (jwt string, uploaded int, err error) {
	manifest := map[string]map[string]any{}
	byHash := map[string]assetFile{}
	for _, f := range files {
		manifest[f.path] = map[string]any{"hash": f.hash, "size": f.size}
		byHash[f.hash] = f
	}
	body, err := json.Marshal(map[string]any{"manifest": manifest})
	if err != nil {
		return "", 0, err
	}
	var session struct {
		JWT     string     `json:"jwt"`
		Buckets [][]string `json:"buckets"`
	}
	if err := c.do(ctx, http.MethodPost, script+"/assets-upload-session", "application/json", body, "", &session); err != nil {
		return "", 0, err
	}
	jwt = session.JWT
	for _, bucket := range session.Buckets {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		for _, h := range bucket {
			f, ok := byHash[h]
			if !ok {
				return "", 0, fmt.Errorf("Cloudflare asked for %s, which is not in the manifest", h)
			}
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(f.path, "/"))))
			if err != nil {
				return "", 0, err
			}
			ct := contentType(f.path)
			hdr := textproto.MIMEHeader{}
			hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, h, h))
			hdr.Set("Content-Type", ct)
			pw, err := w.CreatePart(hdr)
			if err != nil {
				return "", 0, err
			}
			io.WriteString(pw, base64.StdEncoding.EncodeToString(data))
			uploaded++
		}
		if err := w.Close(); err != nil {
			return "", 0, err
		}
		// The upload session's token authorizes these; the last answer
		// carries the token that completes the upload.
		var done struct {
			JWT string `json:"jwt"`
		}
		if err := c.do(ctx, http.MethodPost, account+"/workers/assets/upload?base64=true", w.FormDataContentType(), buf.Bytes(), session.JWT, &done); err != nil {
			return "", 0, err
		}
		if done.JWT != "" {
			jwt = done.JWT
		}
	}
	return jwt, uploaded, nil
}

// contentTypes are the types of the web's usual files, fixed so that a
// deploy does not depend on the host's MIME database (which mime uses).
var contentTypes = map[string]string{
	".html": "text/html", ".htm": "text/html", ".css": "text/css",
	".js": "application/javascript", ".mjs": "application/javascript",
	".json": "application/json", ".map": "application/json",
	".webmanifest": "application/manifest+json", ".txt": "text/plain",
	".xml": "application/xml", ".csv": "text/csv", ".md": "text/markdown",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg",
	".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/vnd.microsoft.icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".wasm": "application/wasm", ".pdf": "application/pdf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg",
	".wav": "audio/wav", ".ogg": "audio/ogg", ".zip": "application/zip",
}

// contentType is the type Cloudflare serves the file at urlPath with:
// application/null serves it without one, as Wrangler does for unknown
// extensions.
func contentType(urlPath string) string {
	ext := strings.ToLower(path.Ext(urlPath))
	if ct, ok := contentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/null"
}

// scriptUpload is the multipart body that uploads the Worker: its metadata
// (the JSON form of wrangler.jsonc) and its modules.
func scriptUpload(c *Config, modulesDir, assetsJWT string) ([]byte, string, error) {
	bindings, err := deployBindings(c)
	if err != nil {
		return nil, "", err
	}
	meta := map[string]any{
		"main_module":        MainModule,
		"compatibility_date": c.CompatibilityDate,
		"bindings":           bindings,
		// Secrets set with the dashboard (or wrangler secret put) stay.
		"keep_bindings": []string{"secret_text", "secret_key"},
	}
	if len(c.CompatibilityFlags) > 0 {
		meta["compatibility_flags"] = c.CompatibilityFlags
	}
	if assetsJWT != "" {
		assets := map[string]any{"jwt": assetsJWT}
		if a := c.Assets; a != nil {
			conf := map[string]any{}
			if a.HTMLHandling != "" {
				conf["html_handling"] = a.HTMLHandling
			}
			if a.NotFoundHandling != "" {
				conf["not_found_handling"] = a.NotFoundHandling
			}
			if len(a.RunWorkerFirst) > 0 {
				conf["run_worker_first"] = a.RunWorkerFirst
			}
			if len(conf) > 0 {
				assets["config"] = conf
			}
		}
		meta["assets"] = assets
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, "", err
	}
	mods, err := Modules(modulesDir)
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="metadata"`)
	hdr.Set("Content-Type", "application/json")
	pw, err := w.CreatePart(hdr)
	if err != nil {
		return nil, "", err
	}
	pw.Write(metaJSON)
	for _, m := range mods {
		data, err := os.ReadFile(filepath.Join(modulesDir, m))
		if err != nil {
			return nil, "", err
		}
		ct := "application/javascript+module"
		if strings.HasSuffix(m, ".wasm") {
			ct = "application/wasm"
		}
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, m, m))
		hdr.Set("Content-Type", ct)
		pw, err := w.CreatePart(hdr)
		if err != nil {
			return nil, "", err
		}
		pw.Write(data)
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// deployBindings turns the configuration's bindings into the API's form.
func deployBindings(c *Config) ([]map[string]any, error) {
	var out []map[string]any
	keys := make([]string, 0, len(c.Vars))
	for k := range c.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if s, ok := c.Vars[k].(string); ok {
			out = append(out, map[string]any{"type": "plain_text", "name": k, "text": s})
		} else {
			out = append(out, map[string]any{"type": "json", "name": k, "json": c.Vars[k]})
		}
	}
	for _, kv := range c.KVNamespaces {
		if kv.Binding == "" || kv.ID == "" {
			return nil, errors.New("kv_namespaces: each needs binding and id")
		}
		out = append(out, map[string]any{"type": "kv_namespace", "name": kv.Binding, "namespace_id": kv.ID})
	}
	for _, d := range c.D1Databases {
		if d.Binding == "" || d.DatabaseID == "" {
			return nil, errors.New("d1_databases: each needs binding and database_id")
		}
		out = append(out, map[string]any{"type": "d1", "name": d.Binding, "id": d.DatabaseID})
	}
	for _, r := range c.R2Buckets {
		if r.Binding == "" || r.BucketName == "" {
			return nil, errors.New("r2_buckets: each needs binding and bucket_name")
		}
		out = append(out, map[string]any{"type": "r2_bucket", "name": r.Binding, "bucket_name": r.BucketName})
	}
	if c.Assets != nil && c.Assets.Binding != "" {
		out = append(out, map[string]any{"type": "assets", "name": c.Assets.Binding})
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out, nil
}

type client struct {
	api, token string
	http       *http.Client
}

// do calls the API at path and decodes the result of its answer into
// result; bearer, when set, authorizes the call instead of the token.
func (c *client) do(ctx context.Context, method, path, contentType string, body []byte, bearer string, result any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.api+path, r)
	if err != nil {
		return err
	}
	if bearer == "" {
		bearer = c.token
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var env struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	if !env.Success || resp.StatusCode >= 300 {
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
		}
		if len(msgs) == 0 {
			msgs = append(msgs, resp.Status)
		}
		return errors.New(strings.Join(msgs, "; "))
	}
	if result != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		return json.Unmarshal(env.Result, result)
	}
	return nil
}
