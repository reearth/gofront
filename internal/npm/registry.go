package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
)

// DefaultRegistry is the public npm registry.
const DefaultRegistry = "https://registry.npmjs.org"

// Manifest is one version of a package, as the abbreviated registry metadata
// (application/vnd.npm.install-v1+json) describes it.
type Manifest struct {
	Name                 string                 `json:"name"`
	Version              string                 `json:"version"`
	Dependencies         map[string]string      `json:"dependencies,omitempty"`
	OptionalDependencies map[string]string      `json:"optionalDependencies,omitempty"`
	PeerDependencies     map[string]string      `json:"peerDependencies,omitempty"`
	PeerDependenciesMeta map[string]PeerDepMeta `json:"peerDependenciesMeta,omitempty"`
	Bin                  json.RawMessage        `json:"bin,omitempty"`
	Engines              json.RawMessage        `json:"engines,omitempty"`
	OS                   []string               `json:"os,omitempty"`
	CPU                  []string               `json:"cpu,omitempty"`
	Libc                 []string               `json:"libc,omitempty"`
	HasInstallScript     bool                   `json:"hasInstallScript,omitempty"`
	Deprecated           json.RawMessage        `json:"deprecated,omitempty"`
	Dist                 struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

// PeerDepMeta is an entry of peerDependenciesMeta.
type PeerDepMeta struct {
	Optional bool `json:"optional,omitempty"`
}

// Packument is the registry document of a package with all its versions.
type Packument struct {
	Name     string              `json:"name"`
	DistTags map[string]string   `json:"dist-tags"`
	Versions map[string]Manifest `json:"versions"`
}

// Registry fetches packuments. It caches each package for the life of the
// value and fetches concurrently: Prefetch starts a request in the background
// and Get waits for it.
type Registry struct {
	Config *Config
	Client *http.Client

	mu      sync.Mutex
	entries map[string]*entry
	sem     chan struct{} // limits concurrent requests
}

type entry struct {
	done chan struct{}
	p    *Packument
	err  error
}

// maxConcurrentRequests keeps a large tree from opening hundreds of
// connections at once, which registries answer with 429.
const maxConcurrentRequests = 16

// NewRegistry returns a client for url (DefaultRegistry when empty) without
// credentials.
func NewRegistry(url string) *Registry {
	if url == "" {
		url = DefaultRegistry
	}
	return NewRegistryConfig(&Config{Registry: strings.TrimSuffix(url, "/")})
}

// NewRegistryConfig returns a client for the registries of cfg.
func NewRegistryConfig(cfg *Config) *Registry {
	return &Registry{
		Config:  cfg,
		Client:  &http.Client{Timeout: 60 * time.Second},
		entries: map[string]*entry{},
		sem:     make(chan struct{}, maxConcurrentRequests),
	}
}

// Requests returns how many packuments were fetched.
func (r *Registry) Requests() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Prefetch starts fetching name if it has not been requested yet.
func (r *Registry) Prefetch(ctx context.Context, name string) { r.start(ctx, name) }

// Get returns the packument of name.
func (r *Registry) Get(ctx context.Context, name string) (*Packument, error) {
	e := r.start(ctx, name)
	select {
	case <-e.done:
		return e.p, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Registry) start(ctx context.Context, name string) *entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[name]; ok {
		return e
	}
	e := &entry{done: make(chan struct{})}
	r.entries[name] = e
	go func() {
		defer close(e.done)
		e.p, e.err = r.fetch(ctx, name)
	}()
	return e
}

// fetch gets a packument, retrying network errors, 429 and 5xx responses.
func (r *Registry) fetch(ctx context.Context, name string) (*Packument, error) {
	var p Packument
	if err := r.getJSON(ctx, r.Config.RegistryFor(name)+"/"+escapeName(name), name, true, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Libc returns the "libc" field of one version. The abbreviated metadata that
// Pick reads leaves it out, so callers ask only for platform-specific
// packages (those with os or cpu set), where it tells glibc and musl builds
// apart.
func (r *Registry) Libc(ctx context.Context, name, version string) ([]string, error) {
	var m struct {
		Libc []string `json:"libc"`
	}
	if err := r.getJSON(ctx, r.Config.RegistryFor(name)+"/"+escapeName(name)+"/"+version, name+"@"+version, false, &m); err != nil {
		return nil, err
	}
	return m.Libc, nil
}

// escapeName keeps a scope's "@" and escapes its "/": @types%2freact.
func escapeName(name string) string { return strings.Replace(name, "/", "%2f", 1) }

// getJSON fetches url into v, retrying network errors, 429 and 5xx
// responses, with at most maxConcurrentRequests in flight.
func (r *Registry) getJSON(ctx context.Context, url, what string, abbreviated bool, v any) error {
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	const attempts = 3
	var err error
	for i := range attempts {
		if i > 0 {
			select {
			case <-time.After(time.Duration(i) * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		var retry bool
		retry, err = r.getJSONOnce(ctx, url, what, abbreviated, v)
		if err == nil || !retry {
			return err
		}
	}
	return err
}

func (r *Registry) getJSONOnce(ctx context.Context, url, what string, abbreviated bool, v any) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	if auth := r.Config.Auth(url); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if abbreviated {
		req.Header.Set("Accept", "application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8")
	}
	res, err := r.Client.Do(req)
	if err != nil {
		return ctx.Err() == nil, fmt.Errorf("fetch %s: %w", what, err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return false, fmt.Errorf("%s not found in %s", what, r.Config.RegistryFor(what))
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return false, fmt.Errorf("fetch %s: %s; the registry needs a token: add %s:_authToken=... to .npmrc", what, res.Status, nerfDart(r.Config.RegistryFor(what)))
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return true, fmt.Errorf("fetch %s: %s", what, res.Status)
	case res.StatusCode != http.StatusOK:
		return false, fmt.Errorf("fetch %s: %s", what, res.Status)
	}
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		return true, fmt.Errorf("fetch %s: %w", what, err)
	}
	return false, nil
}

// Pick returns the manifest that spec selects: a dist-tag, or the highest
// version in a range, preferring the "latest" tag when it satisfies the range
// as npm does.
func (r *Registry) Pick(ctx context.Context, name, spec string) (*Manifest, error) {
	if realName, realSpec, ok := parseAlias(spec); ok {
		name, spec = realName, realSpec
	}
	if err := checkSupported(name, spec); err != nil {
		return nil, err
	}
	p, err := r.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	return pick(p, name, spec)
}

func pick(p *Packument, name, spec string) (*Manifest, error) {
	if !isRange(spec) {
		v, ok := p.DistTags[spec]
		if !ok {
			return nil, fmt.Errorf("%s@%s: no such version or dist-tag", name, spec)
		}
		return manifest(p, name, v)
	}
	c, err := constraint(spec)
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", name, spec, err)
	}
	if latest, ok := p.DistTags["latest"]; ok {
		if v, err := semver.NewVersion(latest); err == nil && matches(c, spec, v) {
			return manifest(p, name, latest)
		}
	}
	// npm also prefers versions that are not deprecated; gofront does not yet.
	var best *semver.Version
	var bestRaw string
	for raw := range p.Versions {
		v, err := semver.NewVersion(raw)
		if err != nil || !matches(c, spec, v) {
			continue
		}
		if best == nil || v.GreaterThan(best) {
			best, bestRaw = v, raw
		}
	}
	if best == nil {
		return nil, fmt.Errorf("%s@%s: no matching version", name, spec)
	}
	return manifest(p, name, bestRaw)
}

func manifest(p *Packument, name, version string) (*Manifest, error) {
	m, ok := p.Versions[version]
	if !ok {
		return nil, fmt.Errorf("%s@%s: version missing from the registry", name, version)
	}
	if m.Name == "" {
		m.Name = name
	}
	if m.Version == "" {
		m.Version = version
	}
	return &m, nil
}

// binMap normalises the manifest "bin" field to the map form the lockfile uses.
func binMap(name string, raw json.RawMessage) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return map[string]string{path.Base(name): s}
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) == nil && len(m) > 0 {
		return m
	}
	return nil
}
