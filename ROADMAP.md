# gofront roadmap

## Goal

With only the Go SDK installed, take a React + TypeScript frontend from initialization through
dependencies, type checking, linting, building and deployment, all behind one CLI, `gofront`.

```sh
go get -tool github.com/reearth/gofront/cmd/gofront
go tool gofront init --template react
go tool gofront add react react-dom
go tool gofront dev
go tool gofront check
go tool gofront build
```

As proof that a React app can be developed with Go alone, `examples/react-pages` is deployed to
GitHub Pages by a CI workflow that never sets up Node.js or npm in the repository.

### Beyond the CLI

Desktop and mobile with Wails, the edge with workers-go, a wazero plugin platform and local AI were
to come after the CLI and the example worked. Desktop (Phase 6) and the edge (Phase 8) are now
phases; the rest are listed under "Later phases" at the end.

## CLI design

### What "one CLI" means

One entry point, one version and one configuration for the user. Linking everything into a single
binary is not a goal. Each feature uses one of four approaches:

| Approach | What it is | Suited to |
| --- | --- | --- |
| In-process | A Go library linked into gofront | esbuild, npm fetching, the dev server |
| npm native binary | The per-platform native binary that npm distributes, installed into `node_modules/` by gofront's npm fetching and started directly, without the JavaScript wrapper | tsc (`typescript@7`), Biome (`@biomejs/biome`) |
| Go module delegation | gofront builds a tool pinned to a pseudo-version with `go install` into its cache and starts that binary | A fallback for platforms without an npm native binary (not implemented) |
| Embedded WASM | WASM embedded in gofront, run with wazero | A future option, for a true single binary |

tsc and Biome primarily use the npm native binaries, because:

- Their versions are managed in `package.json` and the lockfile, the same as for developers who use
  editors and npm.
- Tampering is detected by the lockfile's integrity (sha512).
- No compilation is needed, so the first run takes seconds, and Go 1.27 is not required.
- They are the official builds, newer and faster than go-biome (the WASM build).

This departs from managing everything with Go modules, but follows the principle of using the
existing ecosystem. Go module delegation was shown to work in Phase 0 and stays as a fallback.

### Commands and how they are implemented

| Command | Role | Implementation | Approach |
| --- | --- | --- | --- |
| `init` | Write a template | `embed.FS` | In-process |
| `add` / `remove` / `update` | Add and update dependencies, write the lockfile | Own resolver (npm registry metadata + semver) | In-process |
| `install` | Restore `node_modules/` from the lockfile | npmgo | In-process |
| `build` | Bundle, minify, write HTML, copy assets | esbuild Go API | In-process |
| `dev` | Dev server, live reload, SPA fallback | esbuild Context API + `net/http` + SSE | In-process |
| `check` | Type checking | TypeScript 7's `tsc` (`typescript@7`) | npm native binary |
| `lint` / `fmt` | Lint and format | Biome (`@biomejs/biome`) | npm native binary |
| `test` | Unit tests in the browser | chromedp | In-process |
| `deploy` | Deploy to Cloudflare Workers | Cloudflare API | In-process |

### External tools (as checked in 2026-12)

Some assumptions of the original plan have changed.

- **Native TypeScript**: `microsoft/typescript-go` was archived in 2026-08 and merged into
  `microsoft/TypeScript` as TypeScript 7. The Go module is `github.com/microsoft/TypeScript/tsc`, and
  the command is `tsc`, not `tsgo`. The code is under `internal/`, so it cannot be imported as a
  library. The Go module has no tags, so it is pinned by pseudo-version.
  `packages/typescript-wasip1-wasm` has an experimental wasip1 build, a candidate for embedded WASM.
  On npm it is published as `typescript@7.x`, which holds the native binaries of
  `@typescript/typescript-<os>-<cpu>` (20 platforms) and `lib.*.d.ts`. They start directly without
  Node.js.
- **Biome**: npm's `@biomejs/biome` has native binaries in `@biomejs/cli-<os>-<cpu>` (10 platforms).
  The WASM build `github.com/wasilibs/go-biome/v2` keeps everything but `cmd/biome` in `internal/`,
  and lags behind npm (npm 2.6.10, go-biome 2.5.1 in 2026-12).
- **npmgo**: installs from `package-lock.json`, caches tarballs, and has an esbuild plugin. It does
  not write lockfiles (dependency resolution), so gofront implements `add` and `update`.

### Lockfile

gofront writes `package-lock.json` (lockfileVersion 3), for two reasons:

