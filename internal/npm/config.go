package npm

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Config is the part of npm's configuration gofront reads: which registry
// serves which packages, and the credentials for each registry.
type Config struct {
	Registry string            // default registry, without a trailing slash
	Scopes   map[string]string // "@scope" -> registry URL
	// auth maps a registry key ("//host/path/", npm's "nerf dart") to an
	// Authorization header value.
	auth map[string]string
}

// LoadConfig reads, from lowest to highest precedence, the user's .npmrc
// (NPM_CONFIG_USERCONFIG or ~/.npmrc), the project's .npmrc and the
// NPM_CONFIG_REGISTRY environment variable, as npm does. Settings other than
// registries and tokens are ignored.
func LoadConfig(projectDir string, getenv func(string) string) (*Config, error) {
	c := &Config{Registry: DefaultRegistry, Scopes: map[string]string{}, auth: map[string]string{}}
	user := envAny(getenv, "NPM_CONFIG_USERCONFIG", "npm_config_userconfig")
	if user == "" {
		home := envAny(getenv, "HOME", "USERPROFILE")
		if home != "" {
			user = filepath.Join(home, ".npmrc")
		}
	}
	for _, path := range []string{user, filepath.Join(projectDir, ".npmrc")} {
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c.parse(b, getenv)
	}
	if u := envAny(getenv, "NPM_CONFIG_REGISTRY", "npm_config_registry"); u != "" {
		c.Registry = strings.TrimSuffix(u, "/")
	}
	return c, nil
}

func envAny(getenv func(string) string, names ...string) string {
	for _, n := range names {
		if v := getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// envRef is npm's ${NAME} reference. An unset NAME stays as written, while
// ${NAME?} becomes empty, as in npm.
var envRef = regexp.MustCompile(`\$\{([^}?]+)(\?)?\}`)

func (c *Config) parse(b []byte, getenv func(string) string) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		value = envRef.ReplaceAllStringFunc(value, func(m string) string {
			sub := envRef.FindStringSubmatch(m)
			if v := getenv(sub[1]); v != "" || sub[2] == "?" {
				return v
			}
			return m
		})
		switch {
		case key == "registry":
			c.Registry = strings.TrimSuffix(value, "/")
		case strings.HasPrefix(key, "@") && strings.HasSuffix(key, ":registry"):
			c.Scopes[strings.TrimSuffix(key, ":registry")] = strings.TrimSuffix(value, "/")
		case strings.HasPrefix(key, "//") && strings.HasSuffix(key, ":_authToken"):
			c.auth[nerfDart(strings.TrimSuffix(key, ":_authToken"))] = "Bearer " + value
		case strings.HasPrefix(key, "//") && strings.HasSuffix(key, ":_auth"):
			c.auth[nerfDart(strings.TrimSuffix(key, ":_auth"))] = "Basic " + value
		}
	}
}

// nerfDart turns a URL or "//host/path" into npm's registry key
// "//host/path/".
func nerfDart(u string) string {
	if i := strings.Index(u, "//"); i >= 0 {
		u = u[i:]
	}
	if !strings.HasSuffix(u, "/") {
		u += "/"
	}
	return u
}

// RegistryFor returns the registry that serves name.
func (c *Config) RegistryFor(name string) string {
	if scope, _, ok := strings.Cut(name, "/"); ok && strings.HasPrefix(scope, "@") {
		if u := c.Scopes[scope]; u != "" {
			return u
		}
	}
	return c.Registry
}

// Auth returns the Authorization header for url: that of the longest
// registry key the URL starts with, or "" for none. Credentials are never
// sent to another host.
func (c *Config) Auth(url string) string {
	if c == nil {
		return ""
	}
	key := nerfDart(url)
	best, header := 0, ""
	for k, h := range c.auth {
		if strings.HasPrefix(key, k) && len(k) > best {
			best, header = len(k), h
		}
	}
	return header
}

// basicAuth builds the value of a Basic Authorization header, for tests.
func basicAuth(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}
