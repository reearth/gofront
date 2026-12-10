package cli

import (
	"slices"
	"testing"
)

func TestSplitDirFlag(t *testing.T) {
	for _, tc := range []struct {
		args, rest []string
		dir        string
	}{
		{nil, nil, "."},
		{[]string{"--noEmit"}, []string{"--noEmit"}, "."},
		{[]string{"-C", "app", "--write"}, []string{"--write"}, "app"},
		{[]string{"--C=app"}, []string{}, "app"},
		{[]string{"src", "-C", "app"}, []string{"src", "-C", "app"}, "."},
	} {
		dir, rest, err := splitDirFlag(tc.args)
		if err != nil || dir != tc.dir || !slices.Equal(rest, tc.rest) {
			t.Errorf("splitDirFlag(%q) = %q, %q, %v", tc.args, dir, rest, err)
		}
	}
	if _, _, err := splitDirFlag([]string{"-C"}); err == nil {
		t.Error("splitDirFlag(-C) should fail")
	}
}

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