- npmgo reads it as it is.
- Developers who use Node.js can run `npm ci` in the same repository.

A format of our own would be easier to implement, but not worth giving up interoperability with npm.

### Configuration

Conventions and CLI flags, without a configuration file:

- Entry: `index.html` and the `src/main.tsx` it references
- Output: `dist/`
- Public path: `--base` (`/<repo>/` for a GitHub Pages project site)
- Environment variables: `GOFRONT_PUBLIC_*` are injected into `import.meta.env` with `define`

Phase 3 decided against a configuration file for now (see its status).

## Example: `examples/react-pages`

A React SPA published on GitHub Pages: small, but it raises the practical issues.

- React + TypeScript + CSS
- Client-side routing (the router also serves as an example of an npm package with transitive dependencies)
- Type checking with `@types/*` passing in CI
- Injected environment variables (showing the build time and commit SHA)

### Layout

```
examples/react-pages/
├── go.mod              # tool github.com/reearth/gofront/cmd/gofront
├── package.json
├── package-lock.json   # written by gofront add
├── tsconfig.json
├── biome.json
├── index.html
└── src/
    ├── main.tsx
    ├── App.tsx
    └── styles.css
```

During development, a `replace` in `go.mod` points at the gofront of this repository.

### GitHub Pages specifics

| Issue | Answer |
| --- | --- |
| A project site is served under `/<repo>/` | `build --base` aligns asset URLs and the router's basename |
| Deep links into the SPA get 404 | Also write `index.html` as `404.html` (`build --spa-fallback`) |
| Caching | Assets other than entries get hashed file names |

Jekyll does not run when deploying from Actions (`actions/deploy-pages`), so no `.nojekyll` is written.

### Deployment workflow

`.github/workflows/pages.yml` sets up nothing but Go, and runs gofront with Node.js removed from `PATH`.

```yaml
steps:
  - uses: actions/checkout
  - uses: actions/setup-go
  - uses: actions/configure-pages        # gives base_path (/<repo>)
  - run: |
      go tool gofront install --frozen   # fails if the lockfile is stale
      go tool gofront build --base "$BASE_PATH/" --spa-fallback
  - uses: actions/upload-pages-artifact
  - uses: actions/deploy-pages
```

Phase 2 adds `gofront check` and `gofront lint` in between.

`actions/*` run on the runner's own Node.js, but that is GitHub Actions' platform, not an SDK the
project requires. The claim is limited to "the repository does not set up Node.js or npm". To show
it, the gofront steps run with Node.js removed from `PATH`, and a step checks that `node` is not found.

## Phases

Each phase moves on once its completion criterion is met.

### Phase 0: Feasibility

Before building the CLI, check with throwaway code that the pieces fit together.

- Fetch metadata and tarballs from the npm registry and unpack react / react-dom / @types/react into `node_modules/`
- Bundle React + TSX with the esbuild Go API
- `go run github.com/microsoft/TypeScript/tsc/cmd/tsc@<pseudo-version>` type-checks, resolving `node_modules/@types`
- `go run github.com/wasilibs/go-biome/v2/cmd/biome@v2.5.1` lints and formats
- The native binaries npm distributes (tsc, Biome) start directly without Node.js
- Measure the first and later run times of each

**Completion criterion**: a script that builds and type-checks a React app with Go only, on a
machine without Node.js.

**Status**: done (2026-12-10, macOS arm64, Go 1.26, with Go 1.27.5 fetched automatically for tsc).
The throwaway code has since been removed.

- The test app depended on react, react-dom, wouter, @types/react and @types/react-dom (9 packages
  with transitive ones).
- Without Node.js on `PATH`, all of these worked with Go only: lockfile generation with an own
  resolver (matching npm 11's `--package-lock-only` in version, dev and integrity, for this small
  set; peer and optional dependencies, overrides, `npm:` aliases and hoisting conflicts were left to
  Phase 4), unpacking with
  npmgo v0.5.0, bundling with esbuild v0.28.2 (shown in a browser, with state updates and
  client-side routing), type checking with TypeScript 7.1.1-rc through `go run` (an injected type
  error exited with 2), and lint and format with go-biome v2.5.1 through `go run`.
- Times, first run (no cache) / later: tsc through `go run` about 190–200 s / 0.33 s (a prebuilt
  binary 0.04 s); go-biome through `go run` about 35 s / 1.8 s (prebuilt 0.55 s). Locking took
  0.96 s (9 registry requests), npmgo install 0.14 s, the esbuild build 0.03 s (230 KB of JS). Most
  of tsc's first run is fetching the Go 1.27 toolchain and compiling tsc.
