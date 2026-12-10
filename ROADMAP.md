# gofront ロードマップ

## ゴール

Go SDK だけをインストールした状態から、React + TypeScript のフロントエンドを
初期化・依存取得・型チェック・Lint・ビルド・デプロイまで進められるようにする。
その入口を `gofront` という一つの CLI にまとめる。

```sh
go get -tool github.com/eukarya-inc/gofront/cmd/gofront
go tool gofront init --template react
go tool gofront add react react-dom
go tool gofront dev
go tool gofront check
go tool gofront build
```

「Go だけで React アプリを開発できる」ことの証明として、`examples/react-pages` を
GitHub Pages にデプロイし、その CI がリポジトリ側で Node.js / npm を一切セットアップしないことを示す。

### このロードマップで扱わないもの

IDEA の後半（Wails によるデスクトップ・モバイル、workers-go によるエッジ、wazero プラグイン基盤、
ローカル AI）は、CLI と example が成立してから着手する。末尾の「後続フェーズ」に位置づけだけ残す。

## CLI の設計方針

### 「一つの CLI」の意味

ユーザーが触る入口・バージョン・設定を一つにする、という意味で一つにする。
すべてを一つのバイナリにリンクすることにはこだわらない。
各機能を次の 4 通りのどれで実現するかを機能ごとに決める。

| 方式 | 内容 | 向いているもの |
| --- | --- | --- |
| In-process | Go ライブラリとして gofront にリンクする | esbuild、npm 取得、開発サーバー |
| npm ネイティブバイナリ | npm で配布されているプラットフォーム別のネイティブバイナリを、gofront の npm 取得で `node_modules/` に入れ、JS のラッパーを通さずに直接起動する | tsc（`typescript@7`）、Biome（`@biomejs/biome`） |
| Go module 委譲 | gofront が pseudo-version まで固定したツールを `go install` で gofront のキャッシュにビルドし、そのバイナリを起動する | npm ネイティブバイナリが提供されていないプラットフォーム向けの予備（未実装）|
| WASM 埋め込み | WASM を gofront に埋め込み、wazero で実行する | 将来の選択肢。真の単一バイナリにしたい場合 |

tsc と Biome は npm ネイティブバイナリを主に使う。理由は次のとおり。

- バージョンを `package.json` とロックファイルで管理でき、エディタや npm を使う開発者と揃う。
- 改ざんの検出は、ロックファイルの integrity（sha512）で行える。
- コンパイルが不要で、初回も数秒で使える。Go 1.27 も要求しない。
- 公式ビルドなので、go-biome（WASM 版）より新しく速い。

Go Modules での管理という原則からは外れるが、「既存のエコシステムを活用する」という原則に沿う選択とする。
Go module 委譲は Phase 0 で動作を確認済みで、予備として残す（`spike/phase0/RESULT.md`）。

### コマンドと実装方式

| コマンド | 役割 | 実装 | 方式 |
| --- | --- | --- | --- |
| `init` | テンプレート展開 | `embed.FS` | In-process |
| `add` / `remove` / `update` | 依存の追加・更新とロックファイル生成 | 自前のリゾルバ（npm registry のメタデータ + semver） | In-process |
| `install` | ロックファイルから `node_modules/` を復元 | npmgo | In-process |
| `build` | バンドル・minify・HTML 生成・アセットコピー | esbuild Go API | In-process |
| `dev` | 開発サーバー・Live Reload・SPA フォールバック | esbuild Context API + `net/http` + SSE | In-process |
| `check` | 型チェック | TypeScript 7 の `tsc`（`typescript@7`） | npm ネイティブバイナリ |
| `lint` / `fmt` | Lint・Format | Biome（`@biomejs/biome`） | npm ネイティブバイナリ |
| `test` | ブラウザ E2E | chromedp | In-process（後のフェーズ） |

### 外部ツールの現状（2026-12 時点で確認）

IDEA に書かれている前提から変わっている点がある。

- **TypeScript Native**: `microsoft/typescript-go` は 2026-08 にアーカイブされ、TypeScript 7 として
  `microsoft/TypeScript` 本体に統合された。Go モジュールは `github.com/microsoft/TypeScript/tsc`、
  コマンド名は `tsgo` ではなく `tsc`。コードは `internal/` 配下なのでライブラリとしては import できない。
  Go モジュール用のタグは切られていないため、固定するのは pseudo-version になる。
  なお `packages/typescript-wasip1-wasm` に実験的な wasip1 ビルドがあり、WASM 埋め込みの候補になる。
  npm では `typescript@7.x` として公開されており、中身は `@typescript/typescript-<os>-<cpu>`（20 プラットフォーム）の
  ネイティブバイナリと `lib.*.d.ts`。Node.js なしで直接起動できることを確認した。
- **Biome**: npm の `@biomejs/biome` は `@biomejs/cli-<os>-<cpu>`（10 プラットフォーム）のネイティブバイナリを持つ。
  WASM 版の `github.com/wasilibs/go-biome/v2` は `cmd/biome` 以外が `internal/` で、バージョンも npm 版より遅れている
  （2026-12 時点で npm 2.6.10、go-biome 2.5.1）。
