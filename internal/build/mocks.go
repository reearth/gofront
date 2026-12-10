package build

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Module mocking, as Vitest's vi.mock does it: the calls run before the
// test file's imports, so that the app's modules see the mocks. Vitest
// rewrites the file's syntax tree to hoist them; gofront moves the
// statements out of the file instead, into a module that the bundle's entry
// loads first (the test file with the suffix ?gofront-mocks):
//
//   - vi.mock("spec", factory?) at the top level of the test file. The spec
//     is resolved as the file would resolve it, and every import of that
//     module in the bundle gets the mock.
//   - const x = vi.hoisted(() => ...), whose names the factories may use; the
//     test file imports them back from the mocks module.
//
// A statement counts when it starts a line, as formatters write top-level
// statements, when the text before it parses (so the line is not inside a
// comment or a template literal), and it ends at the first line after which
// its own text parses (esbuild says so). That spares gofront a parser of its
// own: what a factory holds (strings, regular expressions, JSX) needs no
// care.
//
// Only vi itself is looked for: through an alias or a namespace import, the
// calls stay in the file, where vi.mock then throws.
//
// As in Vitest, a factory runs before the file's imports and so cannot use
// them, nor anything else the file declares, except through vi.hoisted.

// mocksSuffix names the mocks module of a test file.
const mocksSuffix = "?gofront-mocks"

// fileMocks is what splitMocks takes out of a test file.
type fileMocks struct {
	specs   []string // the specifiers of vi.mock, in order
	module  string   // the moved statements, on the lines they had
	names   []string // the names vi.hoisted declares
	rewrite string   // the test file without those statements
}

var (
	anyMock   = regexp.MustCompile(`\bvi\s*\.\s*(mock|hoisted)\b`)
	mockStart = regexp.MustCompile(`^vi\s*\.\s*mock\s*(<.*?>)?\s*\(`)
	declStart = regexp.MustCompile(`^(export\s+)?(const|let|var)\s`)
	hoisted   = regexp.MustCompile(`\bvi\s*\.\s*hoisted\s*(<.*?>)?\s*\(`)
	// hoistedRest follows a declaration's binding pattern: an optional
	// type, then the call.
	hoistedRest = regexp.MustCompile(`^\s*(:.*?)?=\s*(await\s+)?vi\s*\.\s*hoisted\s*(<.*?>)?\s*\(`)
	identRe     = regexp.MustCompile(`^[A-Za-z_$][\w$]*`)
)

// splitMocks finds the top-level vi.mock and vi.hoisted statements of src,
// a test file that esbuild parses with loader. It blanks them out of the
// file, keeping its line numbers, and returns them. With none, it returns
// nil.
func splitMocks(src string, loader api.Loader) (*fileMocks, error) {
	if !anyMock.MatchString(src) {
		return nil, nil
	}
	lines := strings.SplitAfter(src, "\n")
	moved := make([]bool, len(lines))
	m := &fileMocks{}
	for i := 0; i < len(lines); i++ {
		isMock := mockStart.MatchString(lines[i])
		if !isMock && !(declStart.MatchString(lines[i]) && hoistedBefore(lines, i)) {
			continue
		}
		if !parses(strings.Join(lines[:i], ""), loader) {
			continue // inside a comment or a template literal
		}
		end := -1
		for j := i; j < len(lines); j++ {
			if parses(strings.Join(lines[i:j+1], ""), loader) {
				end = j
				break
			}
		}
		if end < 0 {
			return nil, fmt.Errorf("line %d: cannot find where this statement ends", i+1)
		}
		stmt := strings.Join(lines[i:end+1], "")
		if isMock {
			loc := mockStart.FindStringIndex(stmt)
			spec, ok := stringLiteral(stmt[loc[1]:])
			if !ok {
				return nil, fmt.Errorf("line %d: vi.mock needs a string literal as its first argument", i+1)
			}
			m.specs = append(m.specs, spec)
		} else {
			names, err := hoistedNames(stmt)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", i+1, err)
			}
			m.names = append(m.names, names...)
			if !strings.HasPrefix(lines[i], "export") {
				lines[i] = "export " + lines[i]
			}
		}
		for k := i; k <= end; k++ {
			moved[k] = true
		}
		i = end
	}
	if len(m.specs) == 0 && len(m.names) == 0 {
		return nil, nil
	}
	var module, rewrite strings.Builder
	for k, l := range lines {
		nl := l[len(strings.TrimRight(l, "\r\n")):]
		if !moved[k] {
			module.WriteString(nl)
			rewrite.WriteString(l)
			continue
		}
		module.WriteString(l)
		blank := strings.Repeat(" ", len(l)-len(nl))
		if k == 0 || !moved[k-1] {
			// A semicolon, so that the lines around do not run together.
			blank = ";" + blank[min(1, len(blank)):]
		}
		rewrite.WriteString(blank + nl)
	}
	m.module, m.rewrite = module.String(), rewrite.String()
	return m, nil
}

// hoistedBefore tells whether vi.hoisted( comes in the declaration that
// starts at line i, before the next line that starts another statement.
func hoistedBefore(lines []string, i int) bool {
	for j := i; j < len(lines); j++ {
		if j > i && startsStatement(lines[j]) {
			return false
		}
		if hoisted.MatchString(lines[j]) {
			return true
		}
	}
	return false
}

// startsStatement tells whether a line starts a top-level statement: it
// begins with something other than space or a closing bracket.
func startsStatement(l string) bool {
	return l != "" && !strings.ContainsRune(" \t\r\n)]}", rune(l[0]))
}