- Pass `go run` a pseudo-version, not a tag name: with `@v7.1-rc`, every run resolved over the
  network and took about 60 s even with a cache; with
  `@v0.0.0-20261203234819-752806420946` it took 0.33 s.
- Delegated tools are better prebuilt with `go install` (`GOBIN` set to gofront's cache) than run
  with `go run`, since `dev` may type-check often. In CI, the first run's 3–4 minutes recur unless
  GOMODCACHE and GOCACHE are cached (`actions/setup-go` keys its cache on `go.sum`).
- TypeScript 7 rejects side-effect CSS imports (TS2882), so templates include `src/env.d.ts` with
  `declare module "*.css";`.
- go-biome reports `0.0.0` for `--version` (the WASM build has no version information), so
  `biome.json`'s `$schema` cannot be derived from it. Biome 2.5 deprecates `rules.recommended` for
  `rules.preset`, which the templates use.
- The npm native binaries of `typescript@7.1.1-rc` and `@biomejs/biome@2.6.10` (a JavaScript wrapper
  in `bin/`, the binary in per-platform optional packages, no install scripts), run with
  `PATH=/usr/bin:/bin`, took 0.04 s and 0.03–0.04 s with no compilation, so they are fast from the
  first run; Biome is more than ten times faster than go-biome (0.55 s). This made them the primary
  approach, with Go module delegation as the fallback.

### Phase 1: MVP (building and publishing to Pages)

- The skeleton of `cmd/gofront` (subcommands, passing exit codes through, `--help`)
- `add` / `install`: a minimal resolver (semver, `dependencies` / `devDependencies`, deduplication),
  writing `package-lock.json` v3, and restoring with npmgo
- `optionalDependencies` in the resolver (every platform in the lockfile, with `os` / `cpu`, and only
  the matching ones unpacked). Phase 2 needs this for the native binaries of tsc and Biome
- `build`: rewriting `index.html`, hashed output, `--base`, `--spa-fallback`, copying `public/`
- `examples/react-pages` and the Pages workflow

**Completion criterion**: the example is published on GitHub Pages, and its CI does not set up Node.js.

**Status**: done (2026-12-10). Published at https://reearth.github.io/gofront/. The Pages workflow
ran `install --frozen` and `build` with Node.js removed from `PATH`.

- Implemented `add` / `install` / `build` / `version`. `add` and `install` work without Node.js. The
  example's lockfile (41 packages, every platform of tsc and Biome) matched npm 11's
  `--package-lock-only` in each entry's version, resolved, integrity, flags, os, cpu and dependencies.
- npmgo also unpacks optional packages of other platforms, so gofront narrows the lockfile to the
  host platform before handing it to npmgo.
- Served the output of `build --base /gofront/ --spa-fallback` as Pages does (under `/gofront/`, with
  404.html for unknown paths) and reloaded deep links.
- `remove` moved to Phase 4: npmgo does not delete packages no longer needed from `node_modules/`,
  so `remove` needs a cleanup step too.

### Phase 2: Code quality

- `check`: start the `tsc` of `typescript`'s platform package directly, passing its output and exit code through
- `lint` / `fmt`: start the `biome` of `@biomejs/biome`'s platform package directly
- When `typescript` / `@biomejs/biome` are not in package.json, say how to add them
- Add `check` and `lint` to the example's CI, and do not deploy when they fail

**Completion criterion**: a type error or lint violation in the example fails CI.

**Status**: done (2026-12-10).

- `check` runs tsc; `lint` runs `biome check` (lint, formatting and import order, without writing);
  `fmt` runs `biome check --write --linter-enabled=false` (fixing formatting and import order only,
  not lint). Arguments other than a leading `-C dir` go to the tool. A tool stopped by a signal exits
  with 128 + the signal number.
- The binary is found among the `optionalDependencies` of `typescript` / `@biomejs/biome` that are
  in `node_modules/` and match the host's os / cpu / libc. The naming differs between tools (`-musl`
  and so on), so names are not composed.
- With `typescript` 6 or earlier (the JavaScript implementation), it says to move to 7 or later.
- A type error and a lint violation in the example made `check` and `lint` fail with exit code 1. The
  Pages workflow runs both before `build`.
- Switching to Go module delegation was put off. The native binaries cover 20 platforms for tsc
  and 10 for Biome, which include the main environments gofront runs in. Delegation takes minutes on
  the first run, and tsc needs Go 1.27. It can come in a later phase if needed.