- **npmgo**: `package-lock.json` からのインストール、tarball キャッシュ、esbuild プラグインを持つ。
  ロックファイルの生成（依存解決）は持たないので、`add` / `update` は gofront 側で実装する。

### ロックファイル

`package-lock.json`（lockfileVersion 3）互換で書き出す。理由は 2 つある。

- npmgo がそのまま読める。
- Node.js を使う開発者が同じリポジトリで `npm ci` を使っても壊れない。

独自形式のほうが実装は楽だが、npm との相互運用を捨てるほどの利点はない。

### 設定

まずは規約 + CLI フラグで済ませ、設定ファイルは置かない。

- エントリ: `index.html` と、そこから参照される `src/main.tsx`
- 出力: `dist/`
- 公開パス: `--base`（GitHub Pages のプロジェクトページでは `/<repo>/`）
- 環境変数: `GOFRONT_PUBLIC_*` を `import.meta.env` に `define` で注入する

Phase 3 で、設定ファイルはまだ置かないと判断した（Phase 3 の状態を参照）。

## example: `examples/react-pages`

GitHub Pages で公開する React SPA。小さいが、実用上の論点が一通り現れる内容にする。

- React + TypeScript + CSS
- クライアントサイドルーティング（推移的依存を持つ npm パッケージの例も兼ねる）
- `@types/*` を使った型チェックが CI で通ること
- 環境変数の注入（ビルド時刻やコミット SHA の表示）

### 構成

```
examples/react-pages/
├── go.mod              # tool github.com/eukarya-inc/gofront/cmd/gofront
├── package.json
├── package-lock.json   # gofront add で生成
├── tsconfig.json
├── biome.json
├── index.html
└── src/
    ├── main.tsx
    ├── App.tsx
    └── styles.css
```

開発中は `go.mod` の `replace` でリポジトリ内の gofront を参照する。

### GitHub Pages 特有の対応

| 課題 | 対応 |
| --- | --- |
| プロジェクトページは `/<repo>/` 配下で配信される | `build --base` でアセット URL とルーターの basename を揃える |
| SPA のディープリンクが 404 になる | `index.html` を `404.html` としても出力する（`build --spa-fallback`） |
| キャッシュ | エントリ以外のアセットはハッシュ付きファイル名にする |

Actions からデプロイする方式（`actions/deploy-pages`）では Jekyll が動かないので、`.nojekyll` は出力しない。

### デプロイワークフロー

`.github/workflows/pages.yml`。Go 以外をセットアップせず、gofront は `PATH` から Node.js を外して実行する。

```yaml
steps:
  - uses: actions/checkout
  - uses: actions/setup-go
  - uses: actions/configure-pages        # base_path（/<repo>）を得る
  - run: |
      go tool gofront install --frozen   # ロックファイルが古ければ失敗する
      go tool gofront build --base "$BASE_PATH/" --spa-fallback
  - uses: actions/upload-pages-artifact
  - uses: actions/deploy-pages
```

Phase 2 で `gofront check` と `gofront lint` をこの間に入れる。

`actions/*` 自体はランナー内蔵の Node.js で動くが、これは GitHub Actions の実行基盤であり、
プロジェクトが要求する SDK ではない。主張は「リポジトリ側で Node.js / npm をセットアップしない」に限定する。
それを示すため、gofront のステップは `PATH` から Node.js を外した状態で実行し、
`node` が見つからないことを確認するステップも置く。

## フェーズ

各フェーズは完了条件を満たした時点で次に進む。

### Phase 0: 技術検証

CLI を作る前に、組み合わせが成立するかを捨てるつもりのコードで確かめる。

- npm registry からメタデータと tarball を取り、react / react-dom / @types/react を `node_modules/` に展開できる
- esbuild Go API で React + TSX をバンドルできる
- `go run github.com/microsoft/TypeScript/tsc/cmd/tsc@<pseudo-version>` が `node_modules/@types` を解決して型チェックできる
- `go run github.com/wasilibs/go-biome/v2/cmd/biome@v2.5.1` で lint / format できる
- npm 配布のネイティブバイナリ（tsc、Biome）を Node.js なしで直接起動できる
- 上記それぞれの初回・2 回目の所要時間を測る

**完了条件**: Node.js のない環境で、Go だけで React アプリのビルドと型チェックが通るスクリプトがある。

**状態**: 完了（2026-12-10）。結果と再現手順は `spike/phase0/RESULT.md`。

### Phase 1: MVP（ビルドと Pages 公開）

- `cmd/gofront` の骨格（サブコマンド、終了コードの伝播、`--help`）
- `add` / `install`: 最小リゾルバ（semver 解決、`dependencies` / `devDependencies`、重複排除）と
  `package-lock.json` v3 の書き出し、npmgo による復元
- リゾルバの `optionalDependencies` 対応（`os` / `cpu` 付きでロックファイルに全プラットフォーム分を書き、
  インストール時に該当するものだけ展開する）。Phase 2 で tsc と Biome のネイティブバイナリを取るのに必要
- `build`: `index.html` の書き換え、ハッシュ付き出力、`--base`、`--spa-fallback`、`public/` のコピー
- `examples/react-pages` と Pages デプロイワークフロー

