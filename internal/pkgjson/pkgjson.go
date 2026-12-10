// Package pkgjson reads and edits package.json while keeping the user's key
// order and indentation, so that `gofront add` produces the same small diff
// that `npm install <pkg>` would.
package pkgjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"

	"github.com/eukarya-inc/gofront/internal/fsutil"
)

// Dependency groups in package.json, in the order npm consults them.
const (
	Dependencies         = "dependencies"
	DevDependencies      = "devDependencies"
	OptionalDependencies = "optionalDependencies"
	PeerDependencies     = "peerDependencies"
)

// Groups lists the dependency groups gofront manages.
var Groups = []string{Dependencies, DevDependencies, OptionalDependencies}

// File is a parsed package.json.
type File struct {
	root   *object
	indent string
	path   string
}

// Read parses the package.json at path.
func Read(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	root, err := parseObject(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &File{root: root, indent: detectIndent(b), path: path}, nil
}

// Name returns the "name" field, or "" when it is missing.
func (f *File) Name() string { return f.str("name") }

// Has reports whether the top level has key.
func (f *File) Has(key string) bool {
	_, ok := f.root.values[key]
	return ok
}

// Version returns the "version" field, or "" when it is missing.
func (f *File) Version() string { return f.str("version") }

func (f *File) str(key string) string {
	var s string
	if raw, ok := f.root.values[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// Deps returns the named dependency group. A missing group is an empty map.
func (f *File) Deps(group string) (map[string]string, error) {
	m := map[string]string{}
	raw, ok := f.root.values[group]
	if !ok {
		return m, nil
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", f.path, group, err)
	}
	return m, nil
}

// SetDep puts name in group with spec and removes it from the other groups,
// as npm does when a package moves between groups.
func (f *File) SetDep(group, name, spec string) error {
	for _, g := range Groups {
		deps, err := f.Deps(g)
		if err != nil {
			return err
		}
		_, had := deps[name]
		switch {
		case g == group:
			deps[name] = spec
		case had:
			delete(deps, name)
		default:
			continue
		}
		f.setGroup(g, deps)
	}
	return nil
}

// setGroup writes deps sorted by name, as npm does, and drops an empty group
// that was not there before.
func (f *File) setGroup(group string, deps map[string]string) {
	_, existed := f.root.values[group]
	if len(deps) == 0 {
		if existed {
			f.root.delete(group)
		}
		return
	}
	names := make([]string, 0, len(deps))
	for n := range deps {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(marshalString(n))
		buf.WriteByte(':')
		buf.Write(marshalString(deps[n]))
	}
	buf.WriteByte('}')
	f.root.set(group, buf.Bytes())
}

// marshalString encodes s without json.Marshal's HTML escaping, which would
// turn a range such as ">=5 <6" into ">=5 <6".
func marshalString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// SetSpec changes the spec of name in group only, where it is already listed.
func (f *File) SetSpec(group, name, spec string) error {
	deps, err := f.Deps(group)
	if err != nil {
		return err
	}
	deps[name] = spec
	f.setGroup(group, deps)
	return nil
}

// RemoveDep removes name from every group, peerDependencies included, as npm
// uninstall does, and returns the groups it was in.
func (f *File) RemoveDep(name string) ([]string, error) {
	var from []string
	for _, g := range append(slices.Clone(Groups), PeerDependencies) {
		deps, err := f.Deps(g)
		if err != nil {
			return nil, err
		}
		if _, ok := deps[name]; ok {
			delete(deps, name)
			f.setGroup(g, deps)
			from = append(from, g)
		}
	}
	return from, nil
}

// GroupOf returns the group that lists name, or "" when none does.
func (f *File) GroupOf(name string) (string, error) {
	for _, g := range Groups {
		deps, err := f.Deps(g)
		if err != nil {
			return "", err
		}
		if _, ok := deps[name]; ok {
			return g, nil
		}
	}
	return "", nil
}

// Bytes returns the file as Write would save it.
func (f *File) Bytes() ([]byte, error) {
	var raw, compact bytes.Buffer
	f.root.writeTo(&raw)
	// Raw values keep the whitespace they were read with; drop it so that
	// Indent lays everything out the same way.
	if err := json.Compact(&compact, raw.Bytes()); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", f.indent); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// Write saves the file with its original indentation and a trailing newline.
func (f *File) Write() error {
	b, err := f.Bytes()
	if err != nil {
		return err
	}
	return fsutil.WriteFile(f.path, b)
}

// object is a JSON object that remembers its key order. Values are kept raw;
// only the top level needs ordering, and nested objects are re-encoded whole.
type object struct {
	keys   []string
	values map[string]json.RawMessage
}

func parseObject(b []byte) (*object, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("top level is not an object")
	}
	o := &object{values: map[string]json.RawMessage{}}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		if _, dup := o.values[key]; !dup {
			o.keys = append(o.keys, key)
		}
		o.values[key] = raw
	}
	return o, nil
}

func (o *object) set(key string, raw json.RawMessage) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = raw
}

func (o *object) delete(key string) {
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o *object) writeTo(buf *bytes.Buffer) {
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(marshalString(k))
		buf.WriteByte(':')
		buf.Write(o.values[k])
	}
	buf.WriteByte('}')
}

// detectIndent returns the whitespace before the first key, defaulting to two
// spaces (npm's default).
func detectIndent(b []byte) string {
	i := bytes.IndexByte(b, '\n')
	if i < 0 {
		return "  "
	}
	rest := b[i+1:]
	n := 0
	for n < len(rest) && (rest[n] == ' ' || rest[n] == '\t') {
		n++
	}
	if n == 0 {
		return "  "
	}
	return string(rest[:n])
}
