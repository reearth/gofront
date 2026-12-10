# desktop

A desktop app: a Go backend and a React + TypeScript page in a native window,
made with [Wails](https://wails.io) and [gofront](https://github.com/eukarya-inc/gofront).
Go is the only SDK it needs, with `CGO_ENABLED=0` (see the end).

Wails builds from `wails.yaml`, which is experimental in Wails and read only
with `WAILS_EXP_USE_WAKE` set:

```sh
export WAILS_EXP_USE_WAKE=1
go tool wails3 dev                     # the app in a window; reloads on save
go tool wails3 build                   # bin/desktop (an .app on macOS)
CGO_ENABLED=0 go tool wails3 build     # the same without a C compiler (experimental on macOS and Linux)
```

`wails.yaml` has Wails run gofront for the frontend steps. In `frontend/`:

```sh
go tool gofront check    # type-check (TypeScript 7)
go tool gofront lint     # lint and check formatting (Biome); fmt formats
go tool gofront add <package>
```

`tests/` has an end-to-end test: it runs the app as Wails's server build
(`-tags server`, the window's content over HTTP) and drives it in headless
Chrome, so a click goes through the bindings to the Go service. Run it from
the top folder, which builds the page first:

```sh
go tool gofront test -frontend frontend -tags purego ./...
```

The same command runs the page's unit tests, `frontend/src/*.test.tsx`, in
headless Chrome before go test; tests import their API from `gofront:test`
(types in `frontend/src/gofront-test.d.ts`).

`-tags purego` lets go test compile the app's own package (and its unit
tests, when you add some) without a C compiler, as `CGO_ENABLED=0` does for
`wails3 build`.

The methods of `GreetService` are callable from the page through
`frontend/bindings`, which Wails generates from the Go code on every build
(`go tool wails3 generate bindings -ts -i` does it by hand).

Without `CGO_ENABLED=0`, macOS needs the Xcode Command Line Tools. Linux
needs GTK 4 and WebKitGTK 6 to build and to run.

## In this repository

This example is what `go tool gofront init --template wails` writes, with
one change: `go.mod` points gofront at this repository with a `replace`
line. CI builds it for Linux, Windows and macOS with `CGO_ENABLED=0` and
without Node.js.
