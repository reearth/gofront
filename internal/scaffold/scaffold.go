// Package scaffold writes the project templates of gofront init.
package scaffold

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The templates are embedded with "all:" for dotfiles, but .gitignore is
// kept as "gitignore" so that it does not apply inside this repository, and
// Go files as "*.go.tmpl" so that they are not part of this module.
//
//go:embed all:templates
var templates embed.FS

var renames = map[string]string{"gitignore": ".gitignore"}

// The fullstack Dockerfile fetches gofront like go get does: while the
// repository is private, docker build needs GOPRIVATE and git access too.

// bases names the template a template adds its files to, replacing the
// base's files of the same name.
var bases = map[string]string{"fullstack": "react", "workers": "react"}

// Info is what init does for a template besides writing its files.
type Info struct {
	// Frontend is the folder of package.json, relative to the project.
	Frontend string
	// Go lists go commands (their arguments) to run once gofront is a tool
	// of the module and go mod tidy has run; Get lists those to run before
	// tidy, such as adding a tool.
	Get, Go [][]string
	// NPMFromGo maps npm packages of package.json to the Go module whose
	// version they must have, written into package.json before installing.
	NPMFromGo map[string]string
	// Next lists the commands that start developing, run in the project.
	Next []string
}

var infos = map[string]Info{
	"react":     {Next: []string{"go tool gofront dev"}},
	"fullstack": {Next: []string{"go tool gofront dev --go . --proxy /api"}},
	"workers": {
		Get:  [][]string{{"get", "github.com/syumai/workers-go@latest"}},
		Next: []string{"go tool gofront dev --worker ."},
	},
	"wails": {
		Frontend: "frontend",
		// wails3 comes from the module of the library, so the two stay at
		// the same version.
		Get: [][]string{
			{"get", "github.com/wailsapp/wails/v3@latest"},
			{"get", "-tool", "github.com/wailsapp/wails/v3/cmd/wails3"},
		},
		// The bindings exist before the first wails3 dev, so that the page
		// type-checks right away. Wails writes them again on every build.
		// purego as Wails's own builds use without a C compiler: on a host
		// without one, the default (cgo) files of Wails do not compile.
		Go:        [][]string{{"tool", "wails3", "generate", "bindings", "-f", "-tags=purego", "-ts", "-i"}},
		NPMFromGo: map[string]string{"@wailsio/runtime": "github.com/wailsapp/wails/v3"},
		Next:      []string{"go tool wails3 dev   (with WAILS_EXP_USE_WAKE=1 set; see README.md)"},
	},
}

// InfoOf returns the Info of template.
func InfoOf(template string) Info { return infos[template] }

// optional files are kept when the directory has them already, as a fresh
// clone of a new GitHub repository does.
var optional = []string{"README.md", ".gitignore"}

// Vars are what the templates fill in.
type Vars struct {
	Name       string // {{name}}: the npm package name, also the app's title
	Binary     string // {{binary}}: the name go build gives the program
	ImportPath string // {{importpath}}: the Go import path of the project
}

// slug is {{slug}}: Name as Wails names the binary of a project (lowercase
// letters and digits, other runs of characters as one "-"), which is also
// valid in a macOS bundle identifier.
func (v Vars) slug() string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(v.Name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

// Templates lists the template names.
func Templates() []string {
	entries, _ := templates.ReadDir("templates")
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// CheckTemplate reports whether template exists.
func CheckTemplate(template string) error {
	if !slices.Contains(Templates(), template) {
		return fmt.Errorf("unknown template %q (have: %s)", template, strings.Join(Templates(), ", "))
	}
	return nil
}

// HasGo reports whether template writes Go files, which need go mod tidy.
func HasGo(template string) bool {
	files, err := sources(template)
	if err != nil {
		return false
	}
	for rel := range files {
		if strings.HasSuffix(rel, ".go") {
			return true
		}
	}
	return false
}

// sources maps the files a template writes, relative to the project, to
// their paths in templates.
func sources(template string) (map[string]string, error) {
	if err := CheckTemplate(template); err != nil {
		return nil, err
	}
	files := map[string]string{}
	var chain []string
	for t := template; t != ""; t = bases[t] {
		chain = append([]string{t}, chain...)
	}
	for _, t := range chain {
		root := path.Join("templates", t)
		err := fs.WalkDir(templates, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel := strings.TrimSuffix(strings.TrimPrefix(p, root+"/"), ".tmpl")
			if to, ok := renames[path.Base(rel)]; ok {
				rel = path.Join(path.Dir(rel), to)
			}
			files[rel] = p
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Write writes template into dir, filling in vars, and returns the files
// written and the optional ones kept as they were. It writes nothing when
// one of the other files already exists.
func Write(dir, template string, vars Vars) (written, kept []string, err error) {
	files, err := sources(template)
	if err != nil {
		return nil, nil, err
	}
	var existing []string
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); errors.Is(err, fs.ErrNotExist) {
			written = append(written, rel)
		} else if slices.Contains(optional, rel) {
			kept = append(kept, rel)
		} else {
			existing = append(existing, rel)
		}
	}
	if len(existing) > 0 {
		return nil, nil, fmt.Errorf("%s already has %s; init writes only into a new or empty project", dir, strings.Join(existing, ", "))
	}

	fill := strings.NewReplacer("{{name}}", vars.Name, "{{binary}}", vars.Binary, "{{importpath}}", vars.ImportPath, "{{slug}}", vars.slug())
	for _, rel := range written {
		b, err := templates.ReadFile(files[rel])
		if err != nil {
			return nil, nil, err
		}
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(target, []byte(fill.Replace(string(b))), 0o644); err != nil {
			return nil, nil, err
		}
	}
	return written, kept, nil
}

var invalidNameChars = regexp.MustCompile(`[^a-z0-9._~-]+`)

// PackageName turns a directory name into a valid npm package name, which
// the templates also use as the app's title.
func PackageName(dirName string) string {
	n := invalidNameChars.ReplaceAllString(strings.ToLower(dirName), "-")
	n = strings.Trim(strings.TrimLeft(n, "._"), "-")
	if n == "" {
		return "app"
	}
	return n
}
