package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/eukarya-inc/gofront/internal/build"
	"github.com/eukarya-inc/gofront/internal/tools"
)

// runTest builds the frontend as for --target web, so that tests see the
// current app both in dist/ and through //go:embed, and then runs go test
// with the remaining arguments (./... without any). GOFRONT_TEST=1 tells
// the e2e package to fail rather than skip when Chrome is missing.
//
// The build is always dist/ with base / (the tests serve it at the root), so
// it replaces a static build there and does not test another --base; a
// deploy builds again with its own flags. ./... also walks node_modules/,
// which go does not skip; npm packages do not ship Go files in practice.
func runTest(_ context.Context, e *env, args []string) error {
	dir, page, rest, err := splitTestFlags(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "-help" || rest[0] == "--help") {
		fmt.Fprint(e.stderr, `usage: gofront test [-C dir] [-frontend dir] [go test flags and packages]

Builds the frontend into its dist/ (as build --target web, with base /) and
runs go test, by default on ./... . -frontend names the folder of index.html
inside the project, such as frontend for a Wails app; go test still runs in
the project. Write end-to-end tests with the package
github.com/eukarya-inc/gofront/e2e; they need Chrome or Chromium.
`)
		return nil
	}
	start := time.Now()
	if _, err := build.Build(build.Options{Dir: page, Target: build.TargetWeb, Minify: true, Env: e.environ()}); err != nil {
		return err
	}
	e.logf("built in %s", time.Since(start).Round(time.Millisecond))

	goBin, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("go not found on PATH: %w", err)
	}
	if len(rest) == 0 {
		rest = []string{"./..."}
	}
	env := append(e.environ(), "GOFRONT_TEST=1")
	return tools.RunEnv(dir, goBin, append([]string{"test"}, rest...), env, os.Stdin, e.stdout, e.stderr)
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
