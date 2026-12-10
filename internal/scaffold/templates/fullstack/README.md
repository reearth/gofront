# {{name}}

A Go API and a React + TypeScript page, served by one binary, made with
[gofront](https://github.com/eukarya-inc/gofront). Go is the only SDK it needs.

```sh
go tool gofront dev --go . --proxy /api   # page on localhost:5173; /api goes to the Go server
go tool gofront check                     # type-check (TypeScript 7)
go tool gofront lint                      # lint and check formatting (Biome); fmt formats
go tool gofront test                      # unit tests (src/*.test.tsx) in headless Chrome
go generate && go test ./...              # build the page, then the Go tests (API and end-to-end)
go tool gofront add <package>
```

`dev` builds and runs the Go server with `$PORT` set, restarts it when a Go
file changes, and reloads the page after it and after frontend edits.

## Build

```sh
go generate   # gofront build --target web: the page goes into dist/
go build      # dist/ is embedded; ./{{binary}} serves http://localhost:8080/
```

`PORT` (as set by Cloud Run and similar platforms) makes it listen on that
port on every interface. `docker build -t {{binary}} .` makes a distroless
image of the binary.

`dist/.gitignore` is committed so that `go build` works before the page is
built; the page then answers 503 with a hint.
