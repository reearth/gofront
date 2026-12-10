package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWailsTypedEvents(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", `<html><head></head><body><script type="module" src="/src/main.ts"></script></body></html>`)
	write("src/main.ts", "import { Events } from '@wailsio/runtime';\nconsole.log(Events.On);\n")
	write("node_modules/@wailsio/runtime/package.json", `{"name":"@wailsio/runtime","type":"module","main":"./dist/index.js"}`)
	write("node_modules/@wailsio/runtime/dist/index.js", "import * as Events from './events.js';\nexport { Events };\n")
	write("node_modules/@wailsio/runtime/dist/events.js", "export function On() { return 'EVENTS_ON'; }\n")
	bundle := func() string {
		t.Helper()
		res, err := Build(Options{Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res.Files {
			if strings.HasSuffix(f.Path, ".js") {
				b, _ := os.ReadFile(filepath.Join(res.OutDir, f.Path))
				return string(b)
			}
		}
		t.Fatal("no js")
		return ""
	}

	// Before the bindings exist, the runtime is bundled as it is.
	if js := bundle(); !strings.Contains(js, "EVENTS_ON") || strings.Contains(js, "EVENT_TYPES") {
		t.Errorf("without bindings:\n%s", js)
	}
	write("bindings/github.com/wailsapp/wails/v3/internal/eventcreate.ts", "(globalThis as any).types = 'EVENT_TYPES';\n")
	if js := bundle(); !strings.Contains(js, "EVENTS_ON") || !strings.Contains(js, "EVENT_TYPES") {
		t.Errorf("with bindings:\n%s", js)
	}
}