**完了条件**: example が GitHub Pages で公開され、その CI で Node.js がセットアップされていない。

**状態**: 完了（2026-12-10）。https://eukarya-inc.github.io/gofront/ で公開した。
Pages ワークフローは Node.js を `PATH` から外した状態で `install --frozen` と `build` を実行して通った。

- `add` / `install` / `build` / `version` を実装した。`add` と `install` は Node.js なしで動き、
  example で生成したロックファイル（41 パッケージ、tsc と Biome の全プラットフォーム分を含む）は
  npm 11 の `--package-lock-only` と、各エントリの version / resolved / integrity / フラグ / os / cpu /
  依存関係まで一致した。
- npmgo は他プラットフォームの optional パッケージも展開してしまうため、gofront がロックファイルを
  ホストのプラットフォーム向けに絞ってから npmgo に渡している。
- `build --base /gofront/ --spa-fallback` の出力を Pages と同じ配信方法（`/gofront/` 配下、
  不明なパスは 404.html）で確認し、ディープリンクの再読み込みまで動いた。
- `remove` は Phase 4 に回した。npmgo は不要になったパッケージを `node_modules/` から消さないため、
  `remove` と合わせて掃除の仕組みが要る。

### Phase 2: コード品質

- `check`: `typescript` のプラットフォーム別パッケージにある `tsc` を直接起動し、エラー出力と終了コードをそのまま返す
- `lint` / `fmt`: `@biomejs/biome` のプラットフォーム別パッケージにある `biome` を直接起動する
- `typescript` / `@biomejs/biome` が package.json にないときは、追加を促すメッセージを出す
- example の CI に `check` と `lint` を入れ、失敗したらデプロイしない

**完了条件**: example に型エラーや lint 違反を入れると CI が落ちる。

**状態**: 完了（2026-12-10）。

- `check` は tsc、`lint` は `biome check`（lint・フォーマット・import 順の検査、書き込みなし）、
  `fmt` は `biome check --write --linter-enabled=false`（フォーマットと import 順だけを直し、lint の修正はしない）を起動する。
  先頭の `-C dir` 以外の引数はそのままツールに渡す。ツールが signal で止まったときは 128 + signal 番号で終わる。
- バイナリは、`typescript` / `@biomejs/biome` の `optionalDependencies` のうち、`node_modules/` にあって
  ホストの os / cpu / libc に合うパッケージから探す。パッケージ名の付け方がツールごとに違う（`-musl` など）ため、名前は組み立てない。
- `typescript` が 6 以前（JavaScript 実装）のときは、7 以降に上げるよう案内する。
- example に型エラーと lint 違反を入れると、`check` と `lint` が終了コード 1 で失敗することを確かめた。
  Pages ワークフローは `build` の前にこの 2 つを実行する。
- Go module 委譲への切り替えは見送った。ネイティブバイナリは tsc が 20、Biome が 10 のプラットフォームに
  あり、gofront が動く主要な環境は揃っている。一方で委譲は初回に数分かかり、tsc は Go 1.27 を要求する。
  必要になったら後続フェーズで扱う。

### Phase 3: 開発体験

- `dev`: esbuild の watch + serve、SSE による Live Reload、SPA フォールバック
- `init --template react`: テンプレートを `embed.FS` から展開し、`go.mod` の `tool` 行まで書く
- 設定ファイル（`gofront.json`）を導入するかの判断

**完了条件**: `go tool gofront init` から `dev` で画面が出るまで、README の手順 3 行で到達できる。

**状態**: 完了（2026-12-10）。

- 手順は `go run github.com/eukarya-inc/gofront/cmd/gofront@latest init myapp`、`cd myapp`、
  `go tool gofront dev` の 3 行になった。`go tool` は go.mod のあるディレクトリでしか使えないので、最初の
  1 回は `go run ...@latest` で起動する。`init` は `go mod init`（go.mod がなければ）と
  `go get -tool` を実行し、gofront の版には実行中の版を記録する。
- `dev` は esbuild の watch でビルドし、出力をメモリから配信する。`index.html` と `public/` は esbuild が
  監視しないため、300ms ごとの更新時刻の確認で拾う。リロードは SSE で送り、ビルドエラーはページ上に重ねて表示する。
  拡張子のないパスにはアプリを返すので、`--spa-fallback` 付きの静的ホストと同じくディープリンクが動く。
- Node.js を外した `PATH` で `init` から `check` / `lint` / `build` / `dev` まで通し、ブラウザで表示、
  保存での自動リロード、エラー表示、`public/` の変更での再読み込みを確認した。
- HMR（状態を保ったままの差し替え）は入れていない。保存するとページ全体を読み込み直す。
- `gofront.json` は導入しない。設定できるのは `--base`、`--outdir`、`--port` などのフラグだけで、
  CI のワークフローなど、コマンドを書く場所に書けば足りる。規約から外れる設定（エントリの場所など）の要望が
  出たときに改めて判断する。

### Phase 4: npm 依存管理の強化

IDEA で「最大の未解決課題」とされている部分。対象はブラウザで動くパッケージに限定する。

