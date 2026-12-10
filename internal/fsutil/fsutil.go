// Package fsutil holds small file helpers shared by gofront's packages.
package fsutil

import (
	"os"
	"path/filepath"
)

// WriteFile replaces path with data atomically: it writes a temporary file in
// the same directory and renames it over path, so that an interrupted write
// never leaves a truncated package.json or lockfile. An existing file keeps
// its permission bits.
func WriteFile(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
