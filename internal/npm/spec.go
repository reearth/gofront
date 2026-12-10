// Package npm resolves npm dependencies against the registry and reads and
// writes package-lock.json (lockfileVersion 3).
//
// The scope is packages that run in a browser or ship native tools as
// platform-specific optional packages. Lifecycle scripts, git and file
// dependencies are out of scope; see ROADMAP.md.
package npm

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// SplitArg splits a command-line argument such as "react", "react@^19",
// "@types/react@19.1.0" or "alias@npm:real@^1" into a name and a spec. The
// spec is "" when absent.
func SplitArg(arg string) (name, spec string) {
	// The first "@" after a scope's leading "@" separates the spec, which may
	// itself contain "@" (npm:real@^1).
	at := strings.IndexByte(arg[min(1, len(arg)):], '@')
	if at < 0 {
		return arg, ""
	}
	at++
	return arg[:at], arg[at+1:]
}

// ValidName reports whether name looks like an npm package name, so that a
// path or a GitHub shorthand given to `add` gets a clear error.
func ValidName(name string) error {
	switch {
	case name == "", strings.HasPrefix(name, "."), strings.ContainsAny(name, `\:`):
		return fmt.Errorf("%q is not an npm package name; local and URL packages are not supported yet", name)
	case strings.Contains(name, "/") && !strings.HasPrefix(name, "@"):
		return fmt.Errorf("%q is not an npm package name; GitHub shorthands are not supported yet", name)
	}
	return nil
}

// parseAlias splits an "npm:real@range" spec. ok is false for other specs.
func parseAlias(spec string) (realName, realSpec string, ok bool) {
	rest, ok := strings.CutPrefix(spec, "npm:")
	if !ok {
		return "", "", false
	}
	realName, realSpec = SplitArg(rest)
	return realName, realSpec, true
}

// checkSupported rejects specs gofront cannot resolve yet, with a message that
// names the dependency rather than failing later in semver parsing.
func checkSupported(name, spec string) error {
	switch {
	case strings.HasPrefix(spec, "file:"), strings.HasPrefix(spec, "link:"),
		strings.HasPrefix(spec, "workspace:"), strings.HasPrefix(spec, "."), strings.HasPrefix(spec, "/"):
		return fmt.Errorf("%s@%s: local dependencies are not supported yet", name, spec)
	case strings.Contains(spec, "://"), strings.HasPrefix(spec, "git"),
		strings.HasPrefix(spec, "github:"), strings.Contains(spec, "/"):
		return fmt.Errorf("%s@%s: git and URL dependencies are not supported yet", name, spec)
	}
	return nil
}

// isRange reports whether spec is a semver range rather than a dist-tag.
func isRange(spec string) bool {
	if spec == "" {
		return true
	}
	_, err := semver.NewConstraint(spec)
	return err == nil
}

// constraint parses a range; "" means any version.
func constraint(spec string) (*semver.Constraints, error) {
	if spec == "" {
		spec = "*"
	}
	return semver.NewConstraint(spec)
}

// prereleaseTuple finds versions with a prerelease tag inside a range.
var prereleaseTuple = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)-[0-9A-Za-z.-]+`)

// matches applies a parsed range to a version with npm's prerelease rule: a
// prerelease only matches when the range names a prerelease of the same
// major.minor.patch. Masterminds/semver lets a prerelease in, in any version,
// as soon as the range mentions one, which would pick 1.5.0-alpha for
// "^1.2.3-beta.1" where npm picks 1.4.0.
func matches(c *semver.Constraints, spec string, v *semver.Version) bool {
	if !c.Check(v) {
		return false
	}
	if v.Prerelease() == "" {
		return true
	}
	want := fmt.Sprintf("%d.%d.%d", v.Major(), v.Minor(), v.Patch())
	for _, m := range prereleaseTuple.FindAllStringSubmatch(spec, -1) {
		if m[1]+"."+m[2]+"."+m[3] == want {
			return true
		}
	}
	return false
}

// satisfies reports whether version satisfies spec. A dist-tag never matches
// an existing node, so the registry decides what the tag means.
func satisfies(version, spec string) bool {
	if !isRange(spec) {
		return false
	}
	c, err := constraint(spec)
	if err != nil {
		return false
	}
	v, err := semver.NewVersion(version)
	if err != nil {
		return false
	}
	return matches(c, spec, v)
}

// CheckRegistrySpec reports whether name@spec, looking through an alias, is
// a registry package that gofront can resolve.
func CheckRegistrySpec(name, spec string) error {
	if n, s, ok := parseAlias(spec); ok {
		name, spec = n, s
	}
	return checkSupported(name, spec)
}

// VersionLess reports whether version a sorts before b; versions that do
// not parse sort first.
func VersionLess(a, b string) bool {
	va, errA := semver.NewVersion(a)
	vb, errB := semver.NewVersion(b)
	switch {
	case errA != nil:
		return errB == nil
	case errB != nil:
		return false
	}
	return va.LessThan(vb)
}
