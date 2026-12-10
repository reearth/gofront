package tools

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eukarya-inc/gofront/internal/npm"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

var linuxGlibc = npm.Platform{OS: "linux", Arch: "x64", Libc: "glibc"}

func biomeProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"devDependencies":{"@biomejs/biome":"^2.0.0"}}`)
	nm := filepath.Join(dir, "node_modules", "@biomejs")
	writeFile(t, filepath.Join(nm, "biome", "package.json"), `{"version":"2.6.10","optionalDependencies":{
		"@biomejs/cli-linux-x64":"2.6.10","@biomejs/cli-linux-x64-musl":"2.6.10","@biomejs/cli-darwin-arm64":"2.6.10"}}`)
	writeFile(t, filepath.Join(nm, "cli-linux-x64-musl", "package.json"), `{"os":["linux"],"cpu":["x64"],"libc":["musl"]}`)
	writeFile(t, filepath.Join(nm, "cli-linux-x64-musl", "biome"), "")
	writeFile(t, filepath.Join(nm, "cli-linux-x64", "package.json"), `{"os":["linux"],"cpu":["x64"],"libc":["glibc"]}`)
	writeFile(t, filepath.Join(nm, "cli-linux-x64", "biome"), "")
	return dir
}

func TestFindPicksHostPackage(t *testing.T) {
	dir := biomeProject(t)
	got, err := Find(dir, Biome, linuxGlibc)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "node_modules", "@biomejs", "cli-linux-x64", "biome")
	if got != want {
		t.Errorf("Find = %s, want %s", got, want)
	}

	musl := linuxGlibc
	musl.Libc = "musl"
	if got, err := Find(dir, Biome, musl); err != nil || !strings.Contains(got, "cli-linux-x64-musl") {
		t.Errorf("Find(musl) = %s, %v", got, err)
	}

	if _, err := Find(dir, Biome, npm.Platform{OS: "darwin", Arch: "arm64"}); err == nil ||
		!strings.Contains(err.Error(), "gofront install") {
		t.Errorf("Find(darwin) error = %v, want a hint to install", err)
	}
}

func TestFindMissing(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"devDependencies":{"typescript":"^7.0.0"}}`)
	if _, err := Find(dir, Biome, linuxGlibc); !errors.Is(err, ErrNotAdded) {
		t.Errorf("biome not in package.json: err = %v", err)
	}
	if _, err := Find(dir, TypeScript, linuxGlibc); err == nil || !strings.Contains(err.Error(), "gofront install") {
		t.Errorf("typescript not installed: err = %v", err)
	}

	writeFile(t, filepath.Join(dir, "node_modules", "typescript", "package.json"), `{"version":"5.9.3"}`)
	if _, err := Find(dir, TypeScript, linuxGlibc); err == nil || !strings.Contains(err.Error(), "typescript 7 or later") {
		t.Errorf("typescript 5: err = %v", err)
	}
}

func TestFindLookupOrder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"dependencies":{"typescript":"^7.0.0"}}`)
	ts := filepath.Join(dir, "node_modules", "typescript")
	writeFile(t, filepath.Join(ts, "package.json"), `{"version":"7.0.2","optionalDependencies":{
		"@typescript/typescript-linux-x64":"7.0.2","@typescript/typescript-win32-x64":"7.0.2"}}`)
	// A nested copy wins over a hoisted one, as in Node's lookup.
	nested := filepath.Join(ts, "node_modules", "@typescript", "typescript-linux-x64")
	writeFile(t, filepath.Join(nested, "package.json"), `{"os":["linux"],"cpu":["x64"]}`)
	writeFile(t, filepath.Join(nested, "lib", "tsc"), "")
	hoisted := filepath.Join(dir, "node_modules", "@typescript", "typescript-linux-x64")
	writeFile(t, filepath.Join(hoisted, "package.json"), `{"os":["linux"],"cpu":["x64"]}`)
	writeFile(t, filepath.Join(hoisted, "lib", "tsc"), "")
	win := filepath.Join(dir, "node_modules", "@typescript", "typescript-win32-x64")
	writeFile(t, filepath.Join(win, "package.json"), `{"os":["win32"],"cpu":["x64"]}`)

	if got, err := Find(dir, TypeScript, linuxGlibc); err != nil || got != filepath.Join(nested, "lib", "tsc") {
		t.Errorf("Find(linux) = %s, %v; want the nested copy", got, err)
	}
	windows := npm.Platform{OS: "win32", Arch: "x64"}
	if _, err := Find(dir, TypeScript, windows); err == nil || !strings.Contains(err.Error(), "without its binary") {
		t.Errorf("Find(win32) without tsc.exe: err = %v", err)
	}
	writeFile(t, filepath.Join(win, "lib", "tsc.exe"), "")
	if got, err := Find(dir, TypeScript, windows); err != nil || got != filepath.Join(win, "lib", "tsc.exe") {
		t.Errorf("Find(win32) = %s, %v", got, err)
	}
}

func TestFindPrefersDeclaredLibc(t *testing.T) {
	dir := biomeProject(t)
	// A glibc build that does not declare libc also matches a musl host.
	writeFile(t, filepath.Join(dir, "node_modules", "@biomejs", "cli-linux-x64", "package.json"), `{"os":["linux"],"cpu":["x64"]}`)
	musl := npm.Platform{OS: "linux", Arch: "x64", Libc: "musl"}
	if got, err := Find(dir, Biome, musl); err != nil || !strings.Contains(got, "cli-linux-x64-musl") {
		t.Errorf("Find(musl) = %s, %v", got, err)
	}
}

func TestRunExitCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "tool")
	writeFile(t, script, "#!/bin/sh\npwd\n[ \"$1\" = kill ] && kill -TERM $$\nexit \"$1\"\n")
	var out strings.Builder
	if err := Run(dir, script, []string{"0"}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.EvalSymlinks(strings.TrimSpace(out.String())); got != mustEval(t, dir) {
		t.Errorf("tool ran in %s, want %s", got, dir)
	}
	var ee *ExitError
	if err := Run(dir, script, []string{"3"}, nil, io.Discard, io.Discard); !errors.As(err, &ee) || ee.Code != 3 {
		t.Errorf("exit 3: err = %v", err)
	}
	if err := Run(dir, script, []string{"kill"}, nil, io.Discard, io.Discard); !errors.As(err, &ee) || ee.Code != 128+15 {
		t.Errorf("killed by SIGTERM: err = %v", err)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
