# gofront

**Ship React apps with nothing but Go.**

The whole frontend toolchain in one `go tool` command. No Node.js, no npm: if you have Go,
you have everything.

| Instead of | Run |
| --- | --- |
| `npm install`, `npm add` | `go tool gofront install`, `go tool gofront add` |
| `vite dev`, `vite build` | `go tool gofront dev`, `go tool gofront build` |
| `tsc --noEmit` | `go tool gofront check` |
| ESLint and Prettier | `go tool gofront lint`, `go tool gofront fmt` |
| Vitest (browser mode) | `go tool gofront test` |
| `wrangler dev`, `wrangler deploy` | `go tool gofront dev --worker .`, `go tool gofront deploy` |

It installs from the npm registry into an npm-compatible `package-lock.json`, bundles with
esbuild, type-checks with TypeScript 7 and lints with Biome, all driven from Go. The page can
ship as a static site, inside your Go binary, in a Wails desktop app, or on Cloudflare Workers.

> Status: early development. Commands and flags may still change. `deploy` to Cloudflare
> Workers is new and has not yet been tried against a real account.

## Start a project

```sh
go run github.com/reearth/gofront/cmd/gofront@latest init myapp
cd myapp
go tool gofront dev
```

`init` writes a React + TypeScript app, makes gofront a Go tool of the
project (`go mod init` if needed, then `go get -tool`), and installs the npm
packages. `dev` serves it at http://localhost:5173/ and reloads the page when
you save.

