package build

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eukarya-inc/gofront/internal/chrome"
)

func TestFindUnitTests(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{
		"src/a.test.ts", "src/b/c.spec.tsx", "src/d.ts", "src/e.test.js",
		"node_modules/x/y.test.ts", "dist/z.test.js", ".cache/w.test.ts", "src/f.test.ts.snap",
	} {
		writeFile(t, filepath.Join(dir, f), "")
	}
	got, err := FindUnitTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"src/a.test.ts", "src/b/c.spec.tsx", "src/e.test.js"}
	if !slices.Equal(got, want) {
		t.Errorf("FindUnitTests = %q, want %q", got, want)
	}
}

func TestRunUnitTests(t *testing.T) {
	if chrome.Find() == "" {
		t.Skip("Chrome not found")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src/lib.ts"), `export const add = (a: number, b: number) => a + b;`)
	writeFile(t, filepath.Join(dir, "src/style.css"), `.big { font-size: 40px; }`)
	writeFile(t, filepath.Join(dir, "src/pass.test.ts"), `
import { afterAll, beforeEach, describe, expect, test, userEvent, vi } from "gofront:test";
import { add } from "./lib";
import "./style.css";

const order: string[] = [];
beforeEach(() => {
  order.push("each");
  return () => { order.push("cleanup"); };
});

describe("math", () => {
  test("adds", () => {
    expect(add(1, 2)).toBe(3);
    expect({ a: [1, { b: 2 }] }).toEqual({ a: [1, { b: 2 }] });
    expect([1, 2, 3]).toContain(2);
    expect(() => { throw new Error("boom"); }).toThrow(/bo+m/);
    expect({ a: 1, b: 2 }).toMatchObject({ a: expect.any(Number) });
    expect(1).not.toBe(2);
  });
  test("awaits", async () => {
    await expect(Promise.resolve(4)).resolves.toBe(4);
    await expect(Promise.resolve(4)).resolves.not.toBe(5);
    await expect(Promise.reject(new Error("no"))).rejects.toThrow("no");
    await expect(Promise.reject(new Error("no"))).rejects.not.toThrow("yes");
  });
  test("tells kinds apart", () => {
    expect(new Error("a")).not.toEqual(new Error("b"));
    expect(() => { throw new Error("a"); }).not.toThrow(new Error("b"));
    expect(new Date(1)).not.toEqual({});
    expect([1, undefined]).not.toEqual([1]);
    expect({ d: new Date(2) }).not.toMatchObject({ d: new Date(1) });
    expect({ a: { b: 1, c: 2 } }).not.toEqual(expect.objectContaining({ a: { b: 1 } }));
  });
  test.skip("skipped", () => { throw new Error("ran"); });
});

test("mocks", () => {
  const f = vi.fn((x: number) => x * 2);
  expect(f(2)).toBe(4);
  expect(f).toHaveBeenCalledWith(2);
  const spy = vi.spyOn(Math, "random").mockReturnValue(0.5);
  expect(Math.random()).toBe(0.5);
  spy.mockRestore();
  expect(vi.isMockFunction(Math.random)).toBe(false);
  const original = Math.max;
  vi.spyOn(Math, "max");
  vi.spyOn(Math, "max").mockReturnValue(-1);
  expect(Math.max(1, 2)).toBe(-1);
  vi.restoreAllMocks();
  expect(Math.max).toBe(original);
});

test("real input and CSS", async () => {
  const button = document.createElement("button");
  button.className = "big";
  button.textContent = "go";
  let clicks = 0;
  button.addEventListener("click", (e) => { if (e.isTrusted) clicks++; });
  document.body.append(button);
  expect(getComputedStyle(button).fontSize).toBe("40px");
  await userEvent.click(button);
  await userEvent.dblClick(button);
  expect(clicks).toBe(3);
  const input = document.createElement("input");
  input.value = "a";
  document.body.append(input);
  await userEvent.type(input, "bc{ArrowLeft}{Backspace}{{");
  expect(input.value).toBe("a{c");
  await userEvent.clear(input);
  expect(input.value).toBe("");
});

afterAll(() => {
  expect(order).toEqual(Array(5).fill(["each", "cleanup"]).flat());
});
`)
	writeFile(t, filepath.Join(dir, "src/fail.test.ts"), `
import { describe, expect, test } from "gofront:test";
describe("outer", () => {
  test("compares", () => {
    console.log("value %s", "x", { n: 1 });
    expect({ a: 1 }).toEqual({ a: 2 });
  });
  test("stray error", async () => {
    setTimeout(() => { throw new Error("from a timer"); });
    await new Promise((r) => setTimeout(r, 50));
  });
  test("slow", () => new Promise(() => {}), 100);
});
`)
	writeFile(t, filepath.Join(dir, "src/only.test.ts"), `
import { describe, test } from "gofront:test";
test("not this", () => { throw new Error("ran"); });
test.only("this", () => {});
describe.only("these", () => { test("one", () => {}); });
`)
	writeFile(t, filepath.Join(dir, "src/throws.test.ts"), `
throw new Error("broken at load");
`)
	writeFile(t, filepath.Join(dir, "src/hooks.test.ts"), `
import { afterEach, beforeAll, describe, expect, test } from "gofront:test";
const log: string[] = [];
afterEach(() => { log.push("outer"); });
describe("inner", () => {
  afterEach(() => { log.push("first"); });
  afterEach(() => { log.push("second"); });
  test("runs", () => { window.alert("hi"); });
  test("after hooks ran innermost and last first", () => {
    expect(log).toEqual(["second", "first", "outer"]);
  });
});
describe("broken setup", () => {
  beforeAll(() => { throw new Error("no db"); });
  describe("nested", () => {
    test("fails too", () => {});
  });
});
`)
	// As in the templates: ES modules, which change how a default import
	// of a mock reads.
	writeFile(t, filepath.Join(dir, "package.json"), `{"type": "module"}`)
	writeFile(t, filepath.Join(dir, "src/api.ts"), `
export async function load() { return "real"; }
export const name = "real";
export const Service = { greet: (n: string) => "hello " + n };
export default function hello() { return "hi"; }
`)
	writeFile(t, filepath.Join(dir, "node_modules/cjsfn/package.json"), `{"name": "cjsfn"}`)
	writeFile(t, filepath.Join(dir, "node_modules/cjsfn/index.js"), `module.exports = function () { return "real"; }; module.exports.extra = "x";`)
	writeFile(t, filepath.Join(dir, "src/cjs.test.ts"), `
import { expect, test, vi } from "gofront:test";
import cjsfn from "cjsfn";
vi.mock("cjsfn", () => ({ default: vi.fn(() => "mock"), extra: "y" }));
test("a CommonJS function", () => {
  expect(cjsfn()).toBe("mock");
  expect((cjsfn as unknown as { extra: string }).extra).toBe("y");
});
`)
	writeFile(t, filepath.Join(dir, "src/cjsauto.test.ts"), `
import { expect, test, vi } from "gofront:test";
import cjsfn from "cjsfn";
vi.mock("cjsfn");
test("an automatic CommonJS function", () => {
  expect(vi.isMockFunction(cjsfn)).toBe(true);
  expect(cjsfn()).toBe(undefined);
});
`)
	writeFile(t, filepath.Join(dir, "src/view.ts"), `
import hello, { load, name, Service } from "./api";
export async function show() { return (await load()) + " " + name + " " + hello() + " " + Service.greet("x"); }
`)
	// The test file keeps its tsconfig settings: JSX goes to tinyjsx.
	writeFile(t, filepath.Join(dir, "tsconfig.json"), `{"compilerOptions": {"jsx": "react-jsx", "jsxImportSource": "tinyjsx"}}`)
	writeFile(t, filepath.Join(dir, "node_modules/tinyjsx/jsx-runtime.js"), `export const jsx = (t) => t; export const jsxs = jsx;`)
	writeFile(t, filepath.Join(dir, "src/mock.test.tsx"), `
import { expect, test, vi } from "gofront:test";
import { load } from "./api";
import { show } from "./view";

const re = /can't "[(]/;
const {
  calls,
} = vi.hoisted(() => ({ calls: [] as string[] }));

vi.mock("./api", async (importOriginal) => {
  const real = await importOriginal<typeof import("./api")>();
  return {
    ...real,
    default: () => "mocked hi",
    load: vi.fn(async () => {
      calls.push("load");
      return "mock";
    }),
  };
});

test("the app's modules see the mock", async () => {
  expect(re.test("can't \"(")).toBe(true);
  expect(<b>Don't</b>).toBe("b");
  expect(await show()).toBe("mock real mocked hi hello x");
  expect(calls).toEqual(["load"]);
  vi.mocked(load).mockResolvedValue("again");
  expect(await show()).toBe("again real mocked hi hello x");
});
`)
	writeFile(t, filepath.Join(dir, "src/automock.test.ts"), `
import { expect, test, vi } from "gofront:test";
import { show } from "./view";
import hello, { load, Service } from "./api";
vi.mock("./api");
test("functions become mocks", async () => {
  expect(vi.isMockFunction(load)).toBe(true);
  vi.mocked(hello).mockReturnValue("mocked");
  vi.mocked(Service.greet).mockReturnValue("greeted");
  expect(await show()).toBe("undefined real mocked greeted");
});
`)
	writeFile(t, filepath.Join(dir, "src/other.spec.ts"), `import { test } from "@playwright/test"; test("x", async () => {});`)
	files, err := FindUnitTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	res, err := RunUnitTests(context.Background(), UnitOptions{Dir: dir, Files: files, Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	t.Log(got)
	if res.Passed != 13 || res.Failed != 4 || res.Skipped != 2 || res.FailedFiles != 2 {
		t.Errorf("result = %+v, want 13 passed, 4 failed, 2 skipped, 2 failed files", *res)
	}
	for _, want := range []string{
		"ok   src/pass.test.ts (5 tests, 1 skipped)",
		"ok   src/mock.test.tsx (1 test)",
		"ok   src/automock.test.ts (1 test)",
		"ok   src/cjs.test.ts (1 test)",
		"ok   src/cjsauto.test.ts (1 test)",
		"✗ broken setup > nested > fails too",
		"beforeAll failed: Error: no db",
		"alert dialog dismissed: hi",
		"FAIL src/other.spec.ts",
		"build: ",
		"FAIL src/fail.test.ts",
		"✗ outer > compares",
		"expected {a: 1} to equal {a: 2}",
		"  at src/fail.test.ts:6:22",
		"  at src/throws.test.ts:2:7",
		"from a timer",
		"test timed out after 100ms",
		"value x {n: 1}",
		"ok   src/only.test.ts (2 tests, 1 skipped)",
		"FAIL src/throws.test.ts",
		"broken at load",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(got, "/assets/t") {
		t.Error("output has stack frames of the bundle")
	}
}

func TestRunUnitTestsOnlyInCI(t *testing.T) {
	if chrome.Find() == "" {
		t.Skip("Chrome not found")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.test.ts"), `import { test } from "gofront:test"; test.only("x", () => {});`)
	var out strings.Builder
	res, err := RunUnitTests(context.Background(), UnitOptions{Dir: dir, Files: []string{"a.test.ts"}, Stdout: &out, CI: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.OK() || !strings.Contains(out.String(), ".only is not allowed") {
		t.Errorf("a file with .only passed in CI:\n%s", out.String())
	}
}

func TestRunUnitTestsNamePattern(t *testing.T) {
	if chrome.Find() == "" {
		t.Skip("Chrome not found")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.test.ts"), `
import { describe, expect, test } from "gofront:test";
describe("cart", () => {
  test("adds </script> items", () => {});
  test("removes items", () => { expect(1).toBe(2); });
});
test("adds users", () => {});
`)
	var out strings.Builder
	res, err := RunUnitTests(context.Background(), UnitOptions{Dir: dir, Files: []string{"a.test.ts"}, Stdout: &out, NamePattern: "^cart adds </script>"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed != 1 || res.Failed != 0 || res.Skipped != 2 {
		t.Errorf("result = %+v, want 1 passed, 2 skipped:\n%s", *res, out.String())
	}
}

func TestRunUnitTestsFakeTimers(t *testing.T) {
	if chrome.Find() == "" {
		t.Skip("Chrome not found")
	}
	src, err := os.ReadFile("testdata/timers.test.ts")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "timers.test.ts"), string(src))
	var out strings.Builder
	res, err := RunUnitTests(context.Background(), UnitOptions{Dir: dir, Files: []string{"timers.test.ts"}, Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK() || res.Passed != 10 {
		t.Errorf("result = %+v:\n%s", *res, out.String())
	}
}

func TestSourceMap(t *testing.T) {
	// "AAAA;AACA,IAAI" maps line 1 col 0 to 1:0, and on line 2, col 0 to
	// 2:0 and col 4 to 2:4, all in the first source.
	m, err := parseSourceMap([]byte(`{"version":3,"sources":["../../src/a.ts"],"mappings":"AAAA;AACA,IAAI"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ line, col, wantLine, wantCol int }{{1, 1, 1, 1}, {2, 3, 2, 1}, {2, 9, 2, 5}} {
		src, l, col, ok := m.lookup(c.line, c.col)
		if !ok || src != "../../src/a.ts" || l != c.wantLine || col != c.wantCol {
			t.Errorf("lookup(%d, %d) = %s %d:%d %v", c.line, c.col, src, l, col, ok)
		}
	}
	if _, _, _, ok := m.lookup(3, 1); ok {
		t.Error("a line past the map was found")
	}
}

func TestWithLocation(t *testing.T) {
	in := "Error: first\n    at a (x:1:1)\n\nafterEach: Error: second\n  two lines\n    at b (x:2:2)"
	locate := func(frames string) string {
		if strings.Contains(frames, "(x:1:1)") {
			return "src/a.ts:1:1"
		}
		return ""
	}
	want := "Error: first\n  at src/a.ts:1:1\n\nafterEach: Error: second\n  two lines"
	if got := withLocation(in, locate); got != want {
		t.Errorf("withLocation = %q, want %q", got, want)
	}
}

func TestTrimStack(t *testing.T) {
	in := "Error: needs\n  at least 3 items\n    at f (http://127.0.0.1:1/assets/t0.js:10:5)\n    at http://127.0.0.1:1/assets/t0.js:2:1\n    at new Promise (<anonymous>)"
	if got, want := trimStack(in), "Error: needs\n  at least 3 items"; got != want {
		t.Errorf("trimStack = %q, want %q", got, want)
	}
}

func TestWriteTestTypes(t *testing.T) {
	dir := t.TempDir()
	if err := WriteTestTypes(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err == nil {
		t.Error("WriteTestTypes made node_modules")
	}
	writeFile(t, filepath.Join(dir, "node_modules/.package-lock.json"), "{}")
	if err := WriteTestTypes(dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "node_modules/@types/gofront__test/index.d.ts"))
	if err != nil || !strings.Contains(string(got), `declare module "gofront:test"`) {
		t.Errorf("index.d.ts = %.80q, %v", got, err)
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}
