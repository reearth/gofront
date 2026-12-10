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

`go tool gofront test` runs `src/App.test.tsx` in headless Chrome. After
`go tool gofront build`, `go test ./...` runs `e2e_test.go`, which clicks
through the built app.

The Pages workflow runs `check`, `lint` and `test` before `build`, so a type
error, a lint violation or a broken page stops the deploy.

`go.mod` points gofront at this repository with a `replace` line. In your own
project, drop it and run `go get -tool github.com/eukarya-inc/gofront/cmd/gofront`.