- `peerDependencies`、`optionalDependencies`、`overrides`
- `update`（範囲内更新・`--latest`）、`remove`、不要になったパッケージの `node_modules/` からの削除
- `exports` / `browser` フィールドを前提にしたバンドル解決の確認
- ライフサイクルスクリプトは実行しない（実行が必要なパッケージは対象外と明記する）
- 有名パッケージ数十個で `npm install` と解決結果を比較するテスト

**完了条件**: 代表的な React エコシステムのパッケージ群（ルーター、状態管理、UI ライブラリ）で、
npm と同等のロックファイルが生成される。

**状態**: 完了（2026-12-10）。

- 比較テスト（`go test -tags npmcompat ./internal/npm`）を作った。ルーター、状態管理、MUI、Radix + Tailwind 系、
  Ant Design / Chakra / styled-components、フォームとチャート、three.js と地図、開発ツール、ライブラリ型の
  peerDependencies、overrides の 10 組（ロック 752 エントリ）を npm 11 の `--package-lock-only` と比べ、
  すべて一致した。npm が必要なので CI では動かさない。
- 一致させるために直したこと: npm の `peer` フラグ（peer 依存を通ってしか届かないパッケージ）と、
  配置の順序（Arborist と同じく、node_modules での深さ → ロケール順の場所 → 依存名の順で処理する）。
- プロジェクト自身の `peerDependencies` をインストールする（npm 7+ と同じ。optional なものは除く）。
- `overrides`: 全体への置き換え、パッケージ配下への置き換え（`"."` を含む）、`"$name"` を扱う。直接依存と矛盾する
  override は npm と同じくエラーにする。バージョン付きのキー（`"foo@1"`）は未対応で、エラーにする。
  ロックには宣言どおりの範囲を書き、override の追加・変更・削除は「ロックの各依存が、override 後の範囲を満たすか」の
  確認で検出して再解決する。
- `remove`、`update`（範囲内の更新。`--latest` で範囲外の最新にして `^<version>` を保存）を追加し、
  変わった直接依存のバージョンを表示する。
- `install` のあと、ロックにないパッケージと、行き先のない `.bin` のリンクを `node_modules/` から消す。
- インストールスクリプトを持つパッケージは、実行しなかったことを名前つきで表示する。
- `.npmrc`（プロジェクトと `~/.npmrc`）の `registry`、スコープ別の registry、ホストごとのトークンを読む。
  npmgo はすべてのリクエストに同じトークンを付けるため、認証が要る tarball は gofront がそのホストのトークンで
  npmgo のキャッシュに入れ、整合性を確かめてから npmgo に渡す。ミラーを設定したときは、
  registry.npmjs.org の tarball URL をミラーに置き換えてダウンロードする（npm の replace-registry-host と同じ）。
- `exports` の `browser` / `import` 条件と、`exports` のないパッケージの `browser` フィールドで
  ブラウザ向けのファイルが選ばれることをテストで確かめた（esbuild の解決）。
- npm と配置が変わりうる既知の差: npm の REPLACE（古いコピーの場所に、全利用者が受け入れる新しいコピーを
  入れ替える処理）は未実装で、gofront は新しいほうを入れ子にする。また、パッケージ配下の override を、
  npm は peer を通じて共有されるパッケージ（`@mui/material` 配下の `@emotion/react` など）にも適用するが、
  gofront は配下だけに適用する。どちらも依存関係を満たす正しいツリーにはなる。

### Phase 5: Go バックエンドとの統合

- `build --target web`: フロントエンドを `embed.FS` で Go バイナリに埋め込む
- `dev` で Go の API サーバーへのプロキシ
- 2 つ目の example として、Go API + React の単一バイナリアプリ（Cloud Run などへのコンテナ配布）
- `test`: chromedp による E2E

**完了条件**: `go build` 一回で、フロントエンド込みの単一バイナリができる。

**状態**: 完了（2026-12-10）。

- `build --target web` と、それを配信する公開パッケージ `github.com/eukarya-inc/gofront/web` を作った。
  `web.Handler(embed.FS, "dist")` が、esbuild がハッシュを付けたファイルを 1 年キャッシュし、ほかは ETag で
  再検証させ、拡張子のないパスと `.html` のパスには `index.html` を返す（クライアントサイドルーティング。dev と同じ）。
- 完了条件の達成のしかた: ページのビルドは `//go:generate go tool gofront build --target web` に置き、
  `go generate` のあと `go build` 一回で、ページ込みの単一バイナリになる。`go build` はページを作れないので、
  ビルドを Go のコマンドに寄せるにはこの 2 段が要る。代わりに、`--target web` は `dist/.gitignore`
  （ビルド結果を無視し、自分だけ残す）を書く。これをコミットすれば、クローン直後でも `//go:embed all:dist` が
  通り、`go build` や `go vet` が失敗しない。その状態のページは、ビルド方法を示す 503 を返す。
- `dev --proxy /api=:8080`（繰り返し可）: パスとその下を、パスも Host も変えずに別サーバーへ転送する。
  WebSocket とストリーミングも通る。転送先が落ちていれば、502 で「サーバーは動いているか」を示す。
