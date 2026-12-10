// The gofront:test module: a small test runner, in the style of Vitest, for
// test files that gofront test runs one per page in headless Chrome. The
// page's inline script (unitPage in unittest.go) defines __gofrontFinish,
// which hands the results to gofront, and __gofrontCall, the binding through
// which userEvent asks gofront for real input.

// The timers as the page has them, for the runner's own waits, which
// vi.useFakeTimers must not stop.
// native keeps the globals themselves, for vi.useRealTimers to put back.
const native = {
  setTimeout: globalThis.setTimeout,
  clearTimeout: globalThis.clearTimeout,
  setInterval: globalThis.setInterval,
  clearInterval: globalThis.clearInterval,
  Date: globalThis.Date,
};
const real = {
  setTimeout: native.setTimeout.bind(globalThis),
  clearTimeout: native.clearTimeout.bind(globalThis),
  Date: native.Date,
};

const root = { name: "", children: [], hooks: hookSet(), mode: "run" };
let current = root;
let running = false;

function hookSet() {
  return { beforeAll: [], afterAll: [], beforeEach: [], afterEach: [] };
}

function addTest(name, fn, timeout, mode) {
  if (running)
    throw new Error(
      "test() was called while tests run: call it at the top of the file or in describe()",
    );
  current.children.push({
    kind: "test",
    name: String(name),
    fn,
    timeout,
    mode,
  });
}

function addSuite(name, fn, mode) {
  if (running)
    throw new Error(
      "describe() was called while tests run: call it at the top of the file or in describe()",
    );
  const suite = {
    kind: "suite",
    name: String(name),
    children: [],
    hooks: hookSet(),
    mode,
    parent: current,
  };
  current.children.push(suite);
  const prev = current;
  current = suite;
  try {
    const r = fn?.();
    if (r && typeof r.then === "function") {
      throw new Error(
        `describe("${name}") returned a promise: its body must define tests synchronously`,
      );
    }
  } finally {
    current = prev;
  }
}

export function test(name, fn, timeout) {
  addTest(name, fn, timeout, "run");
}
test.skip = (name, fn, timeout) => addTest(name, fn, timeout, "skip");
test.only = (name, fn, timeout) => addTest(name, fn, timeout, "only");
test.todo = (name) => addTest(name, undefined, undefined, "skip");
export const it = test;

export function describe(name, fn) {
  addSuite(name, fn, "run");
}
describe.skip = (name, fn) => addSuite(name, fn, "skip");
describe.only = (name, fn) => addSuite(name, fn, "only");

// Hooks take a timeout as tests do, 10 s by default as in Vitest. A function
// that beforeAll or beforeEach returns runs as the matching after hook.
export const beforeAll = (fn, timeout) =>
  current.hooks.beforeAll.push({ fn, timeout });
export const afterAll = (fn, timeout) =>
  current.hooks.afterAll.push({ fn, timeout });
export const beforeEach = (fn, timeout) =>
  current.hooks.beforeEach.push({ fn, timeout });
export const afterEach = (fn, timeout) =>
  current.hooks.afterEach.push({ fn, timeout });

// Libraries such as Testing Library look for global hooks to clean up after
// each test, as they find them under Vitest's globals or Jest.
Object.assign(globalThis, {
  test,
  it,
  describe,
  beforeAll,
  afterAll,
  beforeEach,
  afterEach,
});

// --- running ---

const DEFAULT_TIMEOUT = 5000;
const HOOK_TIMEOUT = 10000;

function hasOnly(node) {
  return node.children?.some(
    (c) => c.mode === "only" || (c.kind === "suite" && hasOnly(c)),
  );
}

function withTimeout(promise, ms, what) {
  let timer;
  return Promise.race([
    promise,
    new Promise((_, reject) => {
      timer = real.setTimeout(
        () => reject(new Error(`${what} timed out after ${ms}ms`)),
        ms,
      );
    }),
  ]).finally(() => real.clearTimeout(timer));
}

async function call(fn, ms, what) {
  // A test can fail from an error nobody awaits (an event handler that
  // throws, a rejected promise); it counts against the test that runs.
  let reject;
  const stray = new Promise((_, r) => {
    reject = r;
  });
  const onError = (e) => {
    e.preventDefault?.();
    reject(e.error ?? new Error(e.message));
  };
  const onRejection = (e) => {
    e.preventDefault();
    reject(e.reason);
  };
  addEventListener("error", onError);
  addEventListener("unhandledrejection", onRejection);
  try {
    return await withTimeout(
      Promise.race([Promise.resolve().then(fn), stray]),
      ms,
      what,
    );
  } finally {
    removeEventListener("error", onError);
    removeEventListener("unhandledrejection", onRejection);
  }
}

function describeError(e) {
  if (e instanceof Error) {
    let s = e.stack || `${e.name}: ${e.message}`;
    if (!s.includes(e.message)) s = `${e.name}: ${e.message}\n${s}`;
    return s;
  }
  return `thrown: ${format(e)}`;
}

// namePattern is gofront test -t: only the tests whose full names (the
// suites' and the test's, joined by spaces) match it run.
let namePattern;

