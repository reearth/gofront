# react-pages

A React + TypeScript app built by gofront and deployed to GitHub Pages.
Go is the only SDK it needs.

```sh
go tool gofront install
go tool gofront build --base /gofront/ --spa-fallback
```

- `--base /gofront/` because a GitHub Pages project site is served under `/<repo>/`.
  The app passes `import.meta.env.BASE_URL` to the router.
- `--spa-fallback` writes `404.html` too, so that reloading a client-side route
  such as `/gofront/stack/esbuild` still loads the app.

Type checking and linting use the native TypeScript 7 and Biome binaries from
`node_modules`; `gofront check` and `gofront lint` will run them (Phase 2 of the
[roadmap](../../ROADMAP.md)).

`go.mod` points gofront at this repository with a `replace` line. In your own
project, drop it and run `go get -tool github.com/eukarya-inc/gofront/cmd/gofront`.
