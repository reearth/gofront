package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	// A fresh clone of a new GitHub repository has these; they are kept.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, kept, err := Write(dir, "react", "my-app")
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
	if _, _, err := Write(dir, "react", "my-app"); err == nil || !strings.Contains(err.Error(), "src/App.tsx") {
		t.Errorf("second Write: err = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src", "App.tsx")); string(b) != "mine" {
		t.Error("second Write overwrote src/App.tsx")
	}

	if _, _, err := Write(t.TempDir(), "vue", "x"); err == nil {
		t.Error("unknown template accepted")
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
