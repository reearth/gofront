package npm

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/eukarya-inc/gofront/internal/fsutil"
)

// withRegistry returns a copy of lf whose tarball URLs on the public
// registry point at the registry cfg uses for each package instead.
func withRegistry(lf *Lockfile, cfg *Config) *Lockfile {
	out := *lf
	out.Packages = make(map[string]*LockPackage, len(lf.Packages))
	for loc, p := range lf.Packages {
		if rest, ok := strings.CutPrefix(p.Resolved, DefaultRegistry+"/"); ok && loc != "" {
			if reg := cfg.RegistryFor(nodeName(loc, p)); reg != DefaultRegistry {
				c := *p
				c.Resolved = reg + "/" + rest
				p = &c
			}
		}
		out.Packages[loc] = p
	}
	return &out
}

// npmgoCacheDir is where npmgo keeps tarballs by default; gofront passes it
// explicitly so that it can put tarballs there itself.
func npmgoCacheDir() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "npmgo"), nil
}

// cachePath is npmgo's cache layout: <dir>/<algo>/<hex digest>.tgz, for the
// first supported hash of integrity.
func cachePath(cacheDir, integrity string) (path string, h hash.Hash, digest []byte, ok bool) {
	for _, entry := range strings.Fields(integrity) {
		algo, b64, found := strings.Cut(entry, "-")
		if !found {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			continue
		}
		switch algo {
		case "sha512":
			h = sha512.New()
		case "sha256":
			h = sha256.New()
		case "sha1":
			h = sha1.New()
		default:
			continue
		}
		return filepath.Join(cacheDir, algo, hex.EncodeToString(raw)+".tgz"), h, raw, true
	}
	return "", nil, nil, false
}

// prefetchAuthenticated downloads into the cache the tarballs whose URLs
// have credentials in cfg, unless they are cached or installed already.
// With a token for registry.npmjs.org itself (as publishers have), that is
// every public tarball too: slower than npmgo, but the token stays scoped.
func prefetchAuthenticated(dir string, lf *Lockfile, cfg *Config, cacheDir string) error {
	type job struct{ loc, url, auth string }
	var jobs []job
	for _, loc := range lf.locations() {
		p := lf.Packages[loc]
		auth := cfg.Auth(p.Resolved)
		if auth == "" || installedVersion(dir, loc) == p.Version {
			continue
		}
		path, _, _, ok := cachePath(cacheDir, p.Integrity)
		if !ok {
			return fmt.Errorf("%s has no integrity hash; gofront downloads private packages only when it can check them", loc)
		}
		if _, err := os.Stat(path); err == nil {
			continue
		}
		jobs = append(jobs, job{loc, p.Resolved, auth})
	}
	if len(jobs) == 0 {
		return nil
	}
	if cacheDir == "" {
		return fmt.Errorf("%s needs credentials, which gofront can only pass on through a cache folder, and there is none (set HOME or XDG_CACHE_HOME)", jobs[0].loc)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	errs := make([]error, len(jobs))
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			errs[i] = fetchTarball(client, j.url, j.auth, lf.Packages[j.loc].Integrity, cacheDir)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", j.loc, errs[i])
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// fetchTarball downloads one tarball, retrying network errors, 429 and 5xx
// responses. A cached file that turns out corrupt is npmgo's to replace, and
// it would do so without credentials and fail; deleting the cache fixes that.
func fetchTarball(client *http.Client, url, auth, integrity, cacheDir string) error {
	var err error
	for i := range 3 {
		if i > 0 {
			time.Sleep(time.Duration(i) * time.Second)
		}
		var retry bool
		if retry, err = fetchTarballOnce(client, url, auth, integrity, cacheDir); err == nil || !retry {
			return err
		}
	}
	return err
}

func fetchTarballOnce(client *http.Client, url, auth, integrity, cacheDir string) (retry bool, err error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", auth)
	res, err := client.Do(req)
	if err != nil {
		return true, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		retry := res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500
		return retry, fmt.Errorf("download %s: %s", url, res.Status)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return true, err
	}
	path, h, want, _ := cachePath(cacheDir, integrity)
	h.Write(data)
	if got := h.Sum(nil); !bytes.Equal(got, want) {
		return false, fmt.Errorf("download %s: integrity mismatch", url)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return false, fsutil.WriteFile(path, data)
}

// installedVersion returns the version in dir/loc/package.json, or "".
func installedVersion(dir, loc string) string {
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(loc), "package.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	return m.Version
}
