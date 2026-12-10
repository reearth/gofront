package build

import (
	"bytes"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/eukarya-inc/gofront/internal/npm"
)

//go:embed testruntime/gofront-test.d.ts
var testTypes []byte

var testTypesPackageJSON = []byte(`{
  "name": "` + npm.TestTypesPackage + `",
  "version": "0.0.0",
  "private": true,
  "description": "Types of gofront:test, written by gofront",
  "types": "index.d.ts"
}
`)

// WriteTestTypes writes the types of gofront:test into the project's
// node_modules as the package @types/gofront__test. TypeScript 6 and later
// load no @types package by themselves: tsconfig.json lists it in "types",
// as the templates do, for tsc and editors alike.
// It writes only what changed, and nothing when node_modules is missing.
func WriteTestTypes(dir string) error {
	modules := filepath.Join(dir, "node_modules")
	if _, err := os.Stat(modules); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	pkg := filepath.Join(modules, filepath.FromSlash(npm.TestTypesPackage))
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		return err
	}
	for name, b := range map[string][]byte{"index.d.ts": testTypes, "package.json": testTypesPackageJSON} {
		p := filepath.Join(pkg, name)
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
			continue
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
