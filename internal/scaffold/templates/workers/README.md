# {{name}}

A React + TypeScript page and a Go API, on Cloudflare Workers, made with
[gofront](https://github.com/eukarya-inc/gofront). Go is the only SDK it
needs: no Node.js, no Wrangler.

```sh
go tool gofront dev --worker .   # page on localhost:5173; /api/ goes to the Worker in workerd
go tool gofront check            # type-check (TypeScript 7)
go tool gofront lint             # lint and check formatting (Biome); fmt formats
go tool gofront test             # unit tests (src/*.test.tsx) in headless Chrome
go test ./...                    # the API's tests, natively
go tool gofront deploy           # build both and deploy to Cloudflare
```

The Worker is `main.go` and `api.go`, written with
[workers-go](https://github.com/syumai/workers-go). `dev --worker` builds it
for Wasm, runs it in workerd (Cloudflare's runtime, from npm, installed by
`gofront install`), and restarts it when a Go file, `wrangler.jsonc` or
`.dev.vars` changes. `wrangler.jsonc` keeps Wrangler's format, so the
project can move to Wrangler later.

## Deploy

```sh
export CLOUDFLARE_API_TOKEN=...   # a token with the "Edit Cloudflare Workers" template
export CLOUDFLARE_ACCOUNT_ID=...
go tool gofront deploy
```

`deploy` builds the page into `dist/` and the Worker, uploads both, and
prints the `workers.dev` address. `--dry-run` builds without uploading.
Variables go in `wrangler.jsonc`; secrets in the dashboard (deploys keep
them) and, for development, in `.dev.vars` (`KEY=value` lines).

KV, D1 and R2 bindings in `wrangler.jsonc` are deployed, but `dev` runs
workerd alone, which does not have them: Wrangler's Miniflare does.
