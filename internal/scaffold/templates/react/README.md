# {{name}}

A React + TypeScript app made with [gofront](https://github.com/eukarya-inc/gofront).
Go is the only SDK it needs.

```sh
go tool gofront dev      # serve with live reload
go tool gofront check    # type-check (TypeScript 7)
go tool gofront lint     # lint and check formatting (Biome); fmt formats
go tool gofront build    # bundle into dist/
go tool gofront test     # run src/*.test.tsx in headless Chrome
go tool gofront add <package>
```

`src/App.test.tsx` is a unit test: `gofront test` runs it in headless Chrome
(Chrome or Chromium must be installed). Tests import their API from
`gofront:test`, in the style of Vitest; `gofront install` puts its types in
`node_modules/@types/gofront__test`, which tsconfig.json lists in `types`.