- `test`: `dist/` を `--target web` でビルドしてから `go test`（既定は `./...`）を実行する。E2E は公開パッケージ
  `github.com/eukarya-inc/gofront/e2e`（`Serve` と `Browser`）で、chromedp v0.24 の新しい API を使う。
  Chrome がなければ、素の `go test` ではスキップし、`gofront test` では失敗にする。
  （Phase 7 で、`gofront test` はフロントエンドの単体テストだけを動かすように変えた。E2E は、ビルドしてから
  `go test` で動かし、`CI` があれば失敗にする。）
- 2 つ目の example `examples/fullstack`: Go の JSON API と React の Todo アプリ。distroless のイメージは約 8 MB。
  CI で、Node.js を PATH から外したまま install、check、lint、test（API テストと Chrome での E2E）、
  `go generate`、`go build`、`docker build` まで行う。react-pages にも E2E を足し、Pages の workflow で実行する。
- `dev --go .`: Go のメインパッケージをビルドし、`$PORT` に空きポートを入れて起動する。ターゲットなしの
  `--proxy /api` はそこへ転送する。そのパッケージが依存するメインモジュール（とローカルに replace した
  モジュール）の Go ファイルと go.mod・go.sum を監視し、変更があればビルドし直して、成功したら再起動してから
  ページを再読み込みさせる。ビルドしている間は古いサーバーが動き続け、再起動の間の API リクエストは
  502 にせず待たせる。コンパイルエラーはページの上に出す。
- `init --template fullstack`: react テンプレートに、Go のサーバー（`web.Handler` で埋め込み、`/api/hello`）、
  API テスト、E2E テスト、`dist/.gitignore`、Dockerfile を足したもの。テンプレートの Go ファイルは
  gofront 自身のモジュールでコンパイルされないよう `*.go.tmpl` で持ち、書き出すときに拡張子を戻す。
  書き出したあと `go mod tidy` で chromedp などを go.mod に入れる。
- `web.Handler` の圧縮: 1 KiB 以上のテキスト（HTML、JS、CSS、JSON、SVG、ソースマップ、Wasm など）を、
  受け付けるクライアントに gzip で返す。ファイルごとに最初のリクエストで一度だけ圧縮してメモリに持つ。
  標準ライブラリにない Brotli と zstd は、依存を増やさないために見送った。

### Phase 6: Wails v3 によるデスクトップアプリ

Wails のビルド（`wails3 build` / `wails3 dev`）を入口にし、その中のフロントエンドの工程を gofront が受け持つ。
gofront の `build --target` に Wails を取り込む形にはしない。Wails はアプリのバンドル（.app、DMG、NSIS、MSIX、
AppImage など）、署名、アップデーターまで持っていて、作り直す理由がないため。`wails3` も
`go get -tool github.com/wailsapp/wails/v3/cmd/wails3` で入るので、Go SDK だけで済むことは変わらない。
`wails3` と Wails のライブラリは同じモジュールなので、アプリの `go.mod` で Wails を上げれば両方そろって上がる。

- `init --template wails`: Wails のプロジェクト（`main.go`、サービス、`wails.yaml`）と、gofront で動く
  `frontend/`（React + TypeScript）を書き出し、`wails3` と gofront を tool に入れる。
- `wails.yaml` の `frontend.install`、`build`、`dev` を `go tool gofront ...` にする。Wails はこれらを
  `frontend/` で実行する。
- `dev`: `wails3 dev` が予約したポートを `WAILS_VITE_PORT` で受け取り、そのポートで待ち受ける（実装済み）。
- 型付きイベント: Wails の Vite プラグイン（`@wailsio/runtime/plugins/vite`）と同じことをする esbuild プラグイン。
  なくても、型なしのイベントは使える。
- 2026-12-10 に v3.1.0 で試した結果:
  - `wails.yaml` で `wails3 dev` を動かすと、ウィンドウにページが出る。Go のサービス呼び出しとイベントも動き、
    ページの編集でウィンドウが自動で再読み込みされる（`wails://` を通しても SSE が届く）。Go の編集では
    Wails がアプリを作り直して再起動する。
  - `wails3 build` で .app ができる。`CGO_ENABLED=0` を付けると、Wails が `purego` のバックエンドを選び、
    C コンパイラなしで .app ができて起動する。
- 制約:
  - `wails.yaml` 形式は実験中で、`WAILS_EXP_USE_WAKE=1` が要る。Wails の標準（Taskfile 形式）では
    `build/Taskfile.yml` の npm の部分を書き換える必要があり、`wails3 update build-assets` で戻るおそれがある。
  - macOS と Linux の `purego` バックエンドも実験中。使わない場合は C コンパイラ（macOS は Xcode の
    Command Line Tools）が要る。Linux では、どちらでも実行時に GTK と WebKitGTK が要る。
  - Wails のライブラリと `wails3` で、アプリの `go.mod` の間接依存が多くなる（試したサンプルで 138 件）。

**完了条件**: `init --template wails` で作ったプロジェクトで、Node.js なしに `wails3 dev` と `wails3 build`
（`CGO_ENABLED=0`）が通り、macOS の .app と Windows の exe ができる。

**状態**: 完了（2026-12-11）。

