package npm

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sopranoworks/npmgo"
)

// InstallOptions configures Install.
type InstallOptions struct {
	Registry string
	// Logf receives progress lines. It may be called concurrently.
	Logf func(format string, args ...any)
}

// Install unpacks the packages of lf into dir/node_modules with npmgo.
//
// Lifecycle scripts never run: they need Node.js, which gofront does not
// require. Optional packages for other platforms are left out first, because
// npmgo would otherwise download every platform's build of tools such as tsc.
//
// Tarballs come from each entry's "resolved" URL, so a registry mirror only
// applies to packages resolved while it was configured. Packages that are no
// longer in the lock stay in node_modules; removing them is planned together
// with `gofront remove`.
func Install(dir string, lf *Lockfile, opts InstallOptions) error {
	if err := lf.Check(); err != nil {
		return err
	}
	filtered := lf.ForPlatform(HostPlatform())

	// npmgo reads the lock from a file. Write the filtered copy to a temporary
	// directory; it holds no package.json, so npmgo sees no trusted
	// dependencies, which does not matter with scripts off. Paths relative to
	// the lock would only matter for local packages, which Check rejects.
	tmp, err := os.MkdirTemp("", "gofront-lock-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	lockPath := filepath.Join(tmp, "package-lock.json")
	if err := filtered.Write(lockPath); err != nil {
		return err
	}

	target, err := filepath.Abs(filepath.Join(dir, "node_modules"))
	if err != nil {
		return err
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if err := npmgo.Install(npmgo.Options{
		LockfilePath:  lockPath,
		TargetDir:     target,
		Registry:      opts.Registry,
		IgnoreScripts: true,
		Logf:          logf,
	}); err != nil {
		return fmt.Errorf("install: %w", err)
	}
	return nil
}
