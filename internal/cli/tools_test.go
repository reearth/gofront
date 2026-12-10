package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eukarya-inc/gofront/internal/npm"
)

// TestToolCommandWithRelativeDir runs a fake Biome through gofront with a
// relative -C and checks the arguments, working directory and exit code.
func TestToolCommandWithRelativeDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	root := t.TempDir()
	app := filepath.Join(root, "app")
	host := npm.HostPlatform()
	pkg := "cli-host"
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(app, "package.json"), `{"devDependencies":{"@biomejs/biome":"^2.0.0"}}`)
	write(filepath.Join(app, "node_modules", "@biomejs", "biome", "package.json"),
		`{"version":"2.6.10","optionalDependencies":{"@biomejs/`+pkg+`":"2.6.10"}}`)
	libc := ""
	if host.Libc != "" {
		libc = `,"libc":["` + host.Libc + `"]`
	}
	write(filepath.Join(app, "node_modules", "@biomejs", pkg, "package.json"),
		`{"os":["`+host.OS+`"],"cpu":["`+host.Arch+`"]`+libc+`}`)
	write(filepath.Join(app, "node_modules", "@biomejs", pkg, "biome"),
		"#!/bin/sh\nbasename \"$PWD\"\necho \"$@\"\nexit 4\n")
	t.Chdir(root)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"lint", "-C", "app", "src"}, &stdout, &stderr)
	if code != 4 {
		t.Errorf("exit code = %d, want 4 (stderr: %s)", code, stderr.String())
	}
	if got, want := stdout.String(), "app\ncheck src\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if strings.Contains(stderr.String(), "gofront") {
		t.Errorf("gofront added its own error for a tool failure: %s", stderr.String())
	}
}
