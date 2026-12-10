// Command gofront develops and builds TypeScript / React frontends with Go as
// the only required SDK.
//
// Install it as a tool of your module and run it through the go command:
//
//	go get -tool github.com/eukarya-inc/gofront/cmd/gofront
//	go tool gofront build
package main

import (
	"os"

	"github.com/eukarya-inc/gofront/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
