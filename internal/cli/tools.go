package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/eukarya-inc/gofront/internal/build"
	"github.com/eukarya-inc/gofront/internal/npm"
	"github.com/eukarya-inc/gofront/internal/tools"
)

// runCheck type-checks with the native tsc of TypeScript 7. With no
// arguments tsc reads tsconfig.json; any arguments go to tsc unchanged.
func runCheck(ctx context.Context, e *env, args []string) error {
	// The types of gofront:test come back if node_modules was replaced by
	// other means since the last install.
	dir, _, err := splitDirFlag(args)
	if err != nil {
		return err
	}
	if err := build.WriteTestTypes(dir); err != nil {
		return err
	}
	return runTool(ctx, e, tools.TypeScript, nil, args)
}

// runLint runs "biome check": lint rules, formatting and import order,
// without writing. "gofront lint --write" applies the safe fixes.
func runLint(ctx context.Context, e *env, args []string) error {
	return runTool(ctx, e, tools.Biome, []string{"check"}, args)
}

// runFmt formats and sorts imports in place without applying lint fixes,
// so that "gofront fmt" never changes what the code does.
func runFmt(ctx context.Context, e *env, args []string) error {
	return runTool(ctx, e, tools.Biome, []string{"check", "--write", "--linter-enabled=false"}, args)
}

// runTool runs t's native binary in the project directory. Only a leading
// -C belongs to gofront; the rest of args goes to the tool, so that its own
// flags ("gofront check --noEmit false") need no "--".
func runTool(_ context.Context, e *env, t tools.Tool, fixed, args []string) error {
	dir, args, err := splitDirFlag(args)
	if err != nil {
		return err
	}
	bin, err := tools.Find(dir, t, npm.HostPlatform())
	if err != nil {
		return err
	}
	return tools.Run(dir, bin, append(fixed, args...), os.Stdin, e.stdout, e.stderr)
}

// splitDirFlag takes "-C dir" (or -C=dir, --C ...) off the front of args.
func splitDirFlag(args []string) (dir string, rest []string, err error) {
	return splitLeadingFlag(args, "C", ".")
}

// splitLeadingFlag takes the flag -name value (or -name=value) off the
// front of args, returning def when args do not start with it.
func splitLeadingFlag(args []string, name, def string) (value string, rest []string, err error) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "-") {
		return def, args, nil
	}
	n, v, hasValue := strings.Cut(strings.TrimLeft(args[0], "-"), "=")
	if n != name {
		return def, args, nil
	}
	if hasValue {
		return v, args[1:], nil
	}
	if len(args) < 2 {
		return "", nil, fmt.Errorf("%w: -%s needs a directory", errUsage, name)
	}
	return args[1], args[2:], nil
}
