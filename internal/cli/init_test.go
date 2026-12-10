package cli

import (
	"os"
	"path/filepath"
	"strings"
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

func TestSplitTestFlags(t *testing.T) {
	abs, _ := filepath.Abs("x")
	for _, c := range []struct {
		args            []string
		dir, page, rest string
	}{
		{nil, ".", ".", ""},
		{[]string{"-C", "proj", "-frontend", "frontend", "-run", "X"}, "proj", filepath.Join("proj", "frontend"), "-run X"},
		{[]string{"-frontend=frontend", "-C=proj", "./..."}, "proj", filepath.Join("proj", "frontend"), "./..."},
		{[]string{"-frontend", abs}, ".", abs, ""},
		{[]string{"-v"}, ".", ".", "-v"},
	} {
		dir, page, rest, err := splitTestFlags(c.args)
		if err != nil || dir != c.dir || page != c.page || strings.Join(rest, " ") != c.rest {
			t.Errorf("splitTestFlags(%q) = %s %s %q %v", c.args, dir, page, rest, err)
		}
	}
	if _, _, _, err := splitTestFlags([]string{"-frontend"}); err == nil {
		t.Error("-frontend without a value accepted")
	}
}
