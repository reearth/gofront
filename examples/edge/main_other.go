//go:build !(js && wasm)

package main

import (
	"os"

	"github.com/syumai/workers-go"
)

// Outside Wasm the Worker is a plain HTTP server on $PORT, with the
// process's environment for its variables: go build and go test work, and
// gofront dev --go . runs it without workerd.
func main() {
	workers.Serve(newHandler(os.Getenv))
}