// runs tells whether the test c, under the suites path, runs, in a suite
// that is skipped or marked only as given: with an .only anywhere in the
// file, only the tests marked only, or inside a suite marked only, run.
function runs(c, path, onlyMode, inOnly, skipped) {
  if (skipped || c.mode === "skip") return false;
  const only = inOnly || c.mode === "only";
  const name = [...path, c.name];
  if (c.kind === "suite")
    return c.children.some((d) => runs(d, name, onlyMode, only, false));
  if (namePattern && !namePattern.test(name.join(" "))) return false;
  return !!c.fn && (!onlyMode || only);
}

// hook runs a hook and returns the cleanup function it returned, if any.
async function hook(h, what) {
  const r = await call(h.fn, h.timeout ?? HOOK_TIMEOUT, what);
  return typeof r === "function" ? r : undefined;
}

// runSuite runs a suite's tests into results. eachHooks are the beforeEach
// and afterEach hooks of the enclosing suites (after hooks innermost first,
// as Vitest runs them); failed is the error of an enclosing beforeAll,
// which fails every test inside.
async function runSuite(
  suite,
  path,
  onlyMode,
  inOnly,
  skipped,
  results,
  eachHooks,
  failed,
) {
  const before = [...eachHooks.before, ...suite.hooks.beforeEach];
  const after = [...suite.hooks.afterEach].reverse().concat(eachHooks.after);
  const active = suite.children.some((c) =>
    runs(c, path, onlyMode, inOnly, skipped),
  );
  let failedAll = failed;
  const cleanupAll = [];
  if (active && !failedAll) {
    try {
      for (const h of suite.hooks.beforeAll) {
        const c = await hook(h, "beforeAll");
        if (c) cleanupAll.unshift(c);
      }
    } catch (e) {
      failedAll = describeError(e);
    }
  }
  for (const c of suite.children) {
    const name = [...path, c.name];
    if (c.kind === "suite") {
      await runSuite(
        c,
        name,
        onlyMode,
        inOnly || c.mode === "only",
        skipped || c.mode === "skip",
        results,
        { before, after },
        failedAll,
      );
      continue;
    }
    if (!runs(c, path, onlyMode, inOnly, skipped)) {
      results.push({ name, state: "skip" });
      continue;
    }
    if (failedAll) {
      results.push({
        name,
        state: "fail",
        error: `beforeAll failed: ${failedAll}`,
      });
      continue;
    }
    const start = performance.now();
    const errors = [];
    const cleanup = [];
    try {
      for (const h of before) {
        const f = await hook(h, "beforeEach");
        if (f) cleanup.unshift(f);
      }
      await call(c.fn, c.timeout ?? DEFAULT_TIMEOUT, "test");
    } catch (e) {
      errors.push(describeError(e));
    }
    const afters = [
      ...after.map((h) => [h, "afterEach"]),
      ...cleanup.map((fn) => [{ fn }, "beforeEach cleanup"]),
    ];
    for (const [h, what] of afters) {
      try {
        await hook(h, what);
      } catch (e) {
        errors.push(`${what}: ${describeError(e)}`);
      }
    }
    const ms = Math.round(performance.now() - start);
    results.push(
      errors.length
        ? { name, state: "fail", error: errors.join("\n\n"), ms }
        : { name, state: "pass", ms },
    );
  }
  if (active && !failed) {
    const afters = [
      ...[...suite.hooks.afterAll].reverse(),
      ...cleanupAll.map((fn) => ({ fn })),
    ];
    for (const h of afters) {
      try {
        await hook(h, "afterAll");
      } catch (e) {
        results.push({
          name: [...path, "afterAll"],
          state: "fail",
          error: describeError(e),
        });
      }
    }
  }
}

// __run runs the tests the file defined and hands the results to gofront.
// The bundle's entry calls it after importing the test file.
export async function __run() {
  running = true;
  // From here on, the runtime reports errors itself, in the test they
  // happen in, rather than the page's script (unitPage) ending the file.
  globalThis.__gofrontStarted = true;
  // gofront reads the results so far from here when the file times out.
  const results = [];
  globalThis.__gofrontResults = results;
  if (globalThis.__gofrontNamePattern !== undefined) {
    try {
      namePattern = new RegExp(globalThis.__gofrontNamePattern);
    } catch (e) {
      globalThis.__gofrontFinish({ tests: [], error: `-t: ${e.message}` });
      return;
    }
  }
  const onlyMode = hasOnly(root);
  if (onlyMode && globalThis.__gofrontCI) {
    // As Vitest does in CI: a committed .only would hide the other tests.
    globalThis.__gofrontFinish({
      tests: [],
      error:
        ".only is not allowed when CI is set: it would skip the other tests",
    });
    return;
  }
  try {
    await runSuite(
      root,
      [],
      onlyMode,
      false,
      false,
      results,
      { before: [], after: [] },
      null,
    );
    globalThis.__gofrontFinish({ tests: results });
  } catch (e) {
    globalThis.__gofrontFinish({ tests: results, error: describeError(e) });
  }
}

// --- expect ---