// parses tells whether esbuild parses src, a piece of a module, with loader.
func parses(src string, loader api.Loader) bool {
	r := api.Transform(src, api.TransformOptions{Loader: loader, Format: api.FormatESModule, LogLevel: api.LogLevelSilent})
	return len(r.Errors) == 0
}

// hoistedNames returns the names that stmt, `const <pattern> = vi.hoisted(...)`,
// declares.
func hoistedNames(stmt string) ([]string, error) {
	form := fmt.Errorf("write vi.hoisted as `const x = vi.hoisted(...)` at the start of a line")
	rest := strings.TrimSpace(declStart.ReplaceAllString(strings.TrimSpace(stmt), ""))
	var pattern string
	if strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, "[") {
		depth := 0
		for k := 0; k < len(rest) && pattern == ""; k++ {
			switch rest[k] {
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					pattern, rest = rest[:k+1], rest[k+1:]
				}
			}
		}
	} else {
		pattern = identRe.FindString(rest)
		rest = rest[len(pattern):]
	}
	if pattern == "" || !hoistedRest.MatchString(rest) {
		return nil, form
	}
	if !strings.Contains(declStart.FindString(strings.TrimSpace(stmt)), "const") {
		// Its names become imports, which cannot be assigned.
		return nil, fmt.Errorf("declare vi.hoisted values with const")
	}
	return bindingNames(pattern)
}

// bindingNames returns the names a declaration's binding pattern declares:
// x, { a, b: c, d = 1 } or [a, b].
func bindingNames(pattern string) ([]string, error) {
	p := strings.TrimSpace(pattern)
	if identRe.FindString(p) == p {
		return []string{p}, nil
	}
	var names []string
	for _, part := range strings.Split(p[1:len(p)-1], ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, after, ok := strings.Cut(part, ":"); ok {
			part = after
		}
		part, _, _ = strings.Cut(part, "=")
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "..."))
		if part == "" || identRe.FindString(part) != part {
			return nil, fmt.Errorf("vi.hoisted: cannot read the names of %q (nested patterns are not supported)", p)
		}
		names = append(names, part)
	}
	return names, nil
}

// stringLiteral returns the string literal that args (the text after an
// opening parenthesis) starts with.
func stringLiteral(args string) (string, bool) {
	args = strings.TrimSpace(args)
	if args == "" || !strings.ContainsRune(`"'`+"`", rune(args[0])) {
		return "", false
	}
	q := args[0]
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case '\\':
			i++
		case q:
			lit := args[1:i]
			if q == '`' && strings.Contains(lit, "${") {
				return "", false
			}
			// A JSON string reads the usual escapes.
			var s string
			if json.Unmarshal([]byte(`"`+strings.ReplaceAll(strings.ReplaceAll(lit, `\'`, `'`), `"`, `\"`)+`"`), &s) != nil {
				return "", false
			}
			return s, true
		}
	}
	return "", false
}

// moduleShape returns the names the module at path exports, as esbuild
// sees them when it bundles it, and whether it is CommonJS.
//
// It bundles the module's whole graph, once per mock and test file: a cost
// that grows with the package mocked. The build is of the module alone, so
// a module that needs gofront:test
// cannot be mocked. An ES module's names that come from export * of a
// CommonJS one are not known until it runs; the mock lacks them.
func moduleShape(dir, path string, define map[string]string, plugins []api.Plugin) (exports []string, cjs bool, err error) {
	r := api.Build(api.BuildOptions{
		AbsWorkingDir: dir,
		EntryPoints:   []string{path},
		Bundle:        true,
		Metafile:      true,
		Format:        api.FormatESModule,
		Platform:      api.PlatformBrowser,
		Target:        api.ES2022,
		JSX:           api.JSXAutomatic,
		Define:        define,
		Outdir:        filepath.Join(dir, ".gofront-test"), // nothing is written there
		Loader:        assetLoaders,
		Plugins:       plugins,
		LogLevel:      api.LogLevelSilent,
	})
	if len(r.Errors) > 0 {
		return nil, false, fmt.Errorf("%s", r.Errors[0].Text)
	}
	var meta struct {
		Inputs map[string]struct {
			Format string `json:"format"`
		} `json:"inputs"`
		Outputs map[string]struct {
			EntryPoint string   `json:"entryPoint"`
			Exports    []string `json:"exports"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(r.Metafile), &meta); err != nil {
		return nil, false, err
	}
	for _, o := range meta.Outputs {
		if o.EntryPoint != "" {
			return o.Exports, meta.Inputs[o.EntryPoint].Format == "cjs", nil
		}
	}
	return nil, false, fmt.Errorf("esbuild gave no output for %s", path)
}

// mockModule is the module that stands for a mocked one. For an ES module,
// it exports the real module's names as live bindings that the runtime sets
// once the factory has run, so that a module which imports the mock earlier
// (one a factory loads, say) sees the values when it uses them. For
// CommonJS, its exports are the factory's object, as require gives it.
func mockModule(spec string, exports []string, cjs bool) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	if cjs {
		return "module.exports = globalThis.__gofrontMocked(" + q(spec) + ");\n"
	}
	var b strings.Builder
	var sets []string
	for i, name := range exports {
		as := name
		if identRe.FindString(name) != name {
			as = q(name)
		}
		fmt.Fprintf(&b, "let __e%d;\nexport { __e%d as %s };\n", i, i, as)
		sets = append(sets, fmt.Sprintf("__e%d = m[%s];", i, q(name)))
	}
	// The values are read once, when the factory is done: a getter on the
	// factory's object does not run again.
	fmt.Fprintf(&b, "globalThis.__gofrontOnMock(%s, (m) => { %s });\n", q(spec), strings.Join(sets, " "))
	return b.String()
}
