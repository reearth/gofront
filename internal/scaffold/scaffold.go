// Package scaffold writes the project templates of gofront init.
package scaffold

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The templates are embedded with "all:" for dotfiles, but .gitignore is
// kept as "gitignore" so that it does not apply inside this repository.
//
//go:embed all:templates
var templates embed.FS

var renames = map[string]string{"gitignore": ".gitignore"}

// optional files are kept when the directory has them already, as a fresh
// clone of a new GitHub repository does.
var optional = []string{"README.md", ".gitignore"}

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

// Write writes template into dir, replacing {{name}} with name, and returns
// the files written and the optional ones kept as they were. It writes
// nothing when one of the other files already exists.
func Write(dir, template, name string) (written, kept []string, err error) {
	if err := CheckTemplate(template); err != nil {
		return nil, nil, err
	}
	root := path.Join("templates", template)
	var files []string
	err = fs.WalkDir(templates, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		if to, ok := renames[path.Base(rel)]; ok {
			rel = path.Join(path.Dir(rel), to)
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var existing []string
	for _, rel := range files {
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

	for _, rel := range written {
		src := rel
		for from, to := range renames {
			if path.Base(rel) == to {
				src = path.Join(path.Dir(rel), from)
			}
		}
		b, err := templates.ReadFile(path.Join(root, src))
		if err != nil {
			return nil, nil, err
		}
		b = []byte(strings.ReplaceAll(string(b), "{{name}}", name))
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(target, b, 0o644); err != nil {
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
