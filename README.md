# gofront

Develop and build TypeScript / React frontends with Go as the only SDK you install.

gofront is one command for the frontend toolchain. It resolves npm dependencies
and writes an npm-compatible `package-lock.json`, installs packages, and bundles
the app with esbuild, all from Go. Node.js is not needed.

> Status: early development (Phase 2 of the [roadmap](ROADMAP.md) is done).
> `add`, `install`, `build`, `check`, `lint` and `fmt` work; `dev` and `init` are next.

## Use it in a project

```sh
go mod init example.com/myapp          # if the project has no go.mod yet
go get -tool github.com/eukarya-inc/gofront/cmd/gofront

go tool gofront add react react-dom
go tool gofront add -D typescript @types/react @types/react-dom @biomejs/biome
go tool gofront check
go tool gofront lint
go tool gofront build
```

The project follows Vite's layout: `index.html` at the root loads
`<script type="module" src="/src/main.tsx">`, files in `public/` are copied
as they are, and the output goes to `dist/`.

## Commands

| Command | What it does |
| --- | --- |
| `gofront add [-D \| -O] [-E] <pkg>[@<range or tag>]...` | Add packages to `package.json`, update the lock, install |
| `gofront install [--frozen]` | Install from `package-lock.json`, resolving it first if `package.json` changed. `--frozen` fails instead (for CI) |
| `gofront build [--base /repo/] [--spa-fallback] [--outdir dist]` | Bundle into `dist/` with hashed file names |
| `gofront check [tsc args]` | Type-check with TypeScript 7 (`typescript@7` or later in devDependencies) |
| `gofront lint [biome args]` | Run `biome check`: lint rules, formatting and import order, without writing. `--write` applies safe fixes |
| `gofront fmt [biome args]` | Format and sort imports in place (`biome check --write --linter-enabled=false`) |

Every command takes `-C <dir>` to run in another directory. `check`, `lint` and
`fmt` take it only as the first argument and pass the rest to the tool, exiting
with the tool's exit code.

`check`, `lint` and `fmt` run the native binaries that `typescript` and
`@biomejs/biome` install into `node_modules/` for the current platform, not
their JavaScript wrappers, so they also work without Node.js.

### What build provides to the app

| Expression | Value |
| --- | --- |
| `import.meta.env.BASE_URL` | the `--base`, starting and ending with `/` |
| `import.meta.env.MODE` / `PROD` / `DEV` | `"production"` / `true` / `false` |
| `import.meta.env.GOFRONT_PUBLIC_*` | environment variables with that prefix at build time |
| `process.env.NODE_ENV` | `"production"` |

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
