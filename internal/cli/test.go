package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/eukarya-inc/gofront/internal/build"
	"github.com/eukarya-inc/gofront/internal/tools"
)

// runTest builds the frontend as for --target web, so that tests see the
// current app both in dist/ and through //go:embed, runs the frontend's unit
// tests in headless Chrome, and then runs go test with the remaining
// arguments (./... without any). GOFRONT_TEST=1 tells
// the e2e package to fail rather than skip when Chrome is missing.
//
// The build is always dist/ with base / (the tests serve it at the root), so
// it replaces a static build there and does not test another --base; a
// deploy builds again with its own flags. ./... also walks node_modules/,
// which go does not skip; npm packages do not ship Go files in practice.
func runTest(ctx context.Context, e *env, args []string) error {
	dir, page, rest, err := splitTestFlags(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "-help" || rest[0] == "--help") {
		fmt.Fprint(e.stderr, `usage: gofront test [-C dir] [-frontend dir] [go test flags and packages]

Builds the frontend into its dist/ (as build --target web, with base /),
runs its unit tests in headless Chrome, and runs go test, by default on
./... . -frontend names the folder of index.html inside the project, such as
frontend for a Wails app; go test still runs in the project.

Unit tests are the files *.test.ts(x) and *.spec.ts(x) (or .js, .jsx) under
the frontend folder, outside node_modules and dist. Each runs in its own
page; they import describe, test, expect, vi and userEvent from
"gofront:test". Write end-to-end tests in Go with the package
github.com/eukarya-inc/gofront/e2e. Both need Chrome or Chromium
(GOFRONT_CHROME names its binary when it is not in a usual place).
`)
		return nil
	}
	start := time.Now()
	if _, err := build.Build(build.Options{Dir: page, Target: build.TargetWeb, Minify: true, Env: e.environ()}); err != nil {
		return err
	}
	e.logf("built in %s", time.Since(start).Round(time.Millisecond))

	// The unit tests fail the command but do not stop go test, even when
	// they cannot run (no Chrome), so that one run shows both.
	var unitErr error
	files, err := build.FindUnitTests(page)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		res, err := build.RunUnitTests(ctx, build.UnitOptions{Dir: page, Files: files, Env: e.environ(), Stdout: e.stdout, CI: isCI(e.environ())})
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			e.logf("frontend tests: %v", err)
			unitErr = errors.New("frontend tests did not run")
		case !res.OK():
			unitErr = errors.New("frontend tests failed")
		}
	}

	goBin, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("go not found on PATH: %w", err)
	}
	if len(rest) == 0 {
		// A frontend-only project has a go.mod for gofront and no packages,
		// and go test ./... fails on that.
		if !hasGoPackages(dir, goBin) {
			e.logf("no Go packages: skipped go test")
			return unitErr
		}
		rest = []string{"./..."}
	}
	env := append(e.environ(), "GOFRONT_TEST=1")
	if err := tools.RunEnv(dir, goBin, append([]string{"test"}, rest...), env, os.Stdin, e.stdout, e.stderr); err != nil {
		return err
	}
	return unitErr
}

// splitTestFlags takes -C and -frontend, in either order, off the front of
// args and returns the project folder, the folder of index.html and the
// arguments for go test. -frontend names the folder of index.html relative
// to -C, for projects such as Wails apps that keep the page in frontend/ and
// the Go module at the top.
func splitTestFlags(args []string) (dir, page string, rest []string, err error) {
	dir, front, rest := ".", ".", args
	for {
		before := len(rest)
		if dir, rest, err = splitLeadingFlag(rest, "C", dir); err != nil {
			return "", "", nil, err
		}
		if front, rest, err = splitLeadingFlag(rest, "frontend", front); err != nil {
			return "", "", nil, err
		}
		if len(rest) == before {
			break
		}
	}
	if filepath.IsAbs(front) {
		return dir, front, rest, nil
	}
	return dir, filepath.Join(dir, front), rest, nil
}

// isCI tells whether CI is set to something other than false, as CI
// services set it.
func isCI(environ []string) bool {
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "CI="); ok {
			return v != "" && v != "false" && v != "0"
		}
	}
	return false
}

// hasGoPackages tells whether ./... names any package in dir. -find skips
// loading imports; on an error, go test runs and reports it.
func hasGoPackages(dir, goBin string) bool {
	cmd := exec.Command(goBin, "list", "-find", "-e", "./...")
	cmd.Dir = dir
	out, err := cmd.Output()
	return err != nil || strings.TrimSpace(string(out)) != ""
}
