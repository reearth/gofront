# react-pages

A React + TypeScript app built by gofront and deployed to GitHub Pages.
Go is the only SDK it needs.

```sh
go tool gofront install
go tool gofront check   # TypeScript 7
go tool gofront lint    # Biome; "go tool gofront fmt" formats
go tool gofront build --base /gofront/ --spa-fallback
```

- `--base /gofront/` because a GitHub Pages project site is served under `/<repo>/`.
  The app passes `import.meta.env.BASE_URL` to the router.
- `--spa-fallback` writes `404.html` too, so that reloading a client-side route
  such as `/gofront/stack/esbuild` still loads the app.

The Pages workflow runs `check` and `lint` before `build`, so a type error or
a lint violation stops the deploy.

`go.mod` points gofront at this repository with a `replace` line. In your own
project, drop it and run `go get -tool github.com/eukarya-inc/gofront/cmd/gofront`.
