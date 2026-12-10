package build

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// sourceMap is a decoded source map (version 3, as esbuild writes it), for
// turning positions in a test bundle back into the test's source.
type sourceMap struct {
	sources []string
	lines   [][]mapping // by generated line, sorted by column
}

type mapping struct {
	col, source, line, srcCol int // 0-based
}

// parseSourceMap decodes the mappings of a source map.
func parseSourceMap(data []byte) (*sourceMap, error) {
	var raw struct {
		Sources  []string `json:"sources"`
		Mappings string   `json:"mappings"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	m := &sourceMap{sources: raw.Sources}
	var source, line, srcCol int
	for _, group := range strings.Split(raw.Mappings, ";") {
		var segs []mapping
		col := 0
		for _, seg := range strings.Split(group, ",") {
			if seg == "" {
				continue
			}
			f, err := decodeVLQ(seg)
			if err != nil {
				return nil, err
			}
			col += f[0]
			if len(f) < 4 {
				continue // a column with no source
			}
			source, line, srcCol = source+f[1], line+f[2], srcCol+f[3]
			segs = append(segs, mapping{col, source, line, srcCol})
		}
		m.lines = append(m.lines, segs)
	}
	return m, nil
}

// lookup returns the source position of a generated one; line and col
// count from 1, as in stack traces.
func (m *sourceMap) lookup(line, col int) (source string, srcLine, srcCol int, ok bool) {
	if line < 1 || line > len(m.lines) {
		return "", 0, 0, false
	}
	segs := m.lines[line-1]
	i := sort.Search(len(segs), func(i int) bool { return segs[i].col > col-1 }) - 1
	if i < 0 || segs[i].source >= len(m.sources) {
		return "", 0, 0, false
	}
	s := segs[i]
	return m.sources[s.source], s.line + 1, s.srcCol + 1, true
}

const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decodeVLQ decodes the base64 VLQ numbers of one mapping segment.
func decodeVLQ(s string) ([]int, error) {
	var out []int
	value, shift := 0, 0
	for i := 0; i < len(s); i++ {
		d := strings.IndexByte(base64Digits, s[i])
		if d < 0 {
			return nil, errors.New("source map: bad mapping")
		}
		value += (d & 31) << shift
		if d&32 != 0 {
			shift += 5
			continue
		}
		n := value >> 1
		if value&1 != 0 {
			n = -n
		}
		out = append(out, n)
		value, shift = 0, 0
	}
	if shift != 0 {
		return nil, errors.New("source map: bad mapping")
	}
	return out, nil
}
