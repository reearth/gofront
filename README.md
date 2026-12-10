# gofront

Develop and build TypeScript / React frontends with Go as the only SDK you install.

gofront is one command for the frontend toolchain. It resolves npm dependencies
and writes an npm-compatible `package-lock.json`, installs packages, and bundles
the app with esbuild, all from Go. Node.js is not needed.

> Status: early development (Phase 3 of the [roadmap](ROADMAP.md) is done).
> `init`, `dev`, `add`, `install`, `build`, `check`, `lint` and `fmt` work.

## Start a project

```sh
go run github.com/eukarya-inc/gofront/cmd/gofront@latest init myapp
cd myapp
go tool gofront dev
```

`init` writes a React + TypeScript app, makes gofront a Go tool of the
project (`go mod init` if needed, then `go get -tool`), and installs the npm
packages. `dev` serves it at http://localhost:5173/ and reloads the page when
you save.

While this repository is private, Go needs `GOPRIVATE=github.com/eukarya-inc/*`
(and git access to the repository) to fetch it.

To add gofront to an existing project instead:

```sh
go get -tool github.com/eukarya-inc/gofront/cmd/gofront
go tool gofront add react react-dom
go tool gofront add -D typescript @types/react @types/react-dom @biomejs/biome
```

The project follows Vite's layout: `index.html` at the root loads
`<script type="module" src="/src/main.tsx">`, files in `public/` are copied
as they are, and the output goes to `dist/`.

## Commands

| Command | What it does |
| --- | --- |
| `gofront init [--template react] [--module path] [--no-install] [dir]` | Write a new project into `dir` (default: the current directory), add gofront to its `go.mod` and install packages. An existing `README.md` or `.gitignore` is kept; any other file in the way stops it |
| `gofront dev [--port 5173] [--strict-port] [--host localhost] [--base /]` | Serve the app from memory, rebuilding on change and reloading open pages. Build errors show over the page; unknown paths without an extension get the app, for client-side routing |
| `gofront add [-D \| -O] [-E] <pkg>[@<range or tag>]...` | Add packages to `package.json`, update the lock, install |
| `gofront install [--frozen]` | Install from `package-lock.json`, resolving it first if `package.json` changed. `--frozen` fails instead (for CI) |
| `gofront build [--base /repo/] [--spa-fallback] [--outdir dist]` | Bundle into `dist/` with hashed file names |
| `gofront check [tsc args]` | Type-check with TypeScript 7 (`typescript@7` or later in devDependencies) |
| `gofront lint [biome args]` | Run `biome check`: lint rules, formatting and import order, without writing. `--write` applies safe fixes |
| `gofront fmt [biome args]` | Format and sort imports in place (`biome check --write --linter-enabled=false`) |

Every command takes `-C <dir>` to run in another directory (for `init`, the
directory a relative `dir` is relative to). `check`, `lint` and
`fmt` take it only as the first argument and pass the rest to the tool, exiting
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

### npm compatibility

- The lock is `package-lock.json` with lockfileVersion 3, so `npm ci` keeps working for people who use npm.
- Lifecycle scripts (`postinstall` and so on) never run, since they need Node.js.
- Optional packages for other platforms (by `os`, `cpu` and, on Linux, `libc`) are not installed. This is how the native builds of tools such as TypeScript 7 and Biome arrive.
- Aliases (`npm:real@range`) work.
- Not supported yet: `file:` / git / URL dependencies, `overrides`, workspaces, `.npmrc` and registry auth.
- Packages removed from `package.json` stay in `node_modules/` until you delete it; a clean checkout (as in CI) is not affected.

### Build limitations

- Only module scripts in `index.html` are bundled. A `<link rel="stylesheet" href="/src/...">` is not; import CSS from your TypeScript instead.
- No code splitting yet: `import()` works, but everything ends up in one bundle.

## Example

[`examples/react-pages`](examples/react-pages) is a React app that
[the Pages workflow](.github/workflows/pages.yml) builds with gofront, with
Node.js removed from `PATH`, and deploys to GitHub Pages.
