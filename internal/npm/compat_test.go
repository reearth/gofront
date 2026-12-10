//go:build npmcompat

// The npm compatibility test resolves sets of popular packages with gofront
// and with npm, and compares the locks entry by entry. It needs npm and the
// network, so it runs only with the npmcompat build tag:
//
//	go test -tags npmcompat -run TestNPMCompat -v ./internal/npm
//
// Set GOFRONT_COMPAT=<name> to run one set.
package npm

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var compatSets = []struct {
	name string
	deps []string
	dev  []string
	base string // package.json fields besides the dependencies, if any
}{
	{"routers", []string{"react", "react-dom", "react-router", "@tanstack/react-router", "wouter"}, nil, ""},
	{"state", []string{"react", "react-dom", "zustand", "jotai", "@reduxjs/toolkit", "react-redux",
		"@tanstack/react-query", "swr", "mobx", "mobx-react-lite", "valtio", "immer"}, nil, ""},
	{"mui", []string{"react", "react-dom", "@mui/material", "@mui/icons-material", "@emotion/react", "@emotion/styled"}, nil, ""},
	{"radix-tailwind", []string{"react", "react-dom", "@radix-ui/react-dialog", "@radix-ui/react-dropdown-menu",
		"@radix-ui/react-tooltip", "@headlessui/react", "lucide-react", "clsx", "tailwind-merge", "class-variance-authority"}, nil, ""},
	{"ui-kits", []string{"react", "react-dom", "antd", "@chakra-ui/react", "@emotion/react", "styled-components"}, nil, ""},
	{"forms-charts", []string{"react", "react-dom", "react-hook-form", "zod", "@hookform/resolvers", "recharts",
		"framer-motion", "date-fns", "dayjs", "axios", "lodash-es"}, nil, ""},
	{"3d-maps", []string{"react", "react-dom", "three", "@react-three/fiber", "@react-three/drei", "maplibre-gl", "react-map-gl"}, nil, ""},
	{"tooling", []string{"react", "react-dom"}, []string{"typescript", "@biomejs/biome", "@types/react", "@types/react-dom",
		"@types/three", "@types/lodash-es"}, ""},
	// A library: peers it also uses in development.
	{"peers", []string{"clsx"}, []string{"react", "react-dom", "@types/react"},
		`"peerDependencies": {"react": "^19.0.0", "react-dom": "^19.0.0", "zod": "^4.0.0"}, "peerDependenciesMeta": {"zod": {"optional": true}}`},
	{"overrides", []string{"react", "react-dom", "@mui/material", "@emotion/react", "@emotion/styled", "hoist-non-react-statics"}, nil,
		`"overrides": {"react-is": "19.3.1", "react-transition-group": {"@babel/runtime": "7.26.0"}}`},
}

func TestNPMCompat(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not installed")
	}
	only := os.Getenv("GOFRONT_COMPAT")
	for _, set := range compatSets {
		if only != "" && set.name != only {
			continue
		}
		t.Run(set.name, func(t *testing.T) {
			t.Parallel()
			npmDir := t.TempDir()
			// npm decides the ranges: "npm install --package-lock-only"
			// writes package.json with ^latest, as gofront add does.
			args := append([]string{"install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund"}, set.deps...)
			base := `{"name":"compat","version":"1.0.0"}`
			if set.base != "" {
				base = `{"name":"compat","version":"1.0.0",` + set.base + `}`
			}
			npmRun(t, npmDir, base, args...)
			if len(set.dev) > 0 {
				npmRun(t, npmDir, "", append([]string{"install", "-D", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund"}, set.dev...)...)
			}
			data, err := os.ReadFile(filepath.Join(npmDir, "package.json"))
			if err != nil {
				t.Fatal(err)
			}
			proj, err := ParseProject(data, "compat", nil)
			if err != nil {
				t.Fatal(err)
			}
			want, err := ReadLockfile(filepath.Join(npmDir, "package-lock.json"))
			if err != nil {
				t.Fatal(err)
			}

			var warnings []string
			got, err := Resolve(context.Background(), NewRegistry(DefaultRegistry), proj, ResolveOptions{Warnf: func(f string, a ...any) { warnings = append(warnings, fmt.Sprintf(f, a...)) }})
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range warnings {
				t.Logf("warning: %s", w)
			}
			if !got.InSync(proj) {
				t.Error("gofront's lock is out of sync with package.json")
			}
			if !want.InSync(proj) {
				t.Error("npm's lock is out of sync with package.json by gofront's check")
			}
			if diffs := compareLocks(want, got); len(diffs) > 0 {
				t.Errorf("%d of %d entries differ from npm:\n%s", len(diffs), len(want.Packages), strings.Join(diffs, "\n"))
			} else {
				t.Logf("%d entries match npm", len(want.Packages))
			}
		})
	}
}

func npmRun(t *testing.T, dir, packageJSON string, args ...string) {
	t.Helper()
	if packageJSON != "" {
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(packageJSON), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("npm", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("npm %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// compareLocks lists the differences in the fields that decide what gets
// installed and where.
func compareLocks(want, got *Lockfile) []string {
	type view struct {
		Name, Version, Resolved, Integrity string
		Dev, Optional, DevOptional, Peer   bool
		OS, CPU, Libc                      []string
		Deps, OptDeps, PeerDeps            map[string]string
	}
	norm := func(p *LockPackage) view {
		return view{p.Name, p.Version, p.Resolved, p.Integrity, p.Dev, p.Optional, p.DevOptional, p.Peer,
			p.OS, p.CPU, p.Libc, nilIfEmpty(p.Dependencies), nilIfEmpty(p.OptionalDependencies), nilIfEmpty(p.PeerDependencies)}
	}
	var diffs []string
	for _, loc := range slices.Sorted(maps.Keys(want.Packages)) {
		if loc == "" {
			continue
		}
		g, ok := got.Packages[loc]
		if !ok {
			diffs = append(diffs, fmt.Sprintf("  missing %s@%s", loc, want.Packages[loc].Version))
			continue
		}
		w, gv := norm(want.Packages[loc]), norm(g)
		if !reflect.DeepEqual(w, gv) {
			diffs = append(diffs, fmt.Sprintf("  differs %s:\n    npm:     %+v\n    gofront: %+v", loc, w, gv))
		}
	}
	for _, loc := range slices.Sorted(maps.Keys(got.Packages)) {
		if _, ok := want.Packages[loc]; !ok && loc != "" {
			diffs = append(diffs, fmt.Sprintf("  extra   %s@%s", loc, got.Packages[loc].Version))
		}
	}
	return diffs
}
