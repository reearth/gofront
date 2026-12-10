// Command server is the program of TestServeProgram: it serves a page on
// $APP_PORT, or answers 404 everywhere with APP_UNBUILT set, like an app
// whose frontend is not built.
package main

import (
	"io"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("APP_UNBUILT") != "" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `<!doctype html><p id="who">served by a program</p>`)
	})
	println("listening")
	http.ListenAndServe("localhost:"+os.Getenv("APP_PORT"), nil)
}
