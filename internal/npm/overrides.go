package npm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Overrides is package.json's "overrides": replacement specs for packages
// anywhere in the tree, or only below a given package.
//
//	"overrides": {
//	  "react-is": "19.3.1",              // everywhere
//	  "react-dom": {
//	    ".": "19.3.1",                   // react-dom itself
//	    "scheduler": "0.26.0"            // scheduler below react-dom
//	  },
//	  "zod": "$zod"                      // the project's own spec for zod
//	}
//
// Keys with a version range ("foo@1") are not supported yet.
type Overrides struct {
	rules map[string]*overrideRule
}

type overrideRule struct {
	spec     string     // replacement for the package itself; "" for none
	children *Overrides // rules below the package; nil for none
}

// ParseOverrides reads raw (nil for none). rootSpecs are the project's own
// dependency specs, which "$name" values refer to.
func ParseOverrides(raw json.RawMessage, rootSpecs map[string]string) (*Overrides, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	return parseOverrides(raw, rootSpecs, "overrides")
}

func parseOverrides(raw json.RawMessage, rootSpecs map[string]string, where string) (*Overrides, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("package.json %s: %w", where, err)
	}
	o := &Overrides{rules: map[string]*overrideRule{}}
	for key, v := range m {
		if key == "." {
			continue // read by the parent
		}
		if name, rng := SplitArg(key); rng != "" {
			return nil, fmt.Errorf("package.json %s: %q: version-specific overrides (%s@%s) are not supported yet", where, key, name, rng)
		}
		rule := &overrideRule{}
		var spec string
		if err := json.Unmarshal(v, &spec); err == nil {
			rule.spec = spec
		} else {
			children, err := parseOverrides(v, rootSpecs, where+"."+key)
			if err != nil {
				return nil, err
			}
			var self struct {
				Dot string `json:"."`
			}
			_ = json.Unmarshal(v, &self)
			rule.spec, rule.children = self.Dot, children
		}
		if ref, ok := strings.CutPrefix(rule.spec, "$"); ok {
			s, found := rootSpecs[ref]
			if !found {
				return nil, fmt.Errorf("package.json %s.%s: %q refers to %s, which the project does not depend on", where, key, rule.spec, ref)
			}
			rule.spec = s
		}
		o.rules[key] = rule
	}
	return o, nil
}

// overrideScope is the rule sets that apply at a point in the tree,
// innermost first.
type overrideScope []*Overrides

// spec returns the spec to resolve name with: the innermost replacement, or
// spec itself.
func (s overrideScope) spec(name, spec string) string {
	for _, o := range s {
		if r := o.rules[name]; r != nil && r.spec != "" {
			return r.spec
		}
	}
	return spec
}

// below returns the scope for the dependencies of a package named name.
func (s overrideScope) below(name string) overrideScope {
	for _, o := range s {
		if r := o.rules[name]; r != nil && r.children != nil {
			if slices.Contains(s, r.children) {
				return s // a dependency cycle back through name: already in force
			}
			return append(overrideScope{r.children}, s...)
		}
	}
	return s
}

// checkRoot rejects an override of a direct dependency that disagrees with
// the project's own spec, as npm does (EOVERRIDE): the project would ask for
// one version and get another.
func (o *Overrides) checkRoot(rootSpecs map[string]string) error {
	if o == nil {
		return nil
	}
	for name, r := range o.rules {
		if spec, ok := rootSpecs[name]; ok && r.spec != "" && r.spec != spec {
			return fmt.Errorf("package.json overrides %s with %q, but the project depends on %s@%q; "+
				"make them the same, or write \"$%s\" in overrides", name, r.spec, name, spec, name)
		}
	}
	return nil
}