- `init --template wails`: `main.go`、`greetservice.go`、`wails.yaml`、`frontend/`（React + TypeScript）を書き出し、
  `go get github.com/wailsapp/wails/v3@latest` と `go get -tool .../cmd/wails3` のあと `go mod tidy` し、
  `wails3 generate bindings` でバインディングを作ってから `frontend/` に npm パッケージを入れる。
  `@wailsio/runtime` の版は、入った Wails の版にそろえて package.json に書く。
- 型付きイベント: `bindings/` に生成されたイベント型のモジュールがあれば、esbuild のプラグインで
  `@wailsio/runtime` から読み込ませる（Wails の Vite プラグインと同じ）。
- `examples/desktop`: このテンプレートで作ったアプリ。CI で Node.js を PATH から外し、`CGO_ENABLED=0` で
  Linux、Windows、macOS 向けにビルドする。
- 確かめたこと（macOS）: `wails3 dev` でウィンドウが開き、ページと Go の編集で再読み込みと再起動が起きる。
  `CGO_ENABLED=0` で作った .app が起動する。Wails のサーバーモード（`-tags server`）でブラウザから開き、
  Go のメソッド呼び出しとイベントが動く。Windows の exe と Linux のバイナリはビルドだけ確かめ、
  実行はしていない。
- E2E: テンプレートの `tests/` に、アプリを Wails のサーバービルド（`-tags server`）で動かして headless Chrome で
  操作するテストを置く。Wails の公式ガイドが Playwright で勧めるのと同じ形を、Go だけでやる。そのために
  `e2e.ServeProgram`（Go のプログラムをビルドして空きポートで起動する）と `e2e.RequireBuilt`、
  `gofront test -frontend frontend`（ページのフォルダとモジュールのフォルダが違うとき）を足した
  （Phase 7 で `gofront test` が `go test` を動かさなくなり、`-frontend` は外した）。
  テストを別パッケージに置くのは、package main のテストバイナリ（デスクトップ用のビルド）を作らないため。
  `go test ./...` は package main もコンパイルするので、C コンパイラなしでは `-tags purego` を付ける。

### Phase 7: ブラウザで動くフロントエンドの単体テスト

Vitest のブラウザモードに近い形で、TypeScript の単体テストを headless Chrome の中で動かす。Node.js の上で
DOM をまねる（jsdom）のではなく、本物のブラウザで動かすので、Node.js なしで済み、ブラウザとの違いも出ない。

- `gofront test` が、`*.test.ts(x)` と `*.spec.ts(x)` を見つけたら、esbuild でテストファイルごとにバンドルし、
  Chrome のタブで一つずつ動かして結果を出す。Chrome は E2E と同じものを使う。
- `gofront test` は単体テストだけを動かし、`go test` は動かさない（Vitest と同じく、フロントエンドのテストの
  入口にする）。引数はファイルの絞り込み、`--timeout` はファイルごとの上限。E2E を含む Go のテストは、
  ページをビルドしてから（`gofront build` か `go generate`）`go test` で動かす。
- テストの API は `gofront:test` モジュールで渡す。Vitest の書き方に寄せる（`describe`、`test`／`it`、
  `beforeEach` などのフック、`expect` のよく使うマッチャー、`vi.fn` と `vi.spyOn`）。完全な互換は目指さない。
  フックはグローバルにも置き、Testing Library の自動の後片付けが動くようにする。
- `userEvent`（`click`、`dblClick`、`hover`、`type`、`clear`、`keyboard`）は、ページの中で DOM のイベントを
  作るのではなく、gofront が Chrome DevTools Protocol で本物の入力として送る（Vitest のブラウザモードの
  provider と同じ考え方）。
- 型は、`gofront install`（と `add`、`check`）が `node_modules/@types/gofront__test` に書き、テンプレートの
  tsconfig.json が `"types": ["gofront__test"]` で読み込む（TypeScript 6 からは `types` の既定が空で、
  `@types` の下を自動では読まない）。tsc でもエディタでも効き、`src/` にファイルは増えない。install の
  prune はこのパッケージを残す。
- テンプレートに、アプリのコンポーネントを描画してクリックするテストを置く。
- 後回し: ウォッチモード、`vi.doMock` と `vi.importActual`、スナップショット、カバレッジ。
- 追加（2026-12-11）: `-t` でテスト名を正規表現で絞り込む（どのテストにも当たらなければ失敗にする）。
  `vi.useFakeTimers` などの偽のタイマーは、Vitest の既定と同じく `setTimeout`、`setInterval`、その clear と
  `Date` を差し替え、ランナー自身の待ち（テストのタイムアウト、`userEvent`）は差し替える前の関数を使う。
  失敗したテストには、バンドルのソースマップを Go 側で読み、スタックのうち gofront と `node_modules` の外に
  ある最初の場所を `at src/App.test.tsx:12:5` の形で出す。

**完了条件**: `init` で作ったプロジェクトで、Node.js なしに `gofront test` がコンポーネントのテストを
Chrome で動かし、失敗したテストを名前とメッセージで示す。

**状態**: 完了（2026-12-11）。

