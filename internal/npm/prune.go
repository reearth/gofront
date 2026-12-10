package npm

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// prune removes from dir/node_modules the packages that lf does not place
// there, such as ones removed from package.json or the build of another
// platform, and the .bin links left pointing at them. It returns the
// locations it removed. Entries whose names start with "." (.bin, .cache,
// .package-lock.json) are left alone otherwise, as are symlinked scope
// folders (someone linked their own packages there) and the dependencies a
// package bundles in its tarball, which the lock may not list.
func prune(dir string, lf *Lockfile) ([]string, error) {
	var removed []string
	var walk func(loc string, keep func(name string) bool) error
	walk = func(loc string, keep func(name string) bool) error {
		modules := filepath.Join(dir, filepath.FromSlash(loc))
		entries, err := os.ReadDir(modules)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var names []string
		for _, e := range entries {
			name := e.Name()
			switch {
			case strings.HasPrefix(name, "."):
				continue
			case strings.HasPrefix(name, "@"):
				if e.Type()&fs.ModeSymlink != 0 {
					continue
				}
				scoped, err := os.ReadDir(filepath.Join(modules, name))
				if err != nil {
					return err
				}
				for _, s := range scoped {
					names = append(names, name+"/"+s.Name())
				}
				if len(scoped) == 0 {
					_ = os.Remove(filepath.Join(modules, name))
				}
			default:
				names = append(names, name)
			}
		}
		for _, name := range names {
			pkgLoc := path.Join(loc, name)
			if keep(name) {
				continue
			}
			if _, ok := lf.Packages[pkgLoc]; !ok {
				if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(pkgLoc))); err != nil {
					return err
				}
				removed = append(removed, pkgLoc)
				continue
			}
			if err := walk(pkgLoc+"/node_modules", bundled(filepath.Join(dir, filepath.FromSlash(pkgLoc)))); err != nil {
				return err
			}
		}
		// A scope folder that pruning emptied goes too.
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "@") {
				p := filepath.Join(modules, e.Name())
				if rest, err := os.ReadDir(p); err == nil && len(rest) == 0 {
					_ = os.Remove(p)
				}
			}
		}
		return pruneBin(filepath.Join(modules, ".bin"))
	}
	return removed, walk("node_modules", func(name string) bool { return name == TestTypesPackage })
}

// TestTypesPackage is where gofront writes the types of its gofront:test
// module, in node_modules; no lockfile lists it, and pruning leaves it.
const TestTypesPackage = "@types/gofront__test"

// bundled returns the test for the dependencies the package in pkgDir ships
// inside its tarball (bundleDependencies: a list, or true for all).
func bundled(pkgDir string) func(name string) bool {
	none := func(string) bool { return false }
	b, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return none
	}
	var m struct {
		Bundle  json.RawMessage `json:"bundleDependencies"`
		Bundled json.RawMessage `json:"bundledDependencies"`
	}
	if json.Unmarshal(b, &m) != nil {
		return none
	}
	raw := m.Bundle
	if raw == nil {
		raw = m.Bundled
	}
	var all bool
	if json.Unmarshal(raw, &all) == nil {
		return func(string) bool { return all }
	}
	var names []string
	if json.Unmarshal(raw, &names) == nil {
		return func(n string) bool { return slices.Contains(names, n) }
	}
	return none
}

// pruneBin removes the links in a .bin folder whose targets are gone.
func pruneBin(bin string) error {
	entries, err := os.ReadDir(bin)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(bin, e.Name())
		if e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	return nil
}
