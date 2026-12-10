// Command desktop is a desktop app: a Go backend and a React page in a
// native window, built with Wails and gofront.
//
//	WAILS_EXP_USE_WAKE=1 go tool wails3 dev     # develop: reloads on save
//	WAILS_EXP_USE_WAKE=1 go tool wails3 build   # the app in bin/
package main

import (
	"embed"
	"log"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// assets is the page as built by gofront (wails.yaml runs it). Until then
// it holds only the .gitignore that keeps the folder in git.
//
//go:embed all:frontend/dist
var assets embed.FS

func init() {
	// Typed events: the bindings give the page the type of the data.
	application.RegisterEvent[string]("time")
}

func main() {
	app := application.New(application.Options{
		Name: "desktop",
		// The exported methods of services are callable from the page,
		// through the generated frontend/bindings.
		Services: []application.Service{
			application.NewService(&GreetService{}),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "desktop",
		Width:  900,
		Height: 600,
		URL:    "/",
	})
	go func() {
		for {
			app.Event.Emit("time", time.Now().Format(time.RFC1123))
			time.Sleep(time.Second)
		}
	}()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