- テストファイルごとに、esbuild で「ランタイム → テストファイル → 実行」の順に読み込むバンドルを作り、
  gofront が立てたローカルのサーバーから Chrome のタブで開く。結果は、ページが解決する Promise から受け取る。
  `public/` もルートで配る。`import.meta.env.MODE` は `test`。
- 出力は `go test` に寄せる。通ったファイルは1行、失敗したファイルはテスト名とメッセージとコンソール出力。
  スタックトレースはバンドルの位置しか指さないので出さない。読み込みで投げたファイルや、終わらないファイルも
  失敗として出す。ビルドできないファイル（Playwright の `*.spec.ts` など）は、そのファイルだけ失敗にする。
- E2E の `e2e` パッケージは、Chrome やビルド済みのページがないとき、`CI`（または `GOFRONT_E2E=1`）があれば
  失敗にし、なければスキップする。以前は `gofront test` が付ける `GOFRONT_TEST=1` で決めていた。
- `userEvent` は、ページがバインディング（`Runtime.addBinding`）で gofront に頼み、gofront が
  `Input.dispatchMouseEvent` などで送る。イベントの `isTrusted` は true になる。
- React は、ページがテスト環境だと宣言すると（`IS_REACT_ACT_ENVIRONMENT`）、`act()` の外の更新を警告する。
  本物の入力は `act()` を通らないので、ランタイムは宣言せず、テンプレートは `flushSync` で描画する。
  Testing Library は読み込み時に宣言するので、`userEvent` の間だけ宣言を外す（vitest-browser-react と同じ）。
  Testing Library の `render`、`screen` と自動の後片付けが動くことを確かめた。
- テンプレート: `react` はボタンのクリック、`fullstack` は `fetch` を `vi.spyOn` で差し替えて API の結果と
  エラーを確かめる。`wails` はバインディングと `@wailsio/runtime` を `vi.mock` で差し替え、Go なしで
  挨拶のフォームを確かめる。
  examples の `react-pages`（ルーティング）と `fullstack`（Todo の追加・完了・削除）にもテストを置き、CI で動かす。
- `vi.mock`: Vitest は構文木を書き換えて `vi.mock` を import より前に持ち上げる。gofront は、テストファイルの
  トップレベルにある `vi.mock` と `const x = vi.hoisted(...)` の文を取り出して別のモジュールに移し、バンドルの
  入口でテストファイルより先に読み込む（移す先は、同じファイルに `?gofront-mocks` を付けた別のモジュールで、
  `vi.hoisted` の名前はテストファイルが import し直す）。文の切り出しには自前の字句解析を使わない。行頭から
  始まる `vi.mock(` と `vi.hoisted` の宣言のうち、それより前の部分が構文として読める（コメントや
  テンプレートの中ではない）ものを探し、そこから 1 行ずつ広げて esbuild が構文として読めたところを
  文の終わりとする。正規表現や JSX の中身を気にしなくてよく、元の行番号も変えない。テストファイルは esbuild の
  通常の解決で読むので、tsconfig の設定（`jsxImportSource` など）もそのまま効く。
  `vi.mock` のパスはテストファイルから import と require の両方で解決し、バンドルの中でそのモジュールを指す
  import をすべてモックに向ける。モックは、本物のモジュールが export する名前を esbuild のメタファイルで調べ、
  同じ名前を持つ ES モジュールにする。値はファクトリーが済んだときに入るライブバインディングなので、それより
  先に読み込まれたモジュールも、使う時点では値を見る。ファクトリーは、移したモジュールの終わりで top-level await を使って順に
  すべて実行する（そのためテストのバンドルは ES2022 にした）。Vitest は最初の import のときに実行するので、
  ここは違う。`importOriginal` は本物のモジュールを動的 import で読む。本物が CommonJS のときは、ファクトリーの
  `default` を `module.exports` にし、ほかの名前をそこに足す（関数を export するパッケージのため）。Wails の `eventcreate`
  （`wailsTypedEvents` がランタイムに足すイベントの型）は、モックではなく本物のランタイムを読む。
  ファクトリーなしでは、関数、クラスのメソッド、プレーンなオブジェクトの関数を `vi.fn()` にした自動モックにする。

### Phase 8: Cloudflare Workers（Go のエッジ）

