package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eukarya-inc/gofront/internal/build"
)

// runTest runs the frontend's unit tests in headless Chrome, as Vitest's
// browser mode does: the files *.test.ts(x) and *.spec.ts(x) of the project.
// Arguments pick the files whose paths contain any of them. Go tests,
// end-to-end tests with the e2e package among them, run with go test.
func runTest(ctx context.Context, e *env, args []string) error {
	fs, dir := newFlags("test", "[file filters]", e)
	timeout := fs.Duration("timeout", 5*time.Minute, "fail a test `file` that runs longer (each test has its own timeout too)")
	var name string
	for _, n := range []string{"t", "test-name-pattern"} {
		fs.StringVar(&name, n, "", "run only the tests whose full names (suites and test, joined by spaces) match this JavaScript `regexp`")
	}
	fs.Usage = func() {
		fmt.Fprint(e.stderr, `Usage: gofront test [flags] [file filters]

Runs the unit tests of the frontend in headless Chrome: the files
*.test.ts(x) and *.spec.ts(x) (or .js, .jsx, .mts, .mjs) outside
node_modules, dist and hidden folders. Each file runs in its own page and
imports describe, test, expect, vi and userEvent from "gofront:test".
Arguments run only the files whose paths contain one of them, and -t only
the tests whose names match.

Chrome or Chromium must be installed; GOFRONT_CHROME names its binary when it
is not in a usual place. With CI set, a file that uses .only fails.

Flags:
`)
		fs.PrintDefaults()
	}
	filters, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *timeout < 0 {
		return fmt.Errorf("%w: --timeout must not be negative", errUsage)
	}

	all, err := build.FindUnitTests(*dir)
	if err != nil {
		return err
	}
	files := filterFiles(all, filters)
	switch {
	case len(filters) > 0 && len(files) == 0:
		return fmt.Errorf("no test file matches %s", strings.Join(filters, ", "))
	case len(files) == 0:
		e.logf("no test files (*.test.ts(x) or *.spec.ts(x))")
		return nil
	}

	res, err := build.RunUnitTests(ctx, build.UnitOptions{
		Dir:         *dir,
		Files:       files,
		Env:         e.environ(),
		Stdout:      e.stdout,
		Timeout:     *timeout,
		CI:          isCI(e.environ()),
		NamePattern: name,
	})
	if err != nil {
		return err
	}
	if !res.OK() {
		return errors.New("tests failed")
	}
	if name != "" && res.Passed == 0 {
		// An invalid pattern fails each file, as the page's RegExp reads
		// it (Go's syntax differs), so it ends above as failed tests.
		return fmt.Errorf("-t %q ran no test: no name matches, or only skipped tests do", name)
	}
	return nil
}

// filterFiles keeps the files whose paths (relative to -C, slash-separated)
// contain one of filters, written either way and with or without "./".
// No filters keep all.
func filterFiles(files, filters []string) []string {
	if len(filters) == 0 {
		return files
	}
	var keep []string
	for _, f := range files {
		for _, want := range filters {
			want = strings.TrimPrefix(strings.ReplaceAll(want, `\`, "/"), "./")
			if strings.Contains(f, want) {
				keep = append(keep, f)
				break
			}
		}
	}
	return keep
}

// isCI tells whether CI is set to something other than false, as CI
// services set it.
func isCI(environ []string) bool {
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "CI="); ok {
			return v != "" && !strings.EqualFold(v, "false") && v != "0"
		}
	}
	return false
}
