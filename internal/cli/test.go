package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
	dir, rest, err := splitDirFlag(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "-help" || rest[0] == "--help") {
		fmt.Fprint(e.stderr, `usage: gofront test [-C dir] [go test flags and packages]

Builds the frontend into dist/ (as build --target web, with base /) and runs
go test, by default on ./... . Write end-to-end tests with the package
github.com/eukarya-inc/gofront/e2e; they need Chrome or Chromium.
`)
		return nil
	}
	start := time.Now()
	if _, err := build.Build(build.Options{Dir: dir, Target: build.TargetWeb, Minify: true, Env: e.environ()}); err != nil {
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
