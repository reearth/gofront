package scaffold

import (
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eukarya-inc/gofront/internal/workers"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	// A fresh clone of a new GitHub repository has these; they are kept.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, kept, err := Write(dir, "react", Vars{Name: "my-app"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".gitignore", "index.html", "package.json", "src/main.tsx", "public/favicon.svg"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("%s not written (files: %v)", want, files)
		}
	}
	if len(kept) != 1 || kept[0] != "README.md" {
		t.Errorf("kept = %v, want [README.md]", kept)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(b) != "# repo" {
		t.Error("README.md was overwritten")
	}
	pj, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if !strings.Contains(string(pj), `"name": "my-app"`) {
		t.Errorf("package.json:\n%s", pj)
	}

	// A second run writes nothing and names what is in the way.
	if err := os.WriteFile(filepath.Join(dir, "src", "App.tsx"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Write(dir, "react", Vars{Name: "my-app"}); err == nil || !strings.Contains(err.Error(), "src/App.tsx") {
		t.Errorf("second Write: err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src", "App.tsx")); string(b) != "mine" {
		t.Error("second Write overwrote src/App.tsx")
	}

	if _, _, err := Write(t.TempDir(), "vue", Vars{Name: "x"}); err == nil {
		t.Error("unknown template accepted")
	}
}

func TestWriteFullstack(t *testing.T) {
	dir := t.TempDir()
	files, _, err := Write(dir, "fullstack", Vars{Name: "my-app", Binary: "myapp"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main.go", "api.go", "e2e_test.go", "dist/.gitignore", "Dockerfile", "src/main.tsx", "src/App.test.tsx", "tsconfig.json"} {
		if !slices.Contains(files, want) {
			t.Errorf("%s not written (files: %v)", want, files)
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "{{") && !strings.HasSuffix(f, ".tsx") {
			t.Errorf("%s has a placeholder left", f)
		}
		if strings.HasSuffix(f, ".tmpl") {
			t.Errorf("%s keeps its .tmpl", f)
		}
		if strings.HasSuffix(f, ".go") {
			if formatted, err := format.Source(b); err != nil {
				t.Errorf("%s: %v", f, err)
			} else if string(formatted) != string(b) {
				t.Errorf("%s is not gofmt-ed", f)
			}
		}
	}
	// The fullstack test replaces the react one, which tests another App.
	if b, _ := os.ReadFile(filepath.Join(dir, "src", "App.test.tsx")); !strings.Contains(string(b), "/api/hello") {
		t.Error("src/App.test.tsx is not the fullstack template's")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src", "App.tsx")); !strings.Contains(string(b), "/api/hello") {
		t.Error("App.tsx is the react template's")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(b), "/myapp\n") {
		t.Errorf(".gitignore:\n%s", b)
	}
	if !HasGo("fullstack") || HasGo("react") {
		t.Error("HasGo")
	}
}

func TestWriteWorkers(t *testing.T) {
	dir := t.TempDir()
	files, _, err := Write(dir, "workers", Vars{Name: "My App", Binary: "myapp"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main.go", "main_other.go", "api.go", "api_test.go", "wrangler.jsonc", "src/main.tsx"} {
		if !slices.Contains(files, want) {
			t.Errorf("%s not written (files: %v)", want, files)
		}
	}
	c, err := workers.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "my-app" || len(c.Ignored) > 0 || c.Assets == nil || c.Assets.Directory != "./dist" {
		t.Errorf("wrangler.jsonc = %+v", c)
	}
	if p, all, err := c.Assets.WorkerFirst(); err != nil || all || !slices.Equal(p, []string{"/api/*"}) {
		t.Errorf("run_worker_first = %q, %v, %v", p, all, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "package.json")); !strings.Contains(string(b), `"workerd"`) {
		t.Error("package.json lacks workerd")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".gitignore")); !strings.Contains(string(b), ".dev.vars") {
		t.Errorf(".gitignore:\n%s", b)
	}
}

func TestWriteWails(t *testing.T) {
	dir := t.TempDir()
	files, _, err := Write(dir, "wails", Vars{Name: "my-app", Binary: "myapp", ImportPath: "example.com/myapp"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main.go", "greetservice.go", "wails.yaml", ".gitignore", "frontend/package.json", "frontend/dist/.gitignore", "frontend/src/App.tsx", "frontend/src/App.test.tsx", "tests/e2e_test.go"} {
		if !slices.Contains(files, want) {
			t.Errorf("%s not written (files: %v)", want, files)
		}
	}
	for _, f := range files {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		if strings.Contains(string(b), "{{name}}") || strings.Contains(string(b), "{{binary}}") || strings.Contains(string(b), "{{importpath}}") {
			t.Errorf("%s has a placeholder left", f)
		}
		if strings.HasSuffix(f, ".go") {
			if formatted, err := format.Source(b); err != nil || string(formatted) != string(b) {
				t.Errorf("%s is not gofmt-ed (%v)", f, err)
			}
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "frontend", "src", "App.tsx")); !strings.Contains(string(b), `"../bindings/example.com/myapp"`) {
		t.Errorf("App.tsx:\n%s", b)
	}
	if info := InfoOf("wails"); info.Frontend != "frontend" || len(info.Next) == 0 {
		t.Errorf("InfoOf = %+v", info)
	}
}

func TestPackageName(t *testing.T) {
	for in, want := range map[string]string{
		"my-app":    "my-app",
		"My App":    "my-app",
		".hidden":   "hidden",
		"日本語":       "app",
		"app_v2.0":  "app_v2.0",
		"--weird--": "weird",
	} {
		if got := PackageName(in); got != want {
			t.Errorf("PackageName(%q) = %q, want %q", in, got, want)
		}
	}
}