Go で書いた Worker（[workers-go](https://github.com/syumai/workers-go)）と、gofront で作るフロントエンドを、
Node.js なしに Cloudflare Workers で動かす。workers-go のテンプレートは、ビルドとローカル実行とデプロイを
Wrangler（Node.js）に任せている。gofront はそれぞれを次のように置き換える。

| 工程 | Wrangler | gofront |
| --- | --- | --- |
| ビルド | `workers-assets-gen` + `GOOS=js GOARCH=wasm go build`、esbuild でまとめる | 同じ 2 つを gofront が実行する。まとめずにモジュールのまま使う |
| ローカル実行 | Node.js の Wrangler（Miniflare）が workerd を動かす | npm の `workerd` のネイティブバイナリ（5 プラットフォーム）を直接起動する |
| デプロイ | `wrangler deploy` | Cloudflare の API を Go から呼ぶ |

- 設定は Wrangler と同じく `wrangler.json`、`wrangler.jsonc`、`wrangler.toml` の順に探し、その一部を読む（`name`、`compatibility_date`、`compatibility_flags`、`vars`、`assets`、
  `workers_dev`、`kv_namespaces`、`d1_databases`、`r2_buckets`）。後から Wrangler に移れるように、形式は合わせる。
- グルー（`worker.mjs`、`runtime.mjs`、`wasm_exec.js`）は、プロジェクトが使う workers-go の
  `cmd/workers-assets-gen` を `go run` で動かして作る。`wasm_exec.js` は Go 本体のものに workers-go が手を入れた
  ものなので、workers-go のバージョンに合わせる。
- `dev --worker .`: `--go` と同じ仕組み（ビルド、起動、変更で再起動、プロキシ）で、Go の代わりに Wasm を
  ビルドし、workerd を起動する。workerd の設定（capnp のテキスト）は gofront が書く。`vars` と `.dev.vars` を
  環境変数として渡す。振り分けは本番と同じにする。`assets.run_worker_first` のパスは先に workerd に回し、
  次にフロントエンドのファイルが答え、どれにも当たらないものは workerd に回す。ただし、
  `not_found_handling` が `single-page-application` か `404-page` のときのナビゲーション
  （`Sec-Fetch-Mode: navigate`）は、Worker を通さずにページか `404.html` を返す（`compatibility_date` が
  2025-04-01 以降の動き）。KV、D1、R2 は Miniflare が実装しているもので、workerd
  単体にはないので、dev では使えない（`dev --go .` のネイティブ実行と同じく、テストでは差し替える）。
- `deploy`: フロントエンドをビルドし、静的アセットを直接アップロードの API（BLAKE3 のハッシュによる
  マニフェスト、バケットごとのアップロード）で送ってから、Worker のモジュールと Wasm を multipart で送り、
  workers.dev を有効にする。認証は `CLOUDFLARE_API_TOKEN` と `CLOUDFLARE_ACCOUNT_ID`。
- `init --template workers`: React のフロントエンドと、`/api/` を答える Go の Worker。

**完了条件**: `init --template workers` で作ったプロジェクトで、Node.js なしに `dev --worker .` で画面と
API が動き、`deploy` で workers.dev に公開できる。

**状態**: 実装済み。`dev --worker .` で画面と API が動くこと、`deploy --dry-run` までは確かめた
（Worker の Wasm は 5.6 MiB、gzip で 1.6 MiB）。`deploy` は Cloudflare の API を模したテストサーバーで
確かめただけで、実際のアカウントへの公開はまだ。`examples/edge` を CI で workerd まで動かす。
- dev の `assets.run_worker_first` は `"/api/*"` のようなパスだけを受け付ける。`true` や `"/*"` は、Worker が
  アセットのバインディングでページを返す形になり、dev にはそのバインディングがないので断る。
- `deploy` のアップロードは Worker の設定を置き換えるので、gofront が送らないキー（Durable Objects、
  サービスバインディング、`routes`、`env` など）があれば、本番から消さないように止める。`_headers`、
  `_redirects`、`.assetsignore` もまだ適用しないので止める。

### 後続フェーズ（IDEA の範囲）

Phase 8 までの CLI 体系の上に追加する。

| 対象 | 技術 | 補足 |
| --- | --- | --- |
| Workers の dev で KV、D1、R2 | workerd に、KV、D1、R2 の API を答えるローカルのサービスをつなぐ（方式は未調査） | Miniflare が JavaScript で実装している部分。今は dev で使えない |
| Workers の deploy で送る設定 | Cloudflare の API | Durable Objects（マイグレーションを含む）、サービスバインディング、Queues、`routes`、`env`、`_headers` と `_redirects`。今は止めて Wrangler に任せる |
| プラグイン | wazero | |
| ローカル AI | ONNX Runtime / Python Sidecar | |
| モバイル | Wails v3 Mobile | 追加 SDK が必要 |

## リスクと未決事項

| 項目 | 内容 | 対応 |
| --- | --- | --- |
| ネイティブバイナリのない環境 | tsc は 20、Biome は 10 プラットフォーム分しか npm で配布されていない | Go module 委譲を予備にする |
| npm パッケージ構成の変更 | プラットフォーム別パッケージの名前やバイナリの置き場所が変わると起動できなくなる | パッケージ名とパスの対応を gofront に持ち、`check` のテストで検出する |
| Go module 委譲（予備）の制約 | tsc の Go モジュールにはタグがなく、`go 1.27` を要求する。初回は tsc で約 3 分、Biome で約 35 秒かかる。タグ名で指定すると毎回約 60 秒かかる | pseudo-version で固定し、`go install` で事前ビルドしておく（Phase 0 で確認済み） |
| npm 依存解決の正しさ | npm と解決結果が違うと、動かないバンドルや型エラーになる | Phase 4 の比較テストで担保する |
| React Fast Refresh | 未対応。Live Reload で代替する | 需要が出たら esbuild プラグインで検討する |
| フロントエンドの単体テスト | Node.js なしの成熟した選択肢がない | Phase 7 で、Chrome の中で動かす Vitest 風のランナーを gofront に持つ |
| npmgo の成熟度 | 個人プロジェクトで利用者が少ない | インターフェースを薄く挟み、差し替え可能にしておく |
