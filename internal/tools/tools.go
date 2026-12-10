// Package tools finds and runs the native binaries that npm packages such as
// typescript and @biomejs/biome ship in platform-specific optional packages.
// The packages' own bin scripts need Node.js; the binaries do not.
package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Masterminds/semver/v3"

	"github.com/eukarya-inc/gofront/internal/npm"
)

// Tool describes an npm package whose platform packages hold a native binary.
type Tool struct {
	Name     string   // shown in messages
	Package  string   // the package a project adds: typescript
	MinMajor uint64   // first major version that ships native binaries
	Binaries []string // paths of the binary inside a platform package, tried in order
}

var (
	TypeScript = Tool{Name: "TypeScript", Package: "typescript", MinMajor: 7, Binaries: []string{"lib/tsc", "lib/tsc.exe"}}
	Biome      = Tool{Name: "Biome", Package: "@biomejs/biome", MinMajor: 1, Binaries: []string{"biome", "biome.exe"}}
	// Workerd is Cloudflare's Workers runtime, which runs a Worker locally.
	// Its Linux builds need glibc; on musl (Alpine) the binary fails to
	// start, as it does under npm, whose packages do not declare libc.
	Workerd = Tool{Name: "workerd", Package: "workerd", MinMajor: 1, Binaries: []string{"bin/workerd", "bin/workerd.exe"}}
)

// ErrNotAdded means the project's package.json does not list the tool.
var ErrNotAdded = errors.New("not in package.json")

type manifest struct {
	Version              string            `json:"version"`
	OS                   []string          `json:"os"`
	CPU                  []string          `json:"cpu"`
	Libc                 []string          `json:"libc"`
	Dependencies         map[string]string `json:"dependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

func readManifest(dir string) (*manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "package.json"), err)
	}
	return &m, nil
}

// Find returns the absolute path of t's native binary for host in
// projectDir's node_modules. It picks the platform package from the tool
// package's optionalDependencies rather than building the name, since each
// tool names them its own way (cli-linux-x64-musl, typescript-linux-x64, ...).
func Find(projectDir string, t Tool, host npm.Platform) (string, error) {
	projectDir, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	pkgDir := filepath.Join(projectDir, "node_modules", filepath.FromSlash(t.Package))
	m, err := readManifest(pkgDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", notInstalled(projectDir, t)
	}
	if err != nil {
		return "", err
	}
	if v, err := semver.NewVersion(m.Version); err == nil && v.Major() < t.MinMajor {
		return "", fmt.Errorf("%s %s has no native binary; %s %d or later does: gofront add %s@latest",
			t.Package, m.Version, t.Package, t.MinMajor, t.Package)
	}

	// Candidates in Node's lookup order from the tool package (nested, then
	// hoisted). A package that names the host's libc goes before one that
	// does not say, in case a glibc build leaves libc out.
	var exact, loose []string
	names := slices.Sorted(maps.Keys(m.OptionalDependencies))
	for _, name := range names {
		for _, dir := range []string{
			filepath.Join(pkgDir, "node_modules", filepath.FromSlash(name)),
			filepath.Join(projectDir, "node_modules", filepath.FromSlash(name)),
		} {
			pm, err := readManifest(dir)
			if err != nil || !host.Matches(pm.OS, pm.CPU, pm.Libc) {
				continue
			}
			if len(pm.Libc) > 0 {
				exact = append(exact, dir)
			} else {
				loose = append(loose, dir)
			}
		}
	}
	for _, dir := range append(exact, loose...) {
		for _, b := range t.Binaries {
			p := filepath.Join(dir, filepath.FromSlash(b))
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				return p, nil
			}
		}
	}
	if len(exact)+len(loose) > 0 {
		return "", fmt.Errorf("the %s package for %s is installed without its binary; run: gofront install", t.Name, describe(host))
	}
	return "", fmt.Errorf("no %s binary for %s in node_modules; run: gofront install (if it is still missing, %s %s has no build for this platform)",
		t.Name, describe(host), t.Package, m.Version)
}

// notInstalled explains why t's package is missing from node_modules.
func notInstalled(projectDir string, t Tool) error {
	proj, err := readManifest(projectDir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no package.json in %s", projectDir)
	}
	if err != nil {
		return err
	}
	for _, group := range []map[string]string{proj.DevDependencies, proj.Dependencies, proj.OptionalDependencies} {
		if _, ok := group[t.Package]; ok {
			return fmt.Errorf("%s is not installed; run: gofront install", t.Package)
		}
	}
	return fmt.Errorf("%s %w; add it with: gofront add -D %s", t.Package, ErrNotAdded, t.Package)
}

// ExitError carries a tool's non-zero exit code.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Run runs bin in dir with args, connected to the given streams. A non-zero
// exit is returned as *ExitError so that callers can pass the code on; a tool
// killed by a signal gives 128+signal, as shells report it.
//
// Run takes no context: a terminal's Ctrl-C reaches the tool directly, and
// signalling it again would turn its own clean stop into an abort. gofront
// does not forward SIGTERM either; the tools run for seconds, not minutes.
func Run(dir, bin string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return RunEnv(dir, bin, args, nil, stdin, stdout, stderr)
}

// RunEnv is Run with env as the environment (nil: gofront's own).
func RunEnv(dir, bin string, args, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return &ExitError{Code: 128 + int(ws.Signal())}
		}
		if ee.ExitCode() > 0 {
			return &ExitError{Code: ee.ExitCode()}
		}
	}
	if err != nil {
		return fmt.Errorf("run %s: %w", filepath.Base(bin), err)
	}
	return nil
}

// describe formats p like npm's platform package names: linux-x64-musl.
func describe(p npm.Platform) string {
	return strings.Join(slices.DeleteFunc([]string{p.OS, p.Arch, p.Libc}, func(s string) bool { return s == "" }), "-")
}
