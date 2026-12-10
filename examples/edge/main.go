//go:build js && wasm

// Command edge is the app's API: a Cloudflare Worker written in Go with
// workers-go. Cloudflare serves the page (dist/) in front of it.
//
//	go tool gofront dev --worker .   # develop: the Worker runs in workerd
//	go tool gofront deploy           # build both and deploy to Cloudflare
package main

import (
	"github.com/syumai/workers-go"
	"github.com/syumai/workers-go/cloudflare"
)

func main() {
	workers.Serve(newHandler(cloudflare.Getenv))
}
