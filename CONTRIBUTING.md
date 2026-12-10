# Contributing to gofront

This is for working on gofront itself. For using it, see the [README](README.md). What is done
and what comes next is in the [roadmap](ROADMAP.md).

## Layout

| Path | What it holds |
| --- | --- |
| `cmd/gofront` | The command |
| `internal/cli` | The subcommands and their flags |
| `internal/build` | Bundling with the esbuild Go API, the dev server, and the unit test runner |
| `internal/npm` | Dependency resolution, `package-lock.json`, and installing with npmgo |
| `internal/pkgjson` | Reading and editing `package.json`, keeping the user's key order |
| `internal/tools` | Finding and running the native binaries of tsc, Biome and workerd from `node_modules/` |
| `internal/scaffold` | The templates of `gofront init` |
| `internal/workers` | Building, running and deploying Cloudflare Workers |
| `internal/chrome` | Finding and starting headless Chrome |
| `web` | The public package that serves a built frontend from a Go program |
| `e2e` | The public package for end-to-end tests in headless Chrome |
| `examples` | Example projects, each its own Go module |

The templates keep Go files as `*.go.tmpl`, so that gofront's own module does not compile them,
and `.gitignore` as `gitignore`, so that it does not apply inside this repository. `init` writes
them back under their real names.

## Testing

```sh
gofmt -l cmd internal web e2e examples   # prints nothing when formatted
go vet ./...
go test ./...
```

- The tests of `e2e` and of the unit test runner (`internal/build`) need Chrome or Chromium
  (`GOFRONT_CHROME` names another binary). Without it they are skipped, and with `CI` set they fail.
- `go test -short ./...` skips the tests that build Go programs.
- `go test -tags npmcompat ./internal/npm` compares gofront's lockfiles with npm 11's
  `--package-lock-only` for sets of popular packages. It needs npm, so CI does not run it; run it
  after changing the resolver.

The examples point at this repository with a `replace` in their `go.mod`. After adding or
upgrading a dependency of gofront, run `go mod tidy` in each example as well, or their CI jobs
fail with a missing `go.sum` entry. Run gofront in an example with `go tool gofront ...`
(`examples/desktop` builds with `-tags purego` where no C compiler is around).

## CI

[`ci.yml`](.github/workflows/ci.yml) runs the tests above, then one job per example.
[`pages.yml`](.github/workflows/pages.yml) builds `examples/react-pages` and deploys it to GitHub
Pages. The example jobs show that Go is the only SDK needed: they run gofront with Node.js removed
from `PATH`, and fail if `node` or `npm` is still found. (`actions/*` themselves run on the
runner's Node.js, which belongs to GitHub Actions, not to the project.)

- `examples/react-pages`: install, type-check, lint, unit tests, end-to-end tests, and the Pages build.
- `examples/fullstack`: the same, `go generate`, `go build`, and the container image.
- `examples/edge`: the same checks, the Worker answering through `gofront dev` in workerd, and
  `gofront deploy --dry-run`.
- `examples/desktop`: the frontend checks, and builds for Linux, Windows and macOS with
  `CGO_ENABLED=0`, without a C compiler.

## Commits

Commit messages and pull request titles follow [Conventional Commits](https://www.conventionalcommits.org/)
(`feat: ...`, `fix: ...`, `docs: ...`).
