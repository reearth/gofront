package cli

import "testing"

func TestSaveSpec(t *testing.T) {
	for _, tc := range []struct {
		spec  string
		exact bool
		want  string
	}{
		{"", false, "^19.1.0"},
		{"latest", false, "^19.1.0"},
		{"19.1.0", false, "^19.1.0"},
		{"19", false, "^19.1.0"},
		{"^19", false, "^19.1.0"},
		{"*", false, "^19.1.0"},
		{"~19.1", false, "~19.1"},
		{">=18 <20", false, ">=18 <20"},
		{"", true, "19.1.0"},
		{"npm:real@^19", false, "npm:real@^19.1.0"},
	} {
		if got := saveSpec(tc.spec, "19.1.0", tc.exact); got != tc.want {
			t.Errorf("saveSpec(%q, exact=%v) = %q, want %q", tc.spec, tc.exact, got, tc.want)
		}
	}
}
