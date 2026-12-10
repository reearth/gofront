# fullstack

A todo app: a Go JSON API and a React + TypeScript page, served by one
binary. Go is the only SDK it needs.

```sh
go tool gofront install
go generate      # gofront build --target web: the page goes into dist/
go build         # dist/ is embedded; ./fullstack serves http://localhost:8080/
```

`PORT` (as set by Cloud Run and similar platforms) makes it listen on that
port on every interface.

## Develop

```sh
go tool gofront dev --go . --proxy /api   # page on localhost:5173; /api goes to this server
```

`dev` builds and runs the server with `$PORT` set. Saving a Go file rebuilds
and restarts it, and saving any file reloads the page. Todos live in memory,
so a restart empties the list.

## Check and test

```sh
go tool gofront check   # TypeScript 7
go tool gofront lint    # Biome
go tool gofront test    # unit tests (src/App.test.tsx) in headless Chrome
go generate ./... && go test ./...   # builds dist/, then the API test and an end-to-end test
```

## Container image

```sh
docker build -f examples/fullstack/Dockerfile -t fullstack .   # from the repository root
docker run --rm -p 8080:8080 fullstack
```

The image is distroless and holds the binary only (about 8 MB).

## Files

- `main.go`: the server. `//go:embed all:dist` and `web.Handler` serve the page; `api.go` has the API.
- `dist/.gitignore`: written by `--target web` and committed, so that `go build` works before
  the page is built (the page then answers 503 with a hint).
- `go.mod` points gofront at this repository with a `replace` line. In your own project, drop it
  and run `go get -tool github.com/eukarya-inc/gofront/cmd/gofront`.
