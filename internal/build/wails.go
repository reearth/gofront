package build

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// wailsEventCreate is where "wails3 generate bindings" writes the module
// that registers the data types of custom events, relative to the bindings
// folder.
const wailsEventCreate = "github.com/wailsapp/wails/v3/internal/eventcreate"

// wailsTypedEvents does for esbuild what Wails's Vite plugin
// (@wailsio/runtime/plugins/vite) does: the runtime's events module also
// loads the generated module of bindings/ that registers the data types of
// custom events, so that event data arrive as the generated classes. Without
// bindings (before wails3 generate bindings, or outside a Wails project) it
// does nothing, and events carry plain data.
func wailsTypedEvents(dir string) api.Plugin {
	const ns = "gofront-wails-events"
	return api.Plugin{
		Name: "gofront-wails-typed-events",
		Setup: func(b api.PluginBuild) {
			b.OnResolve(api.OnResolveOptions{Filter: `^\./events\.js$`}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
				importer := filepath.ToSlash(a.Importer)
				if !strings.Contains(importer, "/node_modules/@wailsio/runtime/") || filepath.Base(importer) != "index.js" {
					return api.OnResolveResult{}, nil
				}
				// The file is looked for when the runtime is resolved, so
				// under gofront dev bindings that appear later count from the
				// next rebuild of a bundled file; wails3 dev restarts the
				// app (and the page reloads) once it has written them.
				create := eventCreateFile(dir)
				if create == "" {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: filepath.Join(filepath.Dir(a.Importer), "events.js"), Namespace: ns, PluginData: create}, nil
			})
			b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: ns}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
				create := a.PluginData.(string)
				contents := "import " + strconv.Quote(create) + ";\nexport * from " + strconv.Quote(a.Path) + ";\n"
				return api.OnLoadResult{Contents: &contents, ResolveDir: filepath.Dir(a.Path), Loader: api.LoaderJS}, nil
			})
		},
	}
}

// eventCreateFile returns the generated event types module of the project
// in dir, "" when there is none.
func eventCreateFile(dir string) string {
	for _, ext := range []string{".ts", ".js"} {
		p := filepath.Join(dir, "bindings", filepath.FromSlash(wailsEventCreate)+ext)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
