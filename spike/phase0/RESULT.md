# Phase 0 技術検証の結果

実施日: 2026-12-10（macOS arm64、Go 1.26 / tsc 用に Go 1.27.5 を自動取得）

## 結論

Node.js を `PATH` に置かない状態で、次の工程がすべて Go だけで通った。

| 工程 | 実装 | 結果 |
| --- | --- | --- |
| 依存解決とロックファイル生成 | 自前リゾルバ（`resolve.go`、約 250 行） | npm 11 の `--package-lock-only` と version / dev / integrity が一致 |
| `node_modules/` の展開 | npmgo v0.5.0 | 成功 |
| バンドル | esbuild v0.28.2 Go API | 成功。ブラウザで表示、state 更新、クライアントルーティングを確認 |
| 型チェック | TypeScript 7.1.1-rc（`go run`） | `node_modules/@types` を解決できた。注入した型エラーを検出して終了コード 2 |
| Lint / Format | go-biome v2.5.1（`go run`） | 成功 |

検証用アプリの依存は react、react-dom、wouter、@types/react、@types/react-dom（推移的依存を含め 9 パッケージ）。

## 所要時間

| 処理 | 初回（キャッシュなし） | 2 回目以降 |
| --- | --- | --- |
| ロックファイル生成 | - | 0.96 秒（registry へ 9 リクエスト） |
| npmgo install | - | 0.14 秒 |
| esbuild ビルド | - | 0.03 秒（JS 230 KB） |
| tsc（`go run`） | 約 190〜200 秒 | 0.33 秒 |
| tsc（ビルド済みバイナリ） | - | 0.04 秒 |
| biome（`go run`） | 約 35 秒 | 約 1.8 秒 |
| biome（ビルド済みバイナリ） | - | 0.55 秒 |

tsc の初回の大半は Go 1.27 ツールチェーンの取得と tsc のコンパイル。

## 分かったこと

1. **`go run` にはタグ名ではなく pseudo-version を渡す。**
   `@v7.1-rc` のようなタグ名で指定すると、キャッシュがあっても毎回ネットワークで解決して約 60 秒かかった。
   pseudo-version（`v0.0.0-20261203234819-752806420946`）で指定すると 0.33 秒で済む。
   gofront は委譲先ツールを pseudo-version まで固定して持つ。
2. **委譲ツールは `go run` より、事前ビルドしたバイナリをキャッシュするほうがよい。**
   tsc の起動は `go run` が 0.33 秒、ビルド済みバイナリが 0.04 秒。
   `dev` の中で何度も型チェックすることを考え、`gofront install` のときに
   `go install`（`GOBIN` は gofront のキャッシュディレクトリ）しておく方式にする。
3. **CI では初回の 3〜4 分が毎回かかる。** GOMODCACHE と GOCACHE のキャッシュが前提になる。
   `actions/setup-go` のキャッシュは `go.sum` をキーにするため、gofront を `tool` 行で入れた
   example ならそのまま効くはず（Phase 1 で確認する）。
4. **TypeScript 7 は CSS の side-effect import をエラーにする（TS2882）。**
   テンプレートに `declare module "*.css";` を置いた `src/env.d.ts` を含める。
5. **go-biome は `--version` で `0.0.0` を返す。** WASM ビルドにバージョン情報が入っていないため。
   `biome.json` の `$schema` をバージョンから組み立てることはできない。
   また Biome 2.5 では `rules.recommended` が非推奨で、`rules.preset` を使う。テンプレートは新しい書式で用意する。
6. **自前リゾルバでも小規模な依存なら npm と同じ結果になる。**
   ただし peerDependencies の自動インストール、optionalDependencies、overrides、
   エイリアス（`npm:`）、巻き上げの衝突回避は未実装。Phase 4 の範囲として残る。

## 追加検証: npm 配布のネイティブバイナリ

tsc と Biome は npm でもネイティブバイナリとして配布されている。
これを npm registry から取り、Node.js なしで直接起動できるかを確かめた。

| パッケージ | 中身 | install script |
| --- | --- | --- |
| `typescript@7.1.1-rc` | `bin/tsc` は JS のラッパー。本体は optionalDependencies の `@typescript/typescript-<os>-<cpu>`（21 プラットフォーム）で、`lib/tsc` と `lib/lib.*.d.ts` を含む | なし |
| `@biomejs/biome@2.6.10` | `bin/biome` は JS のラッパー。本体は `@biomejs/cli-<os>-<cpu>`（10 プラットフォーム）の `biome` | なし |

`@typescript/typescript-darwin-arm64@7.1.1-rc/lib/tsc` と `@biomejs/cli-darwin-arm64@2.6.10/biome` を、
`PATH=/usr/bin:/bin` で検証用アプリに対して実行した。

| 処理 | 結果 | 2 回目以降の所要時間 |
| --- | --- | --- |
| `tsc -p .` | 成功。注入した型エラーを検出して終了コード 2 | 0.04 秒 |
| `biome check .` | 成功。2.5 用に移行した `biome.json` もそのまま読めた | 0.03〜0.04 秒 |

Go module 委譲と比べ、コンパイルが不要で初回から速い。Biome は WASM 版（0.55 秒）より 1 桁以上速い。
この結果から、tsc と Biome は npm のネイティブバイナリを主に使い、Go module 委譲は予備にする方針に変えた
（`ROADMAP.md` に反映済み）。

そのためにリゾルバに必要になるのは、`optionalDependencies` を `os` / `cpu` 付きでロックファイルに書くこと。
npmgo は他プラットフォーム向けの optional パッケージを展開しないので、インストール側の追加実装はいらない見込み。

## 再現手順

```sh
cd spike/phase0
go build -o /tmp/phase0 .
export PATH="$(go env GOROOT)/bin:/usr/bin:/bin"   # Node.js を外す
/tmp/phase0 lock app
/tmp/phase0 install app
/tmp/phase0 build app
(cd app && go run github.com/microsoft/TypeScript/tsc/cmd/tsc@v0.0.0-20261203234819-752806420946 -p .)
(cd app && go run github.com/wasilibs/go-biome/v2/cmd/biome@v2.5.1 check .)
```