`init --template fullstack` writes a Go API with the page embedded in its
binary instead (see [below](#a-go-server-with-the-frontend-inside)); develop
it with `go tool gofront dev --go . --proxy /api`. `init --template wails`
writes a desktop app (see [below](#desktop-apps-with-wails)), and
`init --template workers` a page with a Go API on Cloudflare Workers (see
[below](#cloudflare-workers)).

While this repository is private, Go needs `GOPRIVATE=github.com/reearth/*`
(and git access to the repository) to fetch it.

To add gofront to an existing project instead:

```sh
go get -tool github.com/reearth/gofront/cmd/gofront
go tool gofront add react react-dom
go tool gofront add -D typescript @types/react @types/react-dom @biomejs/biome
```

The project follows Vite's layout: `index.html` at the root loads
`<script type="module" src="/src/main.tsx">`, files in `public/` are copied
as they are, and the output goes to `dist/`.

## Commands

| Command | What it does |
| --- | --- |
| `gofront init [--template react\|fullstack\|wails\|workers] [--module path] [--no-install] [dir]` | Write a new project into `dir` (default: the current directory), add gofront to its `go.mod` and install packages. `fullstack` adds a Go server that embeds the page, with an API test, an end-to-end test and a Dockerfile. `wails` writes a Wails desktop app with the page in `frontend/`. `workers` adds a Go Worker for Cloudflare and `wrangler.jsonc`. An existing `README.md` or `.gitignore` is kept; any other file in the way stops it |
| `gofront dev [--port 5173] [--strict-port] [--host localhost] [--base /] [--proxy /api=:8080]... [--go pkg \| --worker pkg]` | Serve the app from memory, rebuilding on change and reloading open pages. Build errors show over the page; unknown paths without an extension get the app, for client-side routing. `--proxy` forwards a path and everything below it, unchanged and with the same `Host`, to another server such as your Go API. `--go .` builds and runs that Go server itself, with `$PORT` set, and rebuilds and restarts it when its Go files change; a `--proxy /api` without a target goes to it. `--worker .` does the same with a [Cloudflare Worker](#cloudflare-workers) in workerd, and routes requests as Cloudflare does instead of giving unknown paths the app. Under `wails3 dev`, the port comes from `WAILS_VITE_PORT` |
| `gofront add [-D \| -O] [-E] <pkg>[@<range or tag>]...` | Add packages to `package.json`, update the lock, install |
| `gofront remove <pkg>...` | Remove packages from `package.json` (`peerDependencies` included), the lock and `node_modules/` |
| `gofront update [--latest] [pkg...]` | Move the named packages (all without names) to the newest versions their ranges allow. `--latest` goes beyond the range and saves `^<latest>` in `package.json` (`peerDependencies` keep their ranges) |
| `gofront install [--frozen]` | Install from `package-lock.json`, resolving it first if `package.json` changed. `--frozen` fails instead (for CI) |
| `gofront build [--base /repo/] [--spa-fallback] [--outdir dist] [--target static\|web]` | Bundle into `dist/` with hashed file names. `--target web` is for embedding in a Go program (see below) |
| `gofront check [tsc args]` | Type-check with TypeScript 7 (`typescript@7` or later in devDependencies) |
| `gofront lint [biome args]` | Run `biome check`: lint rules, formatting and import order, without writing. `--write` applies safe fixes |
| `gofront fmt [biome args]` | Format and sort imports in place (`biome check --write --linter-enabled=false`) |
| `gofront deploy [--worker pkg] [--dry-run]` | Build the page and the Go Worker and deploy both to [Cloudflare Workers](#cloudflare-workers), the only target for now, as `wrangler.jsonc` or `wrangler.toml` configures |
| `gofront test [-t regexp] [--timeout 5m] [file filters]` | Run the [unit tests](#unit-tests) in headless Chrome; arguments pick the files whose paths contain them, and `-t` the tests whose names match. Go tests, [end-to-end tests](#end-to-end-tests) among them, run with `go test` |

Every command takes `-C <dir>` to run in another directory (for `init`, the
directory a relative `dir` is relative to). `check`, `lint` and `fmt`
take it only as the first argument and pass the rest to the tool, exiting
with the tool's exit code.

`check`, `lint` and `fmt` run the native binaries that `typescript` and
`@biomejs/biome` install into `node_modules/` for the current platform, not
their JavaScript wrappers, so they also work without Node.js.

### What build and dev provide to the app

| Expression | build | dev |
| --- | --- | --- |
| `import.meta.env.BASE_URL` | the `--base`, starting and ending with `/` | same |
| `import.meta.env.MODE` / `PROD` / `DEV` | `"production"` / `true` / `false` | `"development"` / `false` / `true` |
| `import.meta.env.GOFRONT_PUBLIC_*` | environment variables with that prefix | same |
| `process.env.NODE_ENV` | `"production"` | `"development"` |

There is no configuration file: the layout is fixed by convention and the rest
is command-line flags.

## A Go server with the frontend inside

Build with `--target web` and serve the result with the
[`web`](web) package; `go build` then makes one binary holding both the API
and the page:

```go
//go:generate go tool gofront build --target web

//go:embed all:dist
var dist embed.FS

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/todos", listTodos)
	mux.Handle("/", web.Handler(dist, "dist"))
	log.Fatal(http.ListenAndServe(":8080", mux))
}
```

```sh
go generate && go build    # page, then binary
```

- `web.Handler` caches the files esbuild named with a hash for a year and revalidates the rest
  with ETags, sends `index.html` for missing paths without an extension or ending in `.html`
  (client-side routes, as in `dev`), and answers 404 for other missing files. Text files of
  1 KiB or more (JavaScript, CSS, HTML, JSON, SVG and the like) go out gzip-compressed to
  clients that accept it, compressed once and kept in memory.
- `--target web` writes `dist/.gitignore`, which ignores the build but keeps itself. Commit it:
  then `//go:embed all:dist` compiles on a fresh clone, and the page answers 503 with a hint
  until the frontend is built.
- In development, `go tool gofront dev --go . --proxy /api` runs the server with `$PORT` set and
  sends `/api` to it. A Go edit rebuilds and restarts the server (requests wait meanwhile, and
  compile errors show over the page), then the page reloads; the page calls the API on its own
  origin, as in production. A server you run yourself takes `--proxy /api=:8080` instead.

## Desktop apps with Wails

[Wails](https://wails.io) v3 builds the app (the window, the bindings
between Go and the page, `.app` bundles, installers, signing), and runs
gofront for the frontend steps. `init --template wails` sets this up: it
adds Wails to `go.mod` and its `wails3` command as a Go tool, writes a `wails.yaml`
whose frontend steps are gofront, and generates the bindings.

```yaml
frontend:
  directory: frontend
  install: [go, tool, gofront, install]
  build: [go, tool, gofront, build, --target, web]
  dev: [go, tool, gofront, dev]
```

```sh
export WAILS_EXP_USE_WAKE=1            # wails.yaml builds are experimental in Wails
go tool wails3 dev                     # a window that reloads on save
CGO_ENABLED=0 go tool wails3 build -targets darwin/arm64,windows/amd64,linux/amd64
```

- Under `wails3 dev`, `gofront dev` listens on the port Wails gives it in `WAILS_VITE_PORT`.
- gofront does what Wails's Vite plugin does for typed events: when `bindings/` has the
  generated event types, the runtime loads them.
- `tests/` has an end-to-end test that runs the app as Wails's server build (`-tags server`)
  with `e2e.ServeProgram` and clicks through the bindings to Go in headless Chrome:
  `go tool gofront build -C frontend --target web`, then `go test -tags purego ./...`.
- With `CGO_ENABLED=0`, Wails builds macOS and Linux apps with its experimental `purego`
  backend, so no C compiler is needed. Linux still needs GTK 4 and WebKitGTK 6 to run the app.

## Cloudflare Workers

A Go API can run on Cloudflare Workers, written with
[workers-go](https://github.com/syumai/workers-go), with the page as its static
assets. `init --template workers` sets this up; neither Node.js nor Wrangler
is needed.

```sh
go tool gofront dev --worker .   # page on localhost:5173; the Worker in workerd
go tool gofront deploy           # with CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID set
```

- The configuration is Wrangler's `wrangler.json`, `wrangler.jsonc` or `wrangler.toml` (the
  first found, in that order, as Wrangler looks), of which gofront
  reads `name`, `compatibility_date`, `compatibility_flags`, `vars`, `assets`, `workers_dev`,
  `kv_namespaces`, `d1_databases` and `r2_buckets`, and names the keys it ignores. A project
  can move to Wrangler later. `deploy` refuses keys it would drop from the deployed Worker,
  such as Durable Objects, service bindings, `routes` or `env`: deploy those with Wrangler.
- The Worker is built like workers-go's own template does: `go run` of the project's
  `workers-assets-gen` writes the JavaScript glue, and `GOOS=js GOARCH=wasm go build` the Wasm.
- `dev --worker .` runs it in workerd, Cloudflare's runtime, as npm ships it (`workerd` in
  devDependencies). Requests are routed as on Cloudflare: the paths of
  `assets.run_worker_first` (such as `"/api/*"`) go to the Worker first; the page's files
  (`about` also finds `about.html`) answer next; what matches none goes to the Worker,
  except navigations (`Sec-Fetch-Mode: navigate`) under `not_found_handling`
  `single-page-application` (they get the page) or `404-page` (the nearest `404.html` of
  `public/`), from `compatibility_date` 2025-04-01 as on Cloudflare. Methods other than GET
  and HEAD go to the Worker. The app is at `/` (no `--base`), and `html_handling`'s
  redirects (such as `/about.html` to `/about`) are not reproduced. `vars` and `.dev.vars`
  become its environment. A Go file, `wrangler.jsonc` or `.dev.vars` change rebuilds and
  restarts it (a change of `run_worker_first` or `not_found_handling` needs dev to start
  again).
  workerd alone has no KV, D1 or R2 (Wrangler's Miniflare adds them), so a Worker that uses
  them fails in dev where it does.
- `deploy` builds the page into `assets.directory`, uploads the files Cloudflare lacks (by
  their hashes), then the Worker with its bindings, keeps secrets set in the dashboard, and
  publishes it at `workers.dev`; `workers_dev: false` takes it off there. `_headers`,
  `_redirects` and `.assetsignore` are not applied yet, so deploy stops at them. `--dry-run`
  builds without uploading and prints the Worker's size: Workers Free takes 3 MiB gzipped.
- Outside Wasm, workers-go's `Serve` is a plain HTTP server on `$PORT`, so `go test` tests
  the handler natively.

## End-to-end tests

The [`e2e`](e2e) package runs Go tests against the app in headless Chrome with
[chromedp](https://github.com/chromedp/chromedp):

```go
func TestTodos(t *testing.T) {
	url := e2e.Serve(t, newHandler()) // or web.Handler(os.DirFS("."), "dist") for a static app
	ctx := e2e.Browser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(url+"/"),
		chromedp.Click(chromedp.CSS("button.counter")),
	); err != nil {
		t.Fatal(err)
	}
}
```

Build the frontend first, with base `/` as the tests serve it at the root:
`go tool gofront build && go test ./...`, or `go generate && go test ./...` for a
Go server whose `//go:generate` builds it. Chrome or Chromium must be installed
(`GOFRONT_CHROME` names another binary). Without Chrome or the built frontend,
these tests are skipped, and fail when `CI` is set (or `GOFRONT_E2E=1`), so that
a CI run cannot pass without them.

## Unit tests

`gofront test` runs the files `*.test.ts(x)` and `*.spec.ts(x)` (or `.js`, `.jsx`,
`.mts`, `.mjs`) of the project, outside `node_modules/`, `dist/` and hidden folders, in headless Chrome,
as Vitest's browser mode does: each file is bundled with esbuild and runs in its
own page, so components render into a real DOM with real CSS. Tests import their
API from `gofront:test`, which follows Vitest:

```tsx
import { expect, test, userEvent } from "gofront:test";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { App } from "./App";

test("counts clicks", async () => {
  const container = document.body.appendChild(document.createElement("div"));
  flushSync(() => createRoot(container).render(<App />));
  const button = container.querySelector("button");
  if (!button) throw new Error("no button");
  await userEvent.click(button); // real input, sent through Chrome DevTools Protocol
  expect(button.textContent).toBe("Clicked 1 time");
});
```

- `describe`, `test` / `it` (with `.skip`, `.only` and a timeout, 5 s by default),
  `beforeAll`, `afterAll`, `beforeEach`, `afterEach` (10 s; a function that a
  `before` hook returns runs as its `after` hook). The hooks are global too, so
  Testing Library cleans up after each test. With `CI` set, a file with `.only` fails.
- `expect` with Vitest's usual matchers (`toBe`, `toEqual`, `toContain`, `toThrow`,
  `toHaveBeenCalledWith` and more), `.not`, `.resolves`, `.rejects` and asymmetric
  matchers such as `expect.any(Number)`.
- `vi.fn`, `vi.spyOn`, `vi.restoreAllMocks`, and `vi.waitFor` for what happens
  after a render or a fetch.
- `vi.useFakeTimers()` replaces `setTimeout`, `setInterval`, their clear
  functions and `Date` with a clock that moves only when the test moves it:
  `vi.advanceTimersByTime(ms)` (and its `Async` form, which lets promises
  settle between timers), `vi.runAllTimers`, `vi.runOnlyPendingTimers`,
  `vi.advanceTimersToNextTimer`, `vi.setSystemTime`; `vi.useRealTimers()`
  puts the real ones back. As in Vitest, `vi.waitFor` moves fake timers too.
  `requestAnimationFrame` stays real, and so do the timers a library took
  before the test faked them (React's scheduler, say).
- `vi.mock(path, factory?)` replaces a module for the app's modules and the
  test file: with the object the factory returns, or, without a factory,
  with its exports, where functions, class methods and the functions of
  plain objects (a Wails service) become `vi.fn()`. The factory gets
  `importOriginal` for the real module, and `vi.mocked` gives a mocked export
  the types of a mock. As in Vitest, the calls run before the file's imports,
  so a factory can use only what `const x = vi.hoisted(() => ...)` declares.
  gofront does this by moving those statements into a module that loads
  first, so each must start a line at the top level of the file, as
  formatters write it, and the path must be a string. Unlike Vitest:
  - every factory runs when the file starts, in order, whether or not
    anything imports its module;
  - what a factory loads itself (`importOriginal`, `import()`) gets the real
    modules, and a module it loads that reads a mocked one as it loads finds
    it empty (Wails' event types are an exception: they get the real runtime,
    but the event data models they import do not);
  - for a CommonJS package, the factory's `default` is what `require` gives,
    with the other names added to it.
- `userEvent.click`, `dblClick`, `hover`, `type`, `clear` and `keyboard`: gofront
  sends them to Chrome as real mouse and keyboard input, and each waits a frame
  for React to render. Keys go in braces, as in Testing Library: `{Enter}`,
  `{Tab}`, `{Backspace}`, `{ArrowLeft}`.
- `-t` runs only the tests whose full names (the suites' and the test's,
  joined by spaces) match a JavaScript regular expression; the rest count as
  skipped, and a pattern that matches nothing fails.
- A failed test shows where in your sources the error happened
  (`at src/App.test.tsx:12:5`): the first place in the stack outside gofront
  and `node_modules`, found through the bundle's source map.
- Each file has five minutes; a file that takes longer fails, with the tests
  that finished. Dialogs (`alert`, `confirm`) are dismissed. The page's URL is
  `/__gofront__/t0.html` and the like; a router test sets its own with
  `history.replaceState`.
- A file that does not build fails alone. Other runners' files with these
  names, such as Playwright's `*.spec.ts`, are picked up too; keep them out of
  the frontend folder.
- Render with `flushSync` from `react-dom`, as above, or with Testing Library
  (`gofront add -D @testing-library/react @testing-library/dom`), whose `render`
  and `screen` work as under Vitest. A bare `act()` makes React warn that the page
  is not a test environment.
- `gofront install` (and `add`, `check`) writes the types of `gofront:test` to
  `node_modules/@types/gofront__test`. The templates' tsconfig.json lists them
  in `"types": ["gofront__test"]` (TypeScript 6 and later load no `@types`
  package unless it is listed). In a project made before, delete
  `src/gofront-test.d.ts` and add `"gofront__test"` to `compilerOptions.types`.
- Not yet: watch mode, `vi.doMock` and `vi.importActual`, snapshots and
  coverage.

### npm compatibility

- The lock is `package-lock.json` with lockfileVersion 3, so `npm ci` keeps working for people who use npm.
  It places packages the way npm 11 does: for sets of popular React packages (routers, state
  management, MUI, Radix, Ant Design, Chakra, charts, three.js and more; 752 lock entries in all)
  the lock is identical to npm's.
- Lifecycle scripts (`postinstall` and so on) never run, since they need Node.js; `install` names
  the packages that have them. Packages that only work after their script are not supported.
- Optional packages for other platforms (by `os`, `cpu` and, on Linux, `libc`) are not installed. This is how the native builds of tools such as TypeScript 7 and Biome arrive.
- Aliases (`npm:real@range`), the project's own `peerDependencies` (installed, as npm 7+ does) and
  `overrides` work. Version-specific override keys (`"foo@1": ...`) are refused.
- `.npmrc` (the project's and `~/.npmrc`) sets the registry, per-scope registries and tokens
  (`//host/:_authToken=${TOKEN}`); `NPM_CONFIG_REGISTRY` overrides the registry. Each token goes
  only to its own host. With a mirror, tarballs locked on registry.npmjs.org are fetched from it.
- `install` removes from `node_modules/` what the lock no longer has. It leaves alone dot folders,
  symlinked scope folders and the dependencies a package bundles.
- Not supported yet: `file:` / git / URL dependencies, workspaces.

Known differences from npm, which leave a valid tree but possibly another layout:

- npm also moves a newer copy into a slot an older one holds when everything using the older one
  accepts it (its REPLACE step); gofront nests the newer copy instead.
- A nested override (`"a": {"b": "1.0.0"}`) applies below `a` only. npm also applies it to a
  package `a` shares with the rest of the tree through peers, such as `@emotion/react` under
  `@mui/material`.

### Build limitations

- Only module scripts in `index.html` are bundled. A `<link rel="stylesheet" href="/src/...">` is not; import CSS from your TypeScript instead.
- No code splitting yet: `import()` works, but everything ends up in one bundle.

## Examples

Each is built and tested with Go as the only SDK, without Node.js.

- [`examples/react-pages`](examples/react-pages) is a React app with client-side routing,
  published on GitHub Pages: https://reearth.github.io/gofront/
- [`examples/fullstack`](examples/fullstack) is a todo app: a Go JSON API and a React page in one
  binary and an 8 MB distroless container image, with unit and end-to-end tests.
- [`examples/edge`](examples/edge) is the Cloudflare Workers app of `init --template workers`.
- [`examples/desktop`](examples/desktop) is the Wails desktop app of `init --template wails`,
  built for Linux, Windows and macOS without a C compiler.

## Contributing and license

Working on gofront itself is described in [CONTRIBUTING.md](CONTRIBUTING.md), and its plans in
the [roadmap](ROADMAP.md). gofront is released under the [MIT License](LICENSE).
