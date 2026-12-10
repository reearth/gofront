package npm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/sopranoworks/npmgo"
)

// InstallOptions configures Install.
type InstallOptions struct {
	// Config gives the registries and credentials; nil means the public
	// registry without credentials.
	Config *Config
	// Logf receives progress lines. It may be called concurrently.
	Logf func(format string, args ...any)
}

// InstallResult reports what Install did besides unpacking.
type InstallResult struct {
	// Removed lists the node_modules locations removed because the lock no
	// longer places a package there.
	Removed []string
	// Scripts lists the packages with install scripts, which did not run.
	Scripts []string
}

// Install unpacks the packages of lf into dir/node_modules with npmgo and
// removes what the lock no longer has.
//
// Lifecycle scripts never run: they need Node.js, which gofront does not
// require. Optional packages for other platforms are left out first, because
// npmgo would otherwise download every platform's build of tools such as tsc.
//
// Tarballs come from each entry's "resolved" URL, moved to the configured
// registry when the lock names the public one (npm's replace-registry-host).
// Those that need credentials are downloaded here, each with its own host's
// token, into npmgo's cache: npmgo itself can only send one token with every
// request, which would hand a private registry's token to the public one.
func Install(dir string, lf *Lockfile, opts InstallOptions) (*InstallResult, error) {
	if err := lf.Check(); err != nil {
		return nil, err
	}
	cfg := opts.Config
	if cfg == nil {
		cfg = &Config{Registry: DefaultRegistry}
	}
	filtered := lf.ForPlatform(HostPlatform())
	download := withRegistry(filtered, cfg)
	// Without a cache folder (no HOME, say) npmgo runs uncached, which is
	// fine unless a download needs credentials; prefetch reports that.
	cacheDir, _ := npmgoCacheDir()
	if err := prefetchAuthenticated(dir, download, cfg, cacheDir); err != nil {
		return nil, err
	}

	// npmgo reads the lock from a file. Write the filtered copy to a temporary
	// directory; it holds no package.json, so npmgo sees no trusted
	// dependencies, which does not matter with scripts off. Paths relative to
	// the lock would only matter for local packages, which Check rejects.
	tmp, err := os.MkdirTemp("", "gofront-lock-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	lockPath := filepath.Join(tmp, "package-lock.json")
	if err := download.Write(lockPath); err != nil {
		return nil, err
	}

	target, err := filepath.Abs(filepath.Join(dir, "node_modules"))
	if err != nil {
		return nil, err
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if err := npmgo.Install(npmgo.Options{
		LockfilePath:  lockPath,
		TargetDir:     target,
		CacheDir:      cacheDir,
		Registry:      cfg.Registry,
		IgnoreScripts: true,
		Logf:          logf,
	}); err != nil {
		return nil, fmt.Errorf("install: %w", err)
	}

	res := &InstallResult{}
	if res.Removed, err = prune(dir, filtered); err != nil {
		return nil, fmt.Errorf("remove unused packages: %w", err)
	}
	for _, loc := range filtered.locations() {
		if filtered.Packages[loc].HasInstallScript {
			res.Scripts = append(res.Scripts, nodeName(loc, filtered.Packages[loc]))
		}
	}
	slices.Sort(res.Scripts)
	res.Scripts = slices.Compact(res.Scripts)
	return res, nil
}
