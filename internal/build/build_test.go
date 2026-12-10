package build

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRewriteHTML(t *testing.T) {
	in := `<html>
  <head>
    <link rel="icon" href="/favicon.svg" />
    <script src="//cdn.example/x.js"></script>
  </head>
  <body>
    <a href="/">home</a>
    <script type="module" src="/src/main.tsx"></script>
  </body>
</html>`
	es, err := findEntries(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].path != "src/main.tsx" {
		t.Fatalf("entries = %+v", es)
	}
	es[0].js, es[0].css = "assets/main-AB.js", "assets/main-CD.css"
	got := rewriteHTML(in, "/repo/", es)
	for _, want := range []string{
		`href="/repo/favicon.svg"`,
		`src="//cdn.example/x.js"`, // protocol-relative stays
		`href="/repo/"`,
		`<script type="module" crossorigin src="/repo/assets/main-AB.js"></script>`,
		// on its own line before </head>, at </head>'s indentation
		"\n  <link rel=\"stylesheet\" crossorigin href=\"/repo/assets/main-CD.css\">\n  </head>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "/repo/repo/") {
		t.Errorf("base applied twice:\n%s", got)
	}
}

func TestFindEntriesVariants(t *testing.T) {
	for _, tag := range []string{
		`<script src="/src/main.tsx" type="module"></script>`,
		`<script type="module" crossorigin src="/src/main.tsx"></script>`,
		`<script type='module' src='./src/main.tsx'></script>`,
		`<script type="module" src="src/main.tsx">
		</script>`,
	} {
		es, err := findEntries("<body>" + tag + "</body>")
		if err != nil {
			t.Errorf("%s: %v", tag, err)
			continue
		}
		if len(es) != 1 || es[0].path != "src/main.tsx" {
			t.Errorf("%s: entries = %+v", tag, es[0])
		}
	}
	if _, err := findEntries(`<script type="module" src="https://cdn.example/x.js"></script>`); err == nil {
		t.Error("a remote script counted as an entry")
	}
}