function format(v, depth = 0) {
  if (v?.[asymmetric]) return v.toString();
  if (typeof v === "string") return JSON.stringify(v);
  if (typeof v === "bigint") return `${v}n`;
  if (typeof v === "function") return `[Function ${v.name || "anonymous"}]`;
  if (typeof v === "symbol") return v.toString();
  if (v === null || typeof v !== "object") return String(v);
  if (depth > 3) return Array.isArray(v) ? "[Array]" : "[Object]";
  if (typeof Element !== "undefined" && v instanceof Element) {
    const html = v.outerHTML;
    return html.length > 200 ? `${html.slice(0, 200)}…` : html;
  }
  if (v instanceof Error) return `${v.name}: ${v.message}`;
  if (v instanceof Date) return `Date(${v.toISOString()})`;
  if (v instanceof RegExp) return String(v);
  if (Array.isArray(v))
    return `[${v.map((x) => format(x, depth + 1)).join(", ")}]`;
  if (v instanceof Map)
    return `Map {${[...v].map(([k, x]) => `${format(k, depth + 1)} => ${format(x, depth + 1)}`).join(", ")}}`;
  if (v instanceof Set)
    return `Set {${[...v].map((x) => format(x, depth + 1)).join(", ")}}`;
  const name =
    v.constructor && v.constructor !== Object ? `${v.constructor.name} ` : "";
  const keys = Object.keys(v);
  return `${name}{${keys.map((k) => `${k}: ${format(v[k], depth + 1)}`).join(", ")}}`;
}

const asymmetric = Symbol("gofront.asymmetric");

const tag = (v) => Object.prototype.toString.call(v);

function equals(a, b, strict, seen = new Map()) {
  if (b?.[asymmetric]) return b.match(a);
  if (a?.[asymmetric]) return a.match(b);
  if (Object.is(a, b)) return true;
  if (
    typeof a !== "object" ||
    typeof b !== "object" ||
    a === null ||
    b === null
  )
    return false;
  // Values of different kinds (a Date and {}, a Map and a Set) differ, and
  // errors compare by name and message, which are not own enumerable keys.
  if (tag(a) !== tag(b)) return false;
  if (a instanceof Error && (a.name !== b.name || a.message !== b.message))
    return false;
  if (Array.isArray(a) && a.length !== b.length) return false;
  // seen stops cycles. A pair recorded while trying a Set member that did
  // not match stays recorded; only contrived cyclic values notice.
  if (seen.get(a) === b) return true;
  seen.set(a, b);
  if (strict && Object.getPrototypeOf(a) !== Object.getPrototypeOf(b))
    return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  if (a instanceof Date && b instanceof Date)
    return a.getTime() === b.getTime();
  if (a instanceof RegExp && b instanceof RegExp)
    return String(a) === String(b);
  if (a instanceof Map && b instanceof Map) {
    if (a.size !== b.size) return false;
    for (const [k, v] of a)
      if (!b.has(k) || !equals(v, b.get(k), strict, seen)) return false;
    return true;
  }
  if (a instanceof Set && b instanceof Set) {
    if (a.size !== b.size) return false;
    for (const v of a)
      if (![...b].some((w) => equals(v, w, strict, seen))) return false;
    return true;
  }
  const keys = (o) =>
    Object.keys(o).filter((k) => strict || o[k] !== undefined);
  const ka = keys(a);
  const kb = keys(b);
  if (ka.length !== kb.length) return false;
  for (const k of ka) {
    if (!Object.hasOwn(b, k) || !equals(a[k], b[k], strict, seen)) return false;
  }
  return true;
}

function asym(describe, match) {
  return {
    [asymmetric]: true,
    match,
    toString: () => describe,
    toJSON: () => describe,
  };
}

class AssertionError extends Error {
  constructor(message) {
    super(message);
    this.name = "AssertionError";
  }
}

function isMock(f) {
  return typeof f === "function" && Array.isArray(f.mock?.calls);
}

