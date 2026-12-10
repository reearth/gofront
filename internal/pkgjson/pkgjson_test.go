package pkgjson

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetDepKeepsOrderAndIndent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "package.json")
	in := "{\n\t\"name\": \"app\",\n\t\"devDependencies\": {\n\t\t\"zod\": \"^3.0.0\",\n\t\t\"react\": \"^18.0.0\"\n\t},\n\t\"scripts\": {}\n}\n"
	if err := os.WriteFile(path, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	// Moving react from dev to prod adds the group at the end and sorts names.
	if err := f.SetDep(Dependencies, "react", "^19.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetDep(Dependencies, "csstype", "^3.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	want := "{\n\t\"name\": \"app\",\n\t\"devDependencies\": {\n\t\t\"zod\": \"^3.0.0\"\n\t},\n\t\"scripts\": {},\n\t\"dependencies\": {\n\t\t\"csstype\": \"^3.0.0\",\n\t\t\"react\": \"^19.0.0\"\n\t}\n}\n"
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteDoesNotEscapeRanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "package.json")
	if err := os.WriteFile(path, []byte(`{"devDependencies":{"typescript":">=5 <6"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetDep(DevDependencies, "zod", "^3.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), `">=5 <6"`) {
		t.Errorf("range was escaped:\n%s", got)
	}
}

func TestSetDepDropsEmptiedGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "package.json")
	if err := os.WriteFile(path, []byte(`{"name":"app","devDependencies":{"a":"1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SetDep(Dependencies, "a", "1"); err != nil {
		t.Fatal(err)
	}
	if deps, _ := f.Deps(DevDependencies); len(deps) != 0 {
		t.Errorf("devDependencies = %v", deps)
	}
	if _, ok := f.root.values[DevDependencies]; ok {
		t.Error("empty devDependencies was kept")
	}
}
