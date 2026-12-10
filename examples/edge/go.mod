module github.com/eukarya-inc/gofront/examples/edge

go 1.26

tool github.com/eukarya-inc/gofront/cmd/gofront

require github.com/syumai/workers-go v0.36.0

require (
	github.com/Masterminds/semver/v3 v3.5.0 // indirect
	github.com/chromedp/cdproto v0.161.4 // indirect
	github.com/chromedp/chromedp v0.24.8 // indirect
	github.com/eukarya-inc/gofront v0.0.0-00010101000000-000000000000 // indirect
	github.com/evanw/esbuild v0.28.2 // indirect
	github.com/go-json-experiment/json v0.0.0-20260213210345-44df1a37e875 // indirect
	github.com/klauspost/cpuid/v2 v2.0.9 // indirect
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	github.com/sopranoworks/npmgo v0.5.0 // indirect
	golang.org/x/sys v0.0.0-20220715151400-c0bba94af5f8 // indirect
	lukechampine.com/blake3 v1.5.3 // indirect
)

// The example builds with the gofront in this repository. A project of your
// own drops this line and requires a released version instead.
replace github.com/eukarya-inc/gofront => ../..
