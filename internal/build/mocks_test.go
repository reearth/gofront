package build

import (
	"slices"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

func TestSplitMocks(t *testing.T) {
	src := `import { expect, test, vi } from "gofront:test";
import { show } from "./view";

const {
  calls,
  n: count,
} = vi.hoisted(() => ({ calls: [] as string[], n: 1 }));
const re: RegExp = /can't "(/;
// vi.mock("./commented")
/*
vi.mock("./block-comment");
*/
const tpl = ` + "`" + `
vi.mock("./in-a-template");
` + "`" + `;
vi.mock("./api", async (importOriginal) => {
  const real = await importOriginal();
  return { ...real, load: vi.fn(() => ` + "`a ${calls.length} )`" + `), View: () => <p>Don't {"}"}</p> };
});
vi.mock('@scope/pkg');

test("x", () => {
  vi.mock("./not-top-level");
});
`
	m, err := splitMocks(src, api.LoaderTSX)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"./api", "@scope/pkg"}; !slices.Equal(m.specs, want) {
		t.Errorf("specs = %q, want %q", m.specs, want)
	}
	if want := []string{"calls", "count"}; !slices.Equal(m.names, want) {
		t.Errorf("names = %q, want %q", m.names, want)
	}
	if strings.Count(m.rewrite, "\n") != strings.Count(src, "\n") || strings.Count(m.module, "\n") != strings.Count(src, "\n") {
		t.Error("the line count changed")
	}
	for _, gone := range []string{`vi.mock("./api"`, "vi.hoisted", "n: count", "vi.mock('@scope/pkg')"} {
		if strings.Contains(m.rewrite, gone) {
			t.Errorf("rewrite still has %s", gone)
		}
	}
	for _, kept := range []string{`vi.mock("./commented")`, `vi.mock("./block-comment")`, `vi.mock("./in-a-template")`, `/can't "(/`, `vi.mock("./not-top-level")`} {
		if !strings.Contains(m.rewrite, kept) {
			t.Errorf("rewrite lost %s", kept)
		}
	}
	mod := strings.Split(m.module, "\n")
	if mod[3] != "export const {" || mod[19] != "vi.mock('@scope/pkg');" {
		t.Errorf("module = %q", m.module)
	}
	if !parses(m.rewrite, api.LoaderTSX) || !parses(m.module, api.LoaderTSX) {
		t.Error("the parts do not parse")
	}

	if m, err := splitMocks(`import { test } from "gofront:test";`, api.LoaderTS); err != nil || m != nil {
		t.Errorf("a file without mocks gave %v, %v", m, err)
	}
	if m, err := splitMocks("const s = `it's\nvi.mocked`;\n", api.LoaderTS); err != nil || m != nil {
		t.Errorf("vi.mocked gave %v, %v", m, err)
	}
	for _, bad := range []string{
		`vi.mock(path, () => ({}));`,
		`const [a, [b]] = vi.hoisted(() => [1, [2]]);`,
		`let x = vi.hoisted(() => 1);`,
		"vi.mock(\"./x\", () => {\n",
	} {
		if _, err := splitMocks(bad, api.LoaderTS); err == nil {
			t.Errorf("splitMocks(%q) gave no error", bad)
		}
	}
}

func TestHoistedNames(t *testing.T) {
	for stmt, want := range map[string][]string{
		"const x = vi.hoisted(() => 1);":                         {"x"},
		"const x: number = vi.hoisted(() => 1);":                 {"x"},
		"export const { a, b: c, d = 1, ...e } = vi.hoisted(f);": {"a", "c", "d", "e"},
		"const [a, , b] = vi.hoisted(f);":                        {"a", "b"},
		"const x =\n  await vi.hoisted(async () => 1);":          {"x"},
		"const x = vi.hoisted<number>(() => 1);":                 {"x"},
		"const f: () => void = vi.hoisted(() => () => {});":      {"f"},
	} {
		got, err := hoistedNames(stmt)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("hoistedNames(%q) = %q, %v; want %q", stmt, got, err, want)
		}
	}
	if _, err := hoistedNames("const x = 1 + vi.hoisted(f);"); err == nil {
		t.Error("a hoisted call inside an expression gave no error")
	}
}