// matchers are the assertions on actual; with rejected, actual is the
// reason a promise rejected with, which toThrow takes as thrown.
function matchers(actual, not, rejected = false) {
  const assert = (pass, message) => {
    if (pass === not) throw new AssertionError(message(not ? "not " : ""));
  };
  const mock = () => {
    if (!isMock(actual))
      throw new AssertionError(
        `${format(actual)} is not a mock function (vi.fn or vi.spyOn)`,
      );
    return actual.mock;
  };
  const m = {
    toBe: (e) =>
      assert(
        Object.is(actual, e),
        (n) =>
          `expected ${format(actual)} ${n}to be ${format(e)}${!n && equals(actual, e) ? " (equal, but not the same object: use toEqual)" : ""}`,
      ),
    toEqual: (e) =>
      assert(
        equals(actual, e, false),
        (n) => `expected ${format(actual)} ${n}to equal ${format(e)}`,
      ),
    toStrictEqual: (e) =>
      assert(
        equals(actual, e, true),
        (n) => `expected ${format(actual)} ${n}to strictly equal ${format(e)}`,
      ),
    toBeTruthy: () =>
      assert(!!actual, (n) => `expected ${format(actual)} ${n}to be truthy`),
    toBeFalsy: () =>
      assert(!actual, (n) => `expected ${format(actual)} ${n}to be falsy`),
    toBeNull: () =>
      assert(
        actual === null,
        (n) => `expected ${format(actual)} ${n}to be null`,
      ),
    toBeUndefined: () =>
      assert(
        actual === undefined,
        (n) => `expected ${format(actual)} ${n}to be undefined`,
      ),
    toBeDefined: () =>
      assert(
        actual !== undefined,
        (n) => `expected ${format(actual)} ${n}to be defined`,
      ),
    toBeNaN: () =>
      assert(
        Number.isNaN(actual),
        (n) => `expected ${format(actual)} ${n}to be NaN`,
      ),
    toBeGreaterThan: (e) =>
      assert(
        actual > e,
        (n) => `expected ${format(actual)} ${n}to be greater than ${format(e)}`,
      ),
    toBeGreaterThanOrEqual: (e) =>
      assert(
        actual >= e,
        (n) =>
          `expected ${format(actual)} ${n}to be greater than or equal to ${format(e)}`,
      ),
    toBeLessThan: (e) =>
      assert(
        actual < e,
        (n) => `expected ${format(actual)} ${n}to be less than ${format(e)}`,
      ),
    toBeLessThanOrEqual: (e) =>
      assert(
        actual <= e,
        (n) =>
          `expected ${format(actual)} ${n}to be less than or equal to ${format(e)}`,
      ),
    toBeCloseTo: (e, digits = 2) =>
      assert(
        Math.abs(actual - e) < 10 ** -digits / 2,
        (n) =>
          `expected ${format(actual)} ${n}to be close to ${format(e)} (${digits} digits)`,
      ),
    toBeInstanceOf: (c) =>
      assert(
        actual instanceof c,
        (n) => `expected ${format(actual)} ${n}to be an instance of ${c?.name}`,
      ),
    toBeTypeOf: (t) =>
      assert(
        typeof actual === t,
        (n) => `expected ${format(actual)} ${n}to be of type ${t}`,
      ),
    toContain: (e) => {
      const has =
        typeof actual === "string"
          ? actual.includes(e)
          : actual?.classList && typeof e === "string"
            ? actual.classList.contains(e)
            : typeof actual?.contains === "function" && e instanceof Node
              ? actual.contains(e)
              : [...(actual ?? [])].includes(e);
      assert(
        has,
        (n) => `expected ${format(actual)} ${n}to contain ${format(e)}`,
      );
    },
    toContainEqual: (e) =>
      assert(
        [...(actual ?? [])].some((x) => equals(x, e)),
        (n) =>
          `expected ${format(actual)} ${n}to contain an item equal to ${format(e)}`,
      ),
    toHaveLength: (l) =>
      assert(
        actual?.length === l,
        (n) =>
          `expected ${format(actual)} (length ${actual?.length}) ${n}to have length ${l}`,
      ),
    toHaveProperty: (keyPath, ...value) => {
      const keys = Array.isArray(keyPath)
        ? keyPath
        : String(keyPath).split(".");
      let v = actual;
      let has = true;
      for (const k of keys) {
        if (v == null || !(k in Object(v))) {
          has = false;
          break;
        }
        v = v[k];
      }
      const pass = has && (value.length === 0 || equals(v, value[0]));
      assert(
        pass,
        (n) =>
          `expected ${format(actual)} ${n}to have property ${keys.join(".")}${value.length ? ` equal to ${format(value[0])}` : ""}`,
      );
    },
    toMatch: (re) =>
      assert(
        typeof re === "string"
          ? String(actual).includes(re)
          : re.test(String(actual)),
        (n) => `expected ${format(actual)} ${n}to match ${format(re)}`,
      ),
    toMatchObject: (e) =>
      assert(
        matchesObject(actual, e),
        (n) => `expected ${format(actual)} ${n}to match object ${format(e)}`,
      ),
    toThrow: (e) => {
      if (!rejected && typeof actual !== "function")
        throw new AssertionError(
          `expected a function to call, got ${format(actual)}`,
        );
      let thrown = rejected ? actual : undefined;
      let threw = rejected;
      if (!rejected) {
        try {
          actual();
        } catch (x) {
          threw = true;
          thrown = x;
        }
      }
      const message = thrown instanceof Error ? thrown.message : String(thrown);
      const pass =
        threw &&
        (e === undefined ||
          (typeof e === "string"
            ? message.includes(e)
            : e instanceof RegExp
              ? e.test(message)
              : typeof e === "function"
                ? thrown instanceof e
                : equals(thrown, e)));
      assert(
        pass,
        (n) =>
          `expected the function ${n}to throw${e === undefined ? "" : ` ${format(e)}`}${threw ? `, it threw ${format(thrown)}` : ""}`,
      );
    },
    toHaveBeenCalled: () =>
      assert(
        mock().calls.length > 0,
        (n) =>
          `expected the mock ${n}to have been called, it was called ${mock().calls.length} times`,
      ),
    toHaveBeenCalledTimes: (k) =>
      assert(
        mock().calls.length === k,
        (n) =>
          `expected the mock ${n}to have been called ${k} times, it was called ${mock().calls.length} times`,
      ),
    toHaveBeenCalledWith: (...args) =>
      assert(
        mock().calls.some((c) => equals(c, args)),
        (n) =>
          `expected the mock ${n}to have been called with ${format(args)}; its calls: ${format(mock().calls)}`,
      ),
    toHaveBeenLastCalledWith: (...args) =>
      assert(
        mock().calls.length > 0 && equals(mock().calls.at(-1), args),
        (n) =>
          `expected the mock's last call ${n}to have been with ${format(args)}; its calls: ${format(mock().calls)}`,
      ),
    toHaveReturnedWith: (v) =>
      assert(
        mock().results.some((r) => r.type === "return" && equals(r.value, v)),
        (n) => `expected the mock ${n}to have returned ${format(v)}`,
      ),
  };
  m.toThrowError = m.toThrow;
  m.toBeCalled = m.toHaveBeenCalled;
  m.toBeCalledTimes = m.toHaveBeenCalledTimes;
  m.toBeCalledWith = m.toHaveBeenCalledWith;
  return m;
}