### Phase 3: Developer experience

- `dev`: esbuild watch + serve, live reload over SSE, SPA fallback
- `init --template react`: write the template from `embed.FS`, including the `tool` line of `go.mod`
- Decide whether to have a configuration file (`gofront.json`)

**Completion criterion**: from `go tool gofront init` to a page shown by `dev` in the three README steps.

**Status**: done (2026-12-10).

- The steps are `go run github.com/reearth/gofront/cmd/gofront@latest init myapp`, `cd myapp` and
  `go tool gofront dev`. `go tool` only works in a directory with go.mod, so the first run uses
  `go run ...@latest`. `init` runs `go mod init` (when there is no go.mod) and `go get -tool`, and
  records the running version of gofront.
- `dev` builds with esbuild's watch and serves the output from memory. esbuild does not watch
  `index.html` and `public/`, so their modification times are checked every 300 ms. Reloads go over
  SSE, and build errors are shown over the page. Paths without an extension get the app, so deep
  links work as on a static host with `--spa-fallback`.
- With Node.js removed from `PATH`, went from `init` through `check` / `lint` / `build` / `dev`, and
  checked the page in a browser, the reload on save, the error overlay, and the reload on a change
  in `public/`.
- No HMR (replacing modules while keeping state). Saving reloads the whole page.
- No `gofront.json`. The settings are flags such as `--base`, `--outdir` and `--port`, and the place
  that runs the command, such as a CI workflow, can hold them. This will be revisited when settings
  outside the conventions (such as the entry's location) are asked for.

### Phase 4: Stronger npm dependency management

The part the original plan called the largest open problem. It covers only packages that run in the browser.

- `peerDependencies`, `optionalDependencies`, `overrides`
- `update` (within ranges, and `--latest`), `remove`, deleting packages no longer needed from `node_modules/`
- Checking bundle resolution with the `exports` / `browser` fields
- Lifecycle scripts are not run (packages that need them are documented as unsupported)
- A test that compares the resolution with `npm install` on a few dozen well-known packages

**Completion criterion**: for representative React ecosystem packages (routers, state management, UI
libraries), the lockfile matches npm's.

**Status**: done (2026-12-10).

- Wrote a comparison test (`go test -tags npmcompat ./internal/npm`). Ten sets (752 lock entries):
  routers, state management, MUI, Radix + Tailwind, Ant Design / Chakra / styled-components, forms
  and charts, three.js and maps, dev tools, library-style peerDependencies, and overrides. All match
  npm 11's `--package-lock-only`. It needs npm, so it does not run in CI.
- Fixed to match: npm's `peer` flag (packages reached only through peer dependencies), and the
  placement order (as Arborist: depth in node_modules → location in locale order → dependency name).
- The project's own `peerDependencies` are installed (as npm 7+, except optional ones).
- `overrides`: global replacements, replacements under a package (including `"."`), and `"$name"`.
  An override that conflicts with a direct dependency is an error, as in npm. Versioned keys
  (`"foo@1"`) are not supported and are an error. The lock records ranges as declared; adding,
  changing or removing an override is detected by checking whether each dependency in the lock
  satisfies the range after overrides, and then resolved again.
- Added `remove` and `update` (within ranges; `--latest` goes to the latest beyond them and saves
  `^<version>`), which print the direct dependencies whose versions changed.
- After `install`, packages not in the lock and dangling `.bin` links are removed from `node_modules/`.
- For packages with install scripts, gofront prints their names and says the scripts were not run.
- Reads `registry`, scoped registries and per-host tokens from `.npmrc` (the project's and
  `~/.npmrc`). npmgo sends the same token with every request, so gofront puts tarballs that need
  authentication into npmgo's cache with that host's token and checks their integrity before
  handing over. With a mirror configured, registry.npmjs.org tarball URLs are downloaded from the
  mirror (as npm's replace-registry-host).
- Tests check that the `browser` / `import` conditions of `exports`, and the `browser` field of
  packages without `exports`, select the browser files (esbuild's resolution).
- Known placement differences from npm: npm's REPLACE (putting a newer copy that every user accepts
  where an older copy was) is not implemented; gofront nests the newer one. npm applies overrides
  under a package also to packages shared through peers (such as `@emotion/react` under
  `@mui/material`); gofront applies them only below. Both give correct trees that satisfy the
  dependencies.

### Phase 5: Integration with a Go backend

- `build --target web`: embed the frontend in a Go binary with `embed.FS`
- A proxy to a Go API server in `dev`
- A second example: a single-binary Go API + React app (distributed as a container to Cloud Run and the like)
- `test`: E2E with chromedp

**Completion criterion**: one `go build` makes a single binary with the frontend inside.

**Status**: done (2026-12-10).

- Added `build --target web` and the public package `github.com/reearth/gofront/web` that serves it.
  `web.Handler(embed.FS, "dist")` caches files hashed by esbuild for a year, has the rest revalidated
  with ETags, and returns `index.html` for paths without an extension and `.html` paths (client-side
  routing, as in dev).
- How the criterion is met: the page is built by `//go:generate go tool gofront build --target web`,
  and after `go generate`, one `go build` makes a single binary with the page. `go build` cannot build
  the page, so these two steps are needed to keep the build in Go commands. `--target web` writes
  `dist/.gitignore` (ignoring the build, keeping itself). Committed, it lets `//go:embed all:dist`
  compile on a fresh clone, so `go build` and `go vet` do not fail; the page then answers 503 with
  how to build it.
- `dev --proxy /api=:8080` (repeatable) forwards a path and everything below it to another server,
  keeping the path and the Host. WebSockets and streaming pass through. When the target is down, it
  answers 502 asking whether the server runs.
- `test` built `dist/` with `--target web` and then ran `go test` (`./...` by default). E2E lives in
  the public package `github.com/reearth/gofront/e2e` (`Serve` and `Browser`), with chromedp v0.24's
  new API. Without Chrome, plain `go test` skips and `gofront test` fails. (In Phase 7, `gofront test`
  changed to run only frontend unit tests. E2E runs with `go test` after a build, and fails when `CI`
  is set.)
- The second example, `examples/fullstack`: a Go JSON API and a React todo app, in a distroless image
  of about 8 MB. CI runs install, check, lint, test (API tests and E2E in Chrome), `go generate`,
  `go build` and `docker build` with Node.js removed from PATH. react-pages also got E2E, run in the
  Pages workflow.
- `dev --go .` builds the Go main package and starts it with a free port in `$PORT`. A `--proxy /api`
  without a target goes to it. It watches the Go files, go.mod and go.sum of the main module the
  package depends on (and of modules replaced locally), rebuilds on change, and on success restarts
  the server and then reloads the page. The old server keeps running during the build, and API
  requests wait during the restart instead of getting 502. Compile errors show over the page.
- `init --template fullstack`: the react template plus a Go server (embedding with `web.Handler`,
  `/api/hello`), an API test, an E2E test, `dist/.gitignore` and a Dockerfile. The template's Go files
  are kept as `*.go.tmpl`, so that gofront's own module does not compile them, and get their
  extension back when written. `go mod tidy` then adds chromedp and the like to go.mod.
- Compression in `web.Handler`: text of 1 KiB or more (HTML, JS, CSS, JSON, SVG, source maps, Wasm
  and so on) is gzipped for clients that accept it, compressed once per file on the first request
  and kept in memory. Brotli and zstd, which the standard library lacks, were left out to avoid
  dependencies.

### Phase 6: Desktop apps with Wails v3

Wails's build (`wails3 build` / `wails3 dev`) is the entry point, and gofront takes over its frontend
steps. Wails is not folded into gofront's `build --target`: Wails already has app bundles (.app, DMG,
NSIS, MSIX, AppImage and so on), signing and an updater, with no reason to rebuild them. `wails3`
installs with `go get -tool github.com/wailsapp/wails/v3/cmd/wails3`, so the Go SDK is still all it
takes. `wails3` and the Wails library are one module, so upgrading Wails in the app's `go.mod`
upgrades both.

- `init --template wails`: write a Wails project (`main.go`, a service, `wails.yaml`) and a
  `frontend/` (React + TypeScript) run by gofront, with `wails3` and gofront as tools.
- `frontend.install`, `build` and `dev` of `wails.yaml` become `go tool gofront ...`. Wails runs them
  in `frontend/`.
- `dev`: takes the port `wails3 dev` reserves from `WAILS_VITE_PORT` and listens on it (done).
- Typed events: an esbuild plugin that does what Wails's Vite plugin
  (`@wailsio/runtime/plugins/vite`) does. Untyped events work without it.
- Tried on v3.1.0 on 2026-12-10:
  - `wails3 dev` through `wails.yaml` shows the page in a window. Go service calls and events work,
    and editing the page reloads the window (SSE arrives through `wails://`). Editing Go has Wails
    rebuild and restart the app.
  - `wails3 build` makes a .app. With `CGO_ENABLED=0`, Wails picks its `purego` backend, and the .app
    builds and starts without a C compiler.
- Limits:
  - The `wails.yaml` format is experimental and needs `WAILS_EXP_USE_WAKE=1`. With Wails's default
    (the Taskfile format), the npm parts of `build/Taskfile.yml` need rewriting, which
    `wails3 update build-assets` may undo.
  - The `purego` backend for macOS and Linux is experimental too. Without it a C compiler (on macOS,
    Xcode's Command Line Tools) is needed. On Linux, GTK and WebKitGTK are needed at run time either way.
  - The Wails library and `wails3` add many indirect dependencies to the app's `go.mod` (138 in the
    sample tried).

**Completion criterion**: a project made by `init --template wails` passes `wails3 dev` and
`wails3 build` (`CGO_ENABLED=0`) without Node.js, producing a macOS .app and a Windows exe.

**Status**: done (2026-12-11).

- `init --template wails` writes `main.go`, `greetservice.go`, `wails.yaml` and `frontend/` (React +
  TypeScript), runs `go get github.com/wailsapp/wails/v3@latest` and `go get -tool .../cmd/wails3`,
  then `go mod tidy`, makes the bindings with `wails3 generate bindings`, and installs the npm packages
  in `frontend/`. The version of `@wailsio/runtime` in package.json follows the installed Wails.
- Typed events: when `bindings/` has the generated module of event types, an esbuild plugin has
  `@wailsio/runtime` load it (as Wails's Vite plugin does).
- `examples/desktop`: an app made with this template. CI removes Node.js from PATH and builds it with
  `CGO_ENABLED=0` for Linux, Windows and macOS.
- Checked on macOS: `wails3 dev` opens the window, and edits to the page and to Go reload and
  restart. The .app built with `CGO_ENABLED=0` starts. In Wails's server mode (`-tags server`), the
  app opens in a browser, with Go method calls and events working. The Windows exe and the Linux
  binary were built but not run.
- E2E: the template's `tests/` runs the app as Wails's server build (`-tags server`) and drives it in
  headless Chrome: the shape Wails's guide recommends with Playwright, in Go alone. For it,
  `e2e.ServeProgram` (build a Go program and start it on a free port), `e2e.RequireBuilt` and
  `gofront test -frontend frontend` (when the page's folder differs from the module's) were added
  (`-frontend` went away in Phase 7, when `gofront test` stopped running `go test`). The tests live
  in another package so that no test binary of package main (a desktop build) is made.
  `go test ./...` compiles package main too, so without a C compiler it takes `-tags purego`.

### Phase 7: Frontend unit tests in the browser

Run TypeScript unit tests in headless Chrome, close to Vitest's browser mode. Running in a real
browser instead of emulating the DOM on Node.js (jsdom) needs no Node.js and behaves as browsers do.

- `gofront test` finds `*.test.ts(x)` and `*.spec.ts(x)`, bundles each test file with esbuild, runs
  them one by one in a Chrome tab and reports the results. Chrome is the same as for E2E.
- `gofront test` runs only unit tests, not `go test` (the frontend's test entry point, as Vitest).
  Arguments filter files, and `--timeout` is the limit per file. Go tests, E2E included, run with
  `go test` after the page is built (`gofront build` or `go generate`).
- The test API comes from the `gofront:test` module, written like Vitest (`describe`, `test` / `it`,
  hooks such as `beforeEach`, the common `expect` matchers, `vi.fn` and `vi.spyOn`), without aiming
  for full compatibility. Hooks are also global, so that Testing Library's automatic cleanup works.
- `userEvent` (`click`, `dblClick`, `hover`, `type`, `clear`, `keyboard`) does not create DOM events
  in the page: gofront sends real input over the Chrome DevTools Protocol (the idea of Vitest's
  browser mode providers).
- Types: `gofront install` (and `add`, `check`) writes them to `node_modules/@types/gofront__test`,
  and the templates' tsconfig.json loads them with `"types": ["gofront__test"]` (from TypeScript 6,
  `types` defaults to empty and nothing under `@types` loads by itself). They work in tsc and in
  editors, without files in `src/`. install's prune keeps the package.
- The templates have a test that renders the app's component and clicks it.
- Deferred: watch mode, `vi.doMock` and `vi.importActual`, snapshots, coverage.
- Added (2026-12-11): `-t` filters tests by a name regexp (failing when no test matches). Fake timers
  such as `vi.useFakeTimers` replace `setTimeout`, `setInterval`, their clears and `Date`, as
  Vitest's default; the runner's own waits (test timeouts, `userEvent`) use the functions from before
  the replacement. For a failed test, gofront reads the bundle's source map in Go and prints the
  first stack location outside gofront and `node_modules` as `at src/App.test.tsx:12:5`.

**Completion criterion**: in a project made by `init`, `gofront test` runs component tests in Chrome
without Node.js and names failed tests with their messages.

**Status**: done (2026-12-11).

- Each test file gets a bundle that loads "runtime → test file → run" in that order, opened in a
  Chrome tab from a local server gofront starts. The result comes from a Promise the page resolves.
  `public/` is served at the root. `import.meta.env.MODE` is `test`.
- The output follows `go test`: one line for a passed file; the test names, messages and console
  output for a failed one. Stack traces only point into the bundle, so they are left out. Files that
  throw while loading or never finish also fail. A file that does not build (such as Playwright's
  `*.spec.ts`) fails alone.
- The `e2e` package fails when Chrome or the built page is missing and `CI` (or `GOFRONT_E2E=1`) is
  set, and skips otherwise. Before, `GOFRONT_TEST=1`, set by `gofront test`, decided this.
- For `userEvent`, the page asks gofront through a binding (`Runtime.addBinding`), and gofront sends
  the input with `Input.dispatchMouseEvent` and the like. The events' `isTrusted` is true.
- React warns about updates outside `act()` when the page declares a test environment
  (`IS_REACT_ACT_ENVIRONMENT`). Real input does not go through `act()`, so the runtime does not
  declare it, and the templates render with `flushSync`. Testing Library declares it when loaded, so
  the declaration is lifted during `userEvent` (as vitest-browser-react does). Testing Library's
  `render`, `screen` and automatic cleanup were checked to work.
- Templates: `react` clicks a button; `fullstack` replaces `fetch` with `vi.spyOn` and checks the
  API's result and its error; `wails` replaces the bindings and `@wailsio/runtime` with `vi.mock` and
  checks the greeting form without Go. The examples `react-pages` (routing) and `fullstack` (adding,
  completing and deleting todos) have tests too, run in CI.
- `vi.mock`: Vitest rewrites the syntax tree to hoist `vi.mock` above imports. gofront takes the
  top-level `vi.mock` and `const x = vi.hoisted(...)` statements out of the test file into another
  module and loads it first in the bundle's entry (the other module is the same file with
  `?gofront-mocks`, and the test file imports the `vi.hoisted` names back). No lexer of its own cuts
  the statements: among the `vi.mock(` and `vi.hoisted` declarations that start a line, it takes those
  whose preceding text parses (not inside a comment or a template), and extends each line by line
  until esbuild parses it, which ends the statement. Regexps and JSX need no special care, and line
  numbers stay. The test file is read through esbuild's normal resolution, so tsconfig settings
  (such as `jsxImportSource`) apply.
  `vi.mock` paths are resolved from the test file both as import and as require, and every import
  of that module in the bundle goes to the mock. The mock is an ES module with the same export names
  as the real module, found from esbuild's metafile. Its values are live bindings filled when the
  factory finishes, so modules loaded earlier see them when they use them. The factories all run in
  order with top-level await at the end of the moved module (so test bundles target ES2022). Vitest
  runs them on first import, which differs. `importOriginal` loads the real module with a dynamic
  import. When the real module is CommonJS, the factory's `default` becomes `module.exports` with the
  other names added (for packages that export a function). Wails's `eventcreate` (the event types
  `wailsTypedEvents` adds to the runtime) loads the real runtime, not a mock.
  Without a factory, the automock replaces functions, class methods and the functions of plain
  objects with `vi.fn()`.

