package npm

import (
	"encoding/json"
	"fmt"
)

// ParseProject reads what resolving needs from a package.json. fallbackName
// names the project when package.json does not, as npm uses the directory
// name. warnf hears about fields that are ignored.
func ParseProject(data []byte, fallbackName string, warnf func(format string, args ...any)) (Project, error) {
	var pj struct {
		Name                 string                 `json:"name"`
		Version              string                 `json:"version"`
		Dependencies         map[string]string      `json:"dependencies"`
		DevDependencies      map[string]string      `json:"devDependencies"`
		OptionalDependencies map[string]string      `json:"optionalDependencies"`
		PeerDependencies     map[string]string      `json:"peerDependencies"`
		PeerDependenciesMeta map[string]PeerDepMeta `json:"peerDependenciesMeta"`
		Overrides            json.RawMessage        `json:"overrides"`
		Workspaces           json.RawMessage        `json:"workspaces"`
		BundleDependencies   json.RawMessage        `json:"bundleDependencies"`
		BundledDependencies  json.RawMessage        `json:"bundledDependencies"`
	}
	if err := json.Unmarshal(data, &pj); err != nil {
		return Project{}, fmt.Errorf("package.json: %w", err)
	}
	if warnf != nil {
		for key, v := range map[string]json.RawMessage{"workspaces": pj.Workspaces,
			"bundleDependencies": pj.BundleDependencies, "bundledDependencies": pj.BundledDependencies} {
			if len(v) > 0 {
				warnf("package.json %q is not supported yet and is ignored", key)
			}
		}
	}
	p := Project{
		Name: pj.Name, Version: pj.Version,
		Dependencies: pj.Dependencies, DevDependencies: pj.DevDependencies,
		OptionalDependencies: pj.OptionalDependencies,
		PeerDependencies:     pj.PeerDependencies, PeerDependenciesMeta: pj.PeerDependenciesMeta,
	}
	if p.Name == "" {
		p.Name = fallbackName
	}
	ov, err := ParseOverrides(pj.Overrides, p.specs())
	if err != nil {
		return Project{}, err
	}
	p.Overrides = ov
	return p, nil
}