function matchesObject(a, e) {
  if (e?.[asymmetric]) return e.match(a);
  if (typeof e !== "object" || e === null) return equals(a, e);
  // Only plain objects and arrays match by subset; a Date, a Map or a class
  // instance must be equal.
  const proto = Object.getPrototypeOf(e);
  if (!Array.isArray(e) && proto !== Object.prototype && proto !== null)
    return equals(a, e);
  if (typeof a !== "object" || a === null) return false;
  if (Array.isArray(e))
    return (
      Array.isArray(a) &&
      a.length === e.length &&
      e.every((x, i) => matchesObject(a[i], x))
    );
  return Object.keys(e).every((k) => k in a && matchesObject(a[k], e[k]));
}

export function expect(actual) {
  const e = matchers(actual, false);
  e.not = matchers(actual, true);
  // settled matches what a promise settles with. As in Vitest, a function
  // is called for the promise.
  const settled = (resolves) => {
    const wrap = (not) =>
      new Proxy(
        {},
        {
          get: (_, key) => {
            if (key === "not" && !not) return wrap(true);
            // Not a thenable: awaiting expect(p).resolves itself does nothing.
            if (key === "then") return undefined;
            return async (...args) => {
              const p = typeof actual === "function" ? actual() : actual;
              let value;
              let ok = true;
              try {
                value = await p;
              } catch (x) {
                value = x;
                ok = false;
              }
              if (resolves && !ok)
                throw new AssertionError(
                  `expected the promise to resolve, it rejected with ${format(value)}`,
                );
              if (!resolves && ok)
                throw new AssertionError(
                  `expected the promise to reject, it resolved with ${format(value)}`,
                );
              const m = matchers(value, not, !resolves);
              if (!(key in m))
                throw new TypeError(`unknown matcher ${String(key)}`);
              return m[key](...args);
            };
          },
        },
      );
    return wrap(false);
  };
  Object.defineProperty(e, "resolves", { get: () => settled(true) });
  Object.defineProperty(e, "rejects", { get: () => settled(false) });
  return e;
}

expect.anything = () => asym("Anything", (v) => v != null);
expect.any = (c) =>
  asym(`Any<${c?.name}>`, (v) => {
    if (c === String) return typeof v === "string" || v instanceof String;
    if (c === Number) return typeof v === "number" || v instanceof Number;
    if (c === Boolean) return typeof v === "boolean" || v instanceof Boolean;
    if (c === Function) return typeof v === "function";
    if (c === Object) return typeof v === "object" && v !== null;
    return v instanceof c;
  });
expect.stringContaining = (s) =>
  asym(
    `StringContaining ${JSON.stringify(s)}`,
    (v) => typeof v === "string" && v.includes(s),
  );
expect.stringMatching = (re) =>
  asym(
    `StringMatching ${re}`,
    (v) => typeof v === "string" && new RegExp(re).test(v),
  );
expect.objectContaining = (o) =>
  asym(
    `ObjectContaining ${format(o)}`,
    (v) =>
      typeof v === "object" &&
      v !== null &&
      Object.keys(o).every((k) => k in v && equals(v[k], o[k])),
  );
expect.arrayContaining = (arr) =>
  asym(
    `ArrayContaining ${format(arr)}`,
    (v) => Array.isArray(v) && arr.every((x) => v.some((y) => equals(y, x))),
  );

// --- vi ---

const spies = new Set();

function fn(impl) {
  let implementation = impl;
  const once = [];
  const mock = { calls: [], results: [], instances: [], lastCall: undefined };
  const f = function (...args) {
    mock.calls.push(args);
    mock.lastCall = args;
    mock.instances.push(this);
    const run = once.length ? once.shift() : implementation;
    try {
      const value = run
        ? new.target
          ? Reflect.construct(run, args, new.target)
          : run.apply(this, args)
        : undefined;
      mock.results.push({ type: "return", value });
      return value;
    } catch (e) {
      mock.results.push({ type: "throw", value: e });
      throw e;
    }
  };
  f.mock = mock;
  f.getMockImplementation = () => implementation;
  f.mockImplementation = (g) => {
    implementation = g;
    return f;
  };
  f.mockImplementationOnce = (g) => {
    once.push(g);
    return f;
  };
  f.mockReturnValue = (v) => f.mockImplementation(() => v);
  f.mockReturnValueOnce = (v) => f.mockImplementationOnce(() => v);
  f.mockResolvedValue = (v) => f.mockImplementation(() => Promise.resolve(v));
  f.mockResolvedValueOnce = (v) =>
    f.mockImplementationOnce(() => Promise.resolve(v));
  f.mockRejectedValue = (v) => f.mockImplementation(() => Promise.reject(v));
  f.mockRejectedValueOnce = (v) =>
    f.mockImplementationOnce(() => Promise.reject(v));
  f.mockClear = () => {
    mock.calls.length = 0;
    mock.results.length = 0;
    mock.instances.length = 0;
    mock.lastCall = undefined;
    return f;
  };
  f.mockReset = () => {
    f.mockClear();
    implementation = impl;
    once.length = 0;
    return f;
  };
  f.mockRestore = () => f.mockReset();
  return f;
}

