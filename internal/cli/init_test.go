package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportPath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/repo/v2\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "apps", "desk")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	g := &goEnv{gomod: filepath.Join(root, "go.mod")}
	for _, c := range []struct{ dir, want, binary string }{
		{root, "example.com/repo/v2", "repo"},
		{sub, "example.com/repo/v2/apps/desk", "desk"},
	} {
		got := g.importPath(c.dir, "ignored")
		if got != c.want || binaryName(got) != c.binary {
			t.Errorf("importPath(%s) = %s (binary %s), want %s (%s)", c.dir, got, binaryName(got), c.want, c.binary)
		}
	}
	// macOS gives temporary folders through the /var -> /private/var link.
	if real, err := filepath.EvalSymlinks(sub); err == nil && real != sub {
		if got := g.importPath(real, "ignored"); got != "example.com/repo/v2/apps/desk" {
			t.Errorf("through the symlink: %s", got)
		}
	}
	if got := (&goEnv{}).importPath(sub, "my-app"); got != "my-app" {
		t.Errorf("new module: %s", got)
	}
	if !pseudoVersion.MatchString("v3.1.1-0.20261209001712-1e51823e308e") || pseudoVersion.MatchString("v3.1.0") {
		t.Error("pseudoVersion")
	}
}

func TestFilterFiles(t *testing.T) {
	files := []string{"src/App.test.tsx", "src/lib/sum.test.ts", "src/other.spec.ts"}
	for _, c := range []struct {
		filters []string
		want    int
	}{
		{nil, 3},
		{[]string{"App"}, 1},
		{[]string{"./src/lib/"}, 1},
		{[]string{`src\lib\sum`}, 1},
		{[]string{"App", "spec"}, 2},
		{[]string{"nothing"}, 0},
	} {
		if got := filterFiles(files, c.filters); len(got) != c.want {
			t.Errorf("filterFiles(%q) = %q, want %d files", c.filters, got, c.want)
		}
	}
}
