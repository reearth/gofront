package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The modules of a built Worker, in the folder Build writes. The glue comes
// from workers-go's workers-assets-gen; worker.mjs is the entry.
const (
	MainModule = "worker.mjs"
	WasmModule = "app.wasm"
)

// AssetsGen is the command of workers-go that writes the glue. It runs from
// the project's module, so the glue matches the workers-go the Worker is
// built with (its wasm_exec.js is Go's, changed for Workers).
const AssetsGen = "github.com/syumai/workers-go/cmd/workers-assets-gen"

// BuildOptions says how to build a Worker.
type BuildOptions struct {
	Dir     string   // the project (the Go module's folder, or below it)
	Package string   // the main package, as for go build: "."
	Out     string   // the folder to write the modules to; emptied first
	GoBin   string   // the go command; "go" when empty
	Env     []string // the environment; os.Environ() when nil
}

// Build writes the Worker's modules to opts.Out: the glue and the Wasm
// built with GOOS=js GOARCH=wasm. It returns go's output when it fails.
func Build(ctx context.Context, opts BuildOptions) error {
	goBin := opts.GoBin
	if goBin == "" {
		goBin = "go"
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	pkg := opts.Package
	if pkg == "" {
		pkg = "."
	}
	run := func(env []string, args ...string) error {
		cmd := exec.CommandContext(ctx, goBin, args...)
		cmd.Dir, cmd.Env = opts.Dir, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("go %s:\n%s", args[0], msg)
		}
		return nil
	}
	// workers-assets-gen empties its output folder itself.
	if err := run(env, "run", AssetsGen, "-mode=go", "-o", opts.Out); err != nil {
		if strings.Contains(err.Error(), "no required module provides package") || strings.Contains(err.Error(), "not a known dependency") {
			return fmt.Errorf("the Worker needs github.com/syumai/workers-go: go get github.com/syumai/workers-go\n%w", err)
		}
		return err
	}
	wasmEnv := append(slices.Clip(env), "GOOS=js", "GOARCH=wasm")
	// Without symbols the Wasm is about a third smaller; Workers limit its
	// size, and Go's panics still name functions and lines.
	return run(wasmEnv, "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join(opts.Out, WasmModule), pkg)
}

// Modules lists the modules of a built Worker in dir, the entry first.
func Modules(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	mods := []string{MainModule}
	found := false
	for _, e := range entries {
		n := e.Name()
		switch {
		case n == MainModule:
			found = true
		case strings.HasSuffix(n, ".mjs"), strings.HasSuffix(n, ".js"), strings.HasSuffix(n, ".wasm"):
			mods = append(mods, n)
		}
	}
	if !found {
		return nil, fmt.Errorf("%s has no %s", dir, MainModule)
	}
	return mods, nil
}

// DevBindings are the bindings a Worker gets in development: the vars of
// its configuration and, over them, those of .dev.vars, as Wrangler does.
func DevBindings(c *Config, devVars map[string]string) map[string]any {
	b := map[string]any{}
	maps.Copy(b, c.Vars)
	for k, v := range devVars {
		b[k] = v
	}
	return b
}

// WorkerdConfig is the configuration (Cap'n Proto text) that runs the
// Worker built in modulesDir with workerd, listening on addr. Module paths
// are relative to the configuration, which goes in modulesDir.
func WorkerdConfig(c *Config, modules []string, bindings map[string]any, addr string) (string, error) {
	var b strings.Builder
	b.WriteString(`using Workerd = import "/workerd/workerd.capnp";

const config :Workerd.Config = (
  services = [
    (name = "main", worker = .worker),
  ],
  sockets = [
    (name = "http", address = ` + capnpString(addr) + `, http = (), service = "main"),
  ],
);

const worker :Workerd.Worker = (
  modules = [
`)
	for _, m := range modules {
		kind := "esModule"
		if strings.HasSuffix(m, ".wasm") {
			kind = "wasm"
		}
		fmt.Fprintf(&b, "    (name = %s, %s = embed %s),\n", capnpString(m), kind, capnpString(m))
	}
	b.WriteString("  ],\n  bindings = [\n")
	for _, k := range slices.Sorted(maps.Keys(bindings)) {
		if s, ok := bindings[k].(string); ok {
			fmt.Fprintf(&b, "    (name = %s, text = %s),\n", capnpString(k), capnpString(s))
			continue
		}
		j, err := json.Marshal(bindings[k])
		if err != nil {
			return "", fmt.Errorf("vars.%s: %w", k, err)
		}
		fmt.Fprintf(&b, "    (name = %s, json = %s),\n", capnpString(k), capnpString(string(j)))
	}
	b.WriteString("  ],\n  compatibilityDate = " + capnpString(c.CompatibilityDate) + ",\n")
	if len(c.CompatibilityFlags) > 0 {
		b.WriteString("  compatibilityFlags = [")
		for i, f := range c.CompatibilityFlags {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(capnpString(f))
		}
		b.WriteString("],\n")
	}
	b.WriteString(");\n")
	return b.String(), nil
}

// capnpString quotes s as a Cap'n Proto text literal, which takes C's
// escapes rather than JSON's \u.
func capnpString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20 || c == 0x7f:
			b.WriteString(`\x` + strconv.FormatUint(uint64(c)|0x100, 16)[1:])
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// DevUnsupported lists the bindings of c that workerd alone cannot give:
// Wrangler's Miniflare implements them for development.
func DevUnsupported(c *Config) []string {
	var out []string
	for _, k := range c.KVNamespaces {
		out = append(out, "kv_namespaces "+k.Binding)
	}
	for _, d := range c.D1Databases {
		out = append(out, "d1_databases "+d.Binding)
	}
	for _, r := range c.R2Buckets {
		out = append(out, "r2_buckets "+r.Binding)
	}
	if c.Assets != nil && c.Assets.Binding != "" {
		out = append(out, "assets.binding "+c.Assets.Binding)
	}
	return out
}