function spyOn(obj, key) {
  const original = obj[key];
  if (typeof original !== "function")
    throw new TypeError(`vi.spyOn: ${String(key)} is not a function`);
  const own = Object.hasOwn(obj, key);
  const spy = fn(original);
  // Restoring spies on one method by hand goes last first, as
  // restoreAllMocks does; restoring the first one first puts it back.
  spy.mockRestore = () => {
    if (own) obj[key] = original;
    else delete obj[key];
    spies.delete(spy);
  };
  obj[key] = spy;
  spies.add(spy);
  return spy;
}

// --- module mocks ---
//
// gofront moves a test file's vi.mock and vi.hoisted statements into a
// module that runs before the file's imports (see mocks.go). There vi.mock
// is __mock, and __settleMocks then runs every factory, in order. A mocked
// ES module takes its values through __gofrontOnMock; a CommonJS one reads
// them through __gofrontMocked.

const mocks = new Map(); // spec -> { factory, original, value, settled, setters }

export function __mock(spec, factory, original) {
  if (factory !== undefined && typeof factory !== "function")
    throw new Error(
      `vi.mock("${spec}"): the second argument must be a factory function`,
    );
  mocks.set(spec, {
    factory,
    original,
    value: undefined,
    settled: false,
    setters: [],
  });
}

// automock makes a mock of a module without a factory: its functions become
// vi.fn(), the methods of its classes too, and so do those of its plain
// objects (a Wails binding's service, say); other values stay.
function automock(value, seen = new Map(), top = false) {
  if (seen.has(value)) return seen.get(value);
  if (typeof value === "function") {
    const m = fn();
    seen.set(value, m);
    const proto = value.prototype;
    if (proto && Object.getOwnPropertyNames(proto).length > 1) {
      for (const k of Object.getOwnPropertyNames(proto)) {
        const d = Object.getOwnPropertyDescriptor(proto, k);
        if (k !== "constructor" && typeof d.value === "function")
          m.prototype[k] = fn();
      }
    }
    return m;
  }
  if (value === null || typeof value !== "object") return value;
  const proto = Object.getPrototypeOf(value);
  const isModule = value[Symbol.toStringTag] === "Module";
  // The module itself is mocked whatever its prototype: esbuild gives a
  // CommonJS module whose exports are a function one of Function's.
  if (!top && !isModule && proto !== Object.prototype && proto !== null)
    return value;
  const out = {};
  seen.set(value, out);
  for (const k of Object.keys(value)) out[k] = automock(value[k], seen);
  return out;
}

// __settleMocks runs every factory now, in order, where Vitest waits for the
// first import of each: the mocks must be ready before the file's imports
// run, and a bundle cannot stop between them.
export async function __settleMocks() {
  for (const [spec, m] of mocks) {
    const value = m.factory
      ? await m.factory(m.original)
      : automock(await m.original(), new Map(), true);
    if (value === null || typeof value !== "object")
      throw new Error(
        `vi.mock("${spec}"): the factory must return an object of the module's exports`,
      );
    m.value = value;
    m.settled = true;
    for (const set of m.setters) set(value);
  }
}

// registered returns the mock of spec, which a module loaded before the
// mocks module's vi.mock lines ran (through JSX in a factory, say) lacks.
function registered(spec) {
  const m = mocks.get(spec);
  if (!m)
    throw new Error(
      `"${spec}" was loaded before vi.mock("${spec}") ran: a factory or vi.hoisted, or what they load, imports it`,
    );
  return m;
}

globalThis.__gofrontOnMock = (spec, set) => {
  const m = registered(spec);
  if (m.settled) set(m.value);
  else m.setters.push(set);
};

// __gofrontMocked gives the exports of a mocked CommonJS module: the
// factory's default, with the other names added to it, as a CommonJS module
// that exports a function (or an object) and names beside it; without a
// default, the factory's object.
globalThis.__gofrontMocked = (spec) => {
  const m = registered(spec);
  if (!m.settled)
    throw new Error(
      `"${spec}" was loaded before its mock was ready: a factory, or a module one loads, imports it`,
    );
  const value = m.value;
  const d = value.default;
  if (
    !Object.hasOwn(value, "default") ||
    d === null ||
    (typeof d !== "object" && typeof d !== "function")
  )
    return value;
  for (const [k, v] of Object.entries(value))
    if (k !== "default" && !Object.hasOwn(d, k)) d[k] = v;
  return d;
};

function notHoisted(name) {
  return () => {
    throw new Error(
      `vi.${name} works only at the top level of a test file, at the start of a line, where gofront moves it before the imports`,
    );
  };
}

// --- fake timers ---
//
// vi.useFakeTimers replaces setTimeout, setInterval, their clear functions
// and Date, as Vitest does by default, with a clock that moves only when the
// test moves it; the timers behave as @sinonjs/fake-timers', which Vitest
// uses, do. requestAnimationFrame, queueMicrotask and performance stay real
// (userEvent waits on a frame).

let clock = null; // { now, timers: Map id -> timer, nextId }
let fixedDate = null; // vi.setSystemTime without fake timers: Date's now
const MAX_TIMERS = 10000;
// Fake ids start far above the browser's, so that a real id never clears a
// fake timer, nor a fake id a real one.
const FIRST_ID = 1e12;

function nowOf() {
  if (clock) return clock.now;
  return fixedDate ?? real.Date.now();
}