### Phase 8: Cloudflare Workers (Go at the edge)

Run a Worker written in Go ([workers-go](https://github.com/syumai/workers-go)) and a frontend made
with gofront on Cloudflare Workers without Node.js. workers-go's template leaves building, running
locally and deploying to Wrangler (Node.js). gofront replaces each:

| Step | Wrangler | gofront |
| --- | --- | --- |
| Build | `workers-assets-gen` + `GOOS=js GOARCH=wasm go build`, bundled with esbuild | gofront runs the same two, and keeps the modules unbundled |
| Run locally | Wrangler (Miniflare) on Node.js runs workerd | Starts the native binary of npm's `workerd` (5 platforms) directly |
| Deploy | `wrangler deploy` | Calls Cloudflare's API from Go |

- The configuration is found as Wrangler does, in the order `wrangler.json`, `wrangler.jsonc`,
  `wrangler.toml`, of which part is read (`name`, `compatibility_date`, `compatibility_flags`,
  `vars`, `assets`, `workers_dev`, `kv_namespaces`, `d1_databases`, `r2_buckets`). The format stays
  Wrangler's so that a project can move to Wrangler later.
- The glue (`worker.mjs`, `runtime.mjs`, `wasm_exec.js`) comes from running the project's workers-go
  `cmd/workers-assets-gen` with `go run`. `wasm_exec.js` is Go's own with changes by workers-go, so
  it follows the workers-go version.
- `dev --worker .`: the same mechanism as `--go` (build, start, restart on change, proxy), building
  Wasm instead and starting workerd. gofront writes workerd's configuration (Cap'n Proto text).
  `vars` and `.dev.vars` become environment variables. Routing matches production: the paths of
  `assets.run_worker_first` go to workerd first, the frontend's files answer next, and what matches
  none goes to workerd. Navigations (`Sec-Fetch-Mode: navigate`) under `not_found_handling`
  `single-page-application` or `404-page` skip the Worker and get the page or `404.html` (the
  behavior from `compatibility_date` 2025-04-01). KV, D1 and R2 are implemented by Miniflare and
  absent from workerd alone, so dev does not have them (tests replace them, as with the native run of
  `dev --go .`).
- `deploy`: builds the frontend, sends the static assets through the direct upload API (a manifest
  of BLAKE3 hashes, uploads per bucket), then the Worker's modules and Wasm as multipart, and enables
  workers.dev. Authentication is `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID`.
- `init --template workers`: a React frontend and a Go Worker answering `/api/`.

**Completion criterion**: in a project made by `init --template workers`, `dev --worker .` runs the
page and the API without Node.js, and `deploy` publishes it on workers.dev.

**Status**: implemented. Checked that `dev --worker .` runs the page and the API, and checked
`deploy` as far as `--dry-run` (the Worker's Wasm is 5.6 MiB, 1.6 MiB gzipped). `deploy` has only been checked against a
test server imitating Cloudflare's API, not published to a real account yet. CI runs
`examples/edge` up to workerd.

- In dev, `assets.run_worker_first` takes only paths such as `"/api/*"`. `true` and `"/*"` mean the
  Worker returns the page through the assets binding, which dev does not have, so they are refused.
- `deploy`'s upload replaces the Worker's configuration, so if the configuration has keys gofront
  does not send (Durable Objects, service bindings, `routes`, `env` and so on), the deploy stops so
  that they are not removed from production. It also stops for `_headers`, `_redirects` and
  `.assetsignore`, which are not applied yet.

### Later phases

Built on the CLI of Phases 1–8.

| Area | Technology | Notes |
| --- | --- | --- |
| KV, D1 and R2 in Workers dev | Connect workerd to local services answering the KV, D1 and R2 APIs (approach not yet investigated) | Miniflare implements these in JavaScript. Not available in dev now |
| More settings in Workers deploy | Cloudflare API | Durable Objects (with migrations), service bindings, Queues, `routes`, `env`, `_headers` and `_redirects`. Now refused and left to Wrangler |
| Plugins | wazero | |
| Local AI | ONNX Runtime / Python sidecar | |
| Mobile | Wails v3 Mobile | Needs an additional SDK |

## Risks and open questions

| Item | What | Answer |
| --- | --- | --- |
| Environments without native binaries | npm distributes tsc for 20 platforms and Biome for 10 | Go module delegation as the fallback |
| Changes to npm package layouts | Renamed platform packages or moved binaries would stop them from starting | gofront finds the binary among the tool's optional packages by os / cpu / libc instead of composing names, and `check`'s tests detect changes |
| Limits of Go module delegation (fallback) | tsc's Go module has no tags and needs `go 1.27`. The first run takes about 3 minutes for tsc and 35 seconds for Biome; with tag names every run takes about 60 seconds | Pin pseudo-versions, prebuild with `go install`, and cache GOMODCACHE and GOCACHE in CI (checked in Phase 0) |
| Correct npm resolution | Results that differ from npm give broken bundles or type errors | The comparison test of Phase 4 |
| React Fast Refresh | Not supported; live reload instead | An esbuild plugin if there is demand |
| Frontend unit tests | No mature option without Node.js | Phase 7: a Vitest-like runner in Chrome, inside gofront |
| Maturity of npmgo | A personal project with few users | Keep a thin interface so that it can be replaced |