func TestNormalizeBase(t *testing.T) {
	for in, want := range map[string]string{"": "/", "/": "/", "repo": "/repo/", "/repo": "/repo/", "/a/b/": "/a/b/"} {
		if got := NormalizeBase(in); got != want {
			t.Errorf("NormalizeBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":        `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`,
		"src/main.ts":       "import './style.css';\nif (import.meta.env.DEV) console.log('dev');\ndocument.body.dataset.base = import.meta.env.BASE_URL;\ndocument.body.dataset.commit = import.meta.env.GOFRONT_PUBLIC_COMMIT;\n",
		"src/style.css":     "body { color: red; background: url(/bg.png); }\n",
		"public/robots.txt": "User-agent: *\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Build(Options{Dir: dir, Base: "/repo/", SPAFallback: true, Minify: true,
		Env: []string{"GOFRONT_PUBLIC_COMMIT=abc", "SECRET=nope"}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range res.Files {
		names = append(names, f.Path)
	}
	joined := strings.Join(names, " ")
	for _, re := range []string{`404\.html`, `index\.html`, `robots\.txt`, `assets/main-\w+\.js`, `assets/main-\w+\.css`} {
		if !regexp.MustCompile(re).MatchString(joined) {
			t.Errorf("no output matching %s in %v", re, names)
		}
	}
	var js string
	for _, n := range names {
		if strings.HasSuffix(n, ".js") {
			b, _ := os.ReadFile(filepath.Join(res.OutDir, n))
			js = string(b)
		}
	}
	if !strings.Contains(js, `"/repo/"`) || !strings.Contains(js, `"abc"`) {
		t.Errorf("env not inlined: %s", js)
	}
	if strings.Contains(js, "nope") || strings.Contains(js, `"dev"`) {
		t.Errorf("unexpected content in bundle: %s", js)
	}
	for _, n := range names {
		if strings.HasSuffix(n, ".css") {
			css, _ := os.ReadFile(filepath.Join(res.OutDir, n))
			if !strings.Contains(string(css), "/repo/bg.png") {
				t.Errorf("public url() not moved under base: %s", css)
			}
		}
	}
}

func TestCheckOutDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{dir, filepath.Dir(dir), filepath.Join(dir, "src"), filepath.Join(dir, "..", "x"),
		filepath.Join(dir, ".git"), filepath.Join(dir, "src", "components"), filepath.Join(dir, "index.html"),
		filepath.Join(dir, "notes.txt")} {
		if err := checkOutDir(dir, bad); err == nil {
			t.Errorf("checkOutDir(%s) accepted", bad)
		}
	}
	if err := checkOutDir(dir, filepath.Join(dir, "dist")); err != nil {
		t.Error(err)
	}
}

// TestBuildPackageResolution checks that packages resolve for the browser:
// the "browser" and "import" conditions of "exports", and the "browser"
// field of packages without "exports".
func TestBuildPackageResolution(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"index.html":  `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`,
		"src/main.ts": "import { where } from 'cond';\nimport { old } from 'legacy';\nimport { sub } from 'cond/sub';\nconsole.log(where, old, sub);\n",
		"node_modules/cond/package.json": `{"name":"cond","exports":{
			".":{"node":"./node.js","browser":{"import":"./browser.mjs","require":"./browser.cjs"},"default":"./default.js"},
			"./sub":{"import":"./sub.mjs","require":"./sub.cjs"}}}`,
		"node_modules/cond/node.js":        "export const where = 'NODE';",
		"node_modules/cond/browser.mjs":    "export const where = 'BROWSER_ESM';",
		"node_modules/cond/browser.cjs":    "exports.where = 'BROWSER_CJS';",
		"node_modules/cond/default.js":     "export const where = 'DEFAULT';",
		"node_modules/cond/sub.mjs":        "export const sub = 'SUB_ESM';",
		"node_modules/cond/sub.cjs":        "exports.sub = 'SUB_CJS';",
		"node_modules/legacy/package.json": `{"name":"legacy","main":"./server.js","browser":{"./server.js":"./client.js","fs":false}}`,
		"node_modules/legacy/server.js":    "const fs = require('fs'); exports.old = 'SERVER';",
		"node_modules/legacy/client.js":    "const fs = require('fs'); exports.old = 'CLIENT';",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Build(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	var js string
	for _, f := range res.Files {
		if strings.HasSuffix(f.Path, ".js") {
			b, _ := os.ReadFile(filepath.Join(res.OutDir, f.Path))
			js = string(b)
		}
	}
	for _, want := range []string{"BROWSER_ESM", "SUB_ESM", "CLIENT"} {
		if !strings.Contains(js, want) {
			t.Errorf("bundle lacks %s", want)
		}
	}
	for _, unwanted := range []string{"NODE", "BROWSER_CJS", "DEFAULT", "SUB_CJS", "SERVER"} {
		if strings.Contains(js, unwanted) {
			t.Errorf("bundle has %s", unwanted)
		}
	}
}

func TestBuildTargetWeb(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":  `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`,
		"src/main.ts": "console.log(1);\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(Options{Dir: dir, Target: TargetWeb}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "dist", ".gitignore"))
	if err != nil || !strings.Contains(string(b), "!.gitignore") {
		t.Errorf("dist/.gitignore = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "404.html")); err == nil {
		t.Error("a web build wrote 404.html")
	}
	if _, err := Build(Options{Dir: dir, Target: TargetWeb, SPAFallback: true}); err == nil {
		t.Error("--spa-fallback with --target web was accepted")
	}
	if _, err := Build(Options{Dir: dir, Target: "desktop"}); err == nil {
		t.Error("an unknown target was accepted")
	}
	// A static build, or a failed one, keeps the committed .gitignore.
	if _, err := Build(Options{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src/main.ts"), []byte("syntax error("), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(Options{Dir: dir, Target: TargetWeb}); err == nil {
		t.Error("a broken build succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", ".gitignore")); err != nil {
		t.Errorf("dist/.gitignore is gone: %v", err)
	}
}