// fakeDate is Date with now() for its time. Its prototype is Date's, so
// instanceof Date holds, though constructor is the real Date.
function fakeDate() {
  function date(...args) {
    if (!new.target) return new real.Date(nowOf()).toString();
    return Reflect.construct(
      real.Date,
      args.length ? args : [nowOf()],
      new.target,
    );
  }
  Object.defineProperty(date, "name", { value: "Date" });
  date.prototype = real.Date.prototype;
  date.now = nowOf;
  date.parse = real.Date.parse;
  date.UTC = real.Date.UTC;
  return date;
}

function addTimer(fn, ms, args, interval) {
  const id = clock.nextId++;
  const delay = Math.max(0, Number(ms) || 0);
  clock.timers.set(id, {
    id,
    fn,
    args,
    at: clock.now + delay,
    interval: interval ? Math.max(1, delay) : 0,
  });
  return id;
}

function clearTimer(id) {
  if (clock?.timers.has(id)) clock.timers.delete(id);
  else if (!(typeof id === "number" && id >= FIRST_ID)) real.clearTimeout(id);
}

function nextTimer(until = Number.POSITIVE_INFINITY) {
  let next;
  for (const t of clock.timers.values())
    if (
      t.at <= until &&
      (!next || t.at < next.at || (t.at === next.at && t.id < next.id))
    )
      next = t;
  return next;
}

function fire(t) {
  clock.now = Math.max(clock.now, t.at);
  if (t.interval) t.at += t.interval;
  else clock.timers.delete(t.id);
  if (typeof t.fn === "function") t.fn(...t.args);
}

function needClock(name) {
  if (!clock)
    throw new Error(
      `vi.${name} needs fake timers: call vi.useFakeTimers() first`,
    );
}

// run fires the timers due by until, one after another, each at its time,
// and leaves the clock at until; with tick, it lets promises settle before
// it looks for timers and after each. A timer that throws does not stop
// the others: the first error is thrown at the end. Only a run to the last
// timer has a limit, for a timer that keeps setting another.
function run(until, name, tick) {
  needClock(name);
  const limit = Number.isFinite(until) ? Number.POSITIVE_INFINITY : MAX_TIMERS;
  let error;
  let n = 0;
  const step = () => {
    if (n++ >= limit)
      throw new Error(
        `vi.${name}: aborted after ${MAX_TIMERS} timers, assuming a timer loop`,
      );
    const t = nextTimer(until);
    if (!t) return false;
    try {
      fire(t);
    } catch (e) {
      error ??= { e };
    }
    return true;
  };
  const end = () => {
    if (Number.isFinite(until)) clock.now = Math.max(clock.now, until);
    if (error) throw error.e;
  };
  if (!tick) {
    while (step());
    return end();
  }
  const macrotask = () => new Promise((r) => real.setTimeout(r));
  return (async () => {
    await macrotask();
    while (step()) await macrotask();
    end();
  })();
}

const timers = {
  useFakeTimers(options = {}) {
    const start = options.now ?? fixedDate ?? real.Date.now();
    clock = { now: Number(start), timers: new Map(), nextId: FIRST_ID };
    globalThis.setTimeout = (fn, ms, ...args) => addTimer(fn, ms, args, false);
    globalThis.setInterval = (fn, ms, ...args) => addTimer(fn, ms, args, true);
    globalThis.clearTimeout = globalThis.clearInterval = clearTimer;
    globalThis.Date = fakeDate();
    return vi;
  },
  useRealTimers() {
    clock = null;
    fixedDate = null;
    Object.assign(globalThis, native);
    return vi;
  },
  isFakeTimers: () => !!clock,
  advanceTimersByTime(ms) {
    needClock("advanceTimersByTime");
    run(clock.now + ms, "advanceTimersByTime", false);
    return vi;
  },
  async advanceTimersByTimeAsync(ms) {
    needClock("advanceTimersByTimeAsync");
    await run(clock.now + ms, "advanceTimersByTimeAsync", true);
    return vi;
  },
  advanceTimersToNextTimer(steps = 1) {
    needClock("advanceTimersToNextTimer");
    for (let i = 0; i < steps; i++) {
      const t = nextTimer();
      if (!t) break;
      run(t.at, "advanceTimersToNextTimer", false);
    }
    return vi;
  },
  runAllTimers() {
    run(Number.POSITIVE_INFINITY, "runAllTimers", false);
    return vi;
  },
  async runAllTimersAsync() {
    await run(Number.POSITIVE_INFINITY, "runAllTimersAsync", true);
    return vi;
  },
  // runOnlyPendingTimers moves the clock to the last timer there is now,
  // firing what comes due on the way, but not the timers set later on.
  runOnlyPendingTimers() {
    needClock("runOnlyPendingTimers");
    let last = clock.now;
    for (const t of clock.timers.values()) last = Math.max(last, t.at);
    run(last, "runOnlyPendingTimers", false);
    return vi;
  },
  clearAllTimers() {
    clock?.timers.clear();
    return vi;
  },
  getTimerCount: () => clock?.timers.size ?? 0,
  // setSystemTime moves Date's clock without firing timers, which stay as
  // far off as they were; without fake timers, it makes Date stand at it.
  setSystemTime(time) {
    const t = new real.Date(
      time instanceof real.Date ? time.getTime() : time,
    ).getTime();
    if (clock) {
      const shift = t - clock.now;
      for (const timer of clock.timers.values()) timer.at += shift;
      clock.now = t;
    } else {
      fixedDate = t;
      globalThis.Date = fakeDate();
    }
    return vi;
  },
  getMockedSystemTime() {
    if (clock) return new real.Date(clock.now);
    return fixedDate === null ? null : new real.Date(fixedDate);
  },
  getRealSystemTime: () => real.Date.now(),
};

export const vi = {
  ...timers,
  fn,
  spyOn,
  isMockFunction: isMock,
  // mock and hoisted are taken out of the file before it runs; calls left
  // in it are not at its top level.
  mock: notHoisted("mock"),
  hoisted: (f) => f(),
  // mocked only gives a value the types of a mock.
  mocked: (v) => v,
  // restoreAllMocks undoes the spies, the last first, so that a spy on a
  // spy gives back the original.
  restoreAllMocks() {
    for (const s of [...spies].reverse()) s.mockRestore();
  },
  // waitFor retries fn until it does not throw (or its promise resolves),
  // for what happens after a render or a fetch.
  async waitFor(f, options = {}) {
    const { timeout = 1000, interval = 50 } =
      typeof options === "number" ? { timeout: options } : options;
    const end = performance.now() + timeout;
    for (;;) {
      try {
        return await f();
      } catch (e) {
        if (performance.now() > end) throw e;
        // As in Vitest, with fake timers the wait moves them on too.
        if (clock) vi.advanceTimersByTime(interval);
        await new Promise((r) => real.setTimeout(r, interval));
      }
    }
  },
};

// --- userEvent: real input through Chrome DevTools Protocol ---

let nextCall = 0;
const pending = new Map();
globalThis.__gofrontReply = (id, error) => {
  const p = pending.get(id);
  pending.delete(id);
  if (error) p?.reject(new Error(error));
  else p?.resolve();
};

// keyNames are the {Name} keys of userEvent.type and keyboard, as in
// Testing Library, written as the characters chromedp's kb package sends as
// those keys.
const keyNames = {
  enter: "\r",
  tab: "\t",
  backspace: "\b",
  escape: "\u001b",
  delete: "\u007f",
  space: " ",
  arrowdown: "\u0301",
  arrowleft: "\u0302",
  arrowright: "\u0303",
  arrowup: "\u0304",
  end: "\u0305",
  home: "\u0306",
  pagedown: "\u0307",
  pageup: "\u0308",
};

function keys(text) {
  return String(text).replace(/\{\{|\{([^}]*)\}/g, (m, name) => {
    if (m === "{{") return "{";
    const k = keyNames[name.toLowerCase()];
    if (k === undefined)
      throw new Error(
        `userEvent: unknown key {${name}}; known: ${Object.keys(keyNames).join(", ")}`,
      );
    return k;
  });
}

// input asks gofront for one action. Actions started together (with
// Promise.all) are not queued, and their events can interleave.
function input(op, args) {
  const id = ++nextCall;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    globalThis.__gofrontCall(JSON.stringify({ id, op, ...args }));
  });
}

function center(el) {
  if (!(el instanceof Element))
    throw new TypeError(`userEvent: ${format(el)} is not an element`);
  el.scrollIntoView({ block: "center", inline: "center" });
  const r = el.getBoundingClientRect();
  if (r.width === 0 && r.height === 0)
    throw new Error(`userEvent: ${format(el)} is not visible`);
  return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
}

// Each action waits a frame after the input, so that what it causes (a
// React render, say) has happened when it returns.
const settle = () =>
  new Promise((r) => requestAnimationFrame(() => real.setTimeout(r)));

// asUser runs an action with React's act() environment off, as
// vitest-browser-react does: Testing Library turns it on, and React would
// then warn about every update that real input causes outside act().
async function asUser(action) {
  const prev = globalThis.IS_REACT_ACT_ENVIRONMENT;
  globalThis.IS_REACT_ACT_ENVIRONMENT = false;
  try {
    await action();
    await settle();
  } finally {
    globalThis.IS_REACT_ACT_ENVIRONMENT = prev;
  }
}

export const userEvent = {
  click: (el) => asUser(() => input("click", center(el))),
  dblClick: (el) => asUser(() => input("dblclick", center(el))),
  hover: (el) => asUser(() => input("hover", center(el))),
  // type clicks el and types text into it, key by key, after its text.
  type: (el, text) =>
    asUser(async () => {
      await input("click", center(el));
      // Type after what the field holds, wherever the click put the caret.
      if (
        typeof el.setSelectionRange === "function" &&
        typeof el.value === "string"
      ) {
        try {
          el.setSelectionRange(el.value.length, el.value.length);
        } catch {
          // Inputs such as type="number" have no selection.
        }
      }
      await input("keys", { text: keys(text) });
    }),
  // clear selects the text of an input, textarea or editable element and
  // deletes it.
  clear: (el) =>
    asUser(async () => {
      await input("click", center(el));
      if (typeof el.select === "function") el.select();
      else {
        const range = document.createRange();
        range.selectNodeContents(el);
        getSelection().removeAllRanges();
        getSelection().addRange(range);
      }
      await input("keys", { text: "\b" });
    }),
  // keyboard types text into whatever has the focus.
  keyboard: (text) => asUser(() => input("keys", { text: keys(text) })),
};
