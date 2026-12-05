package sim_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestArchitectureImports enforces the modularity boundaries from PLAN.md:
//   - sim and sim/* must never import raylib, client, or ai
//   - ai and ai/* must never import client or raylib
//   - mapgen must never import sim, client, ai, or raylib
//   - physics libraries may only be imported inside sim/phys/<backend>
func TestArchitectureImports(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}

	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", rel, err)
			return nil
		}

		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)

			// sim / sim/* rules
			if rel == "sim" || strings.HasPrefix(rel, "sim/") {
				if strings.Contains(path, "raylib") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// sim/combat, sim/capture, sim/econ subsystem isolation: must not import sibling sim/* subsystems
			if strings.HasPrefix(rel, "sim/combat/") ||
				strings.HasPrefix(rel, "sim/capture/") ||
				strings.HasPrefix(rel, "sim/econ/") {
				if strings.Contains(path, "/sim/phys") ||
					strings.Contains(path, "/sim/terrain") ||
					strings.Contains(path, "/sim/path") ||
					strings.Contains(path, "/sim/combat") ||
					strings.Contains(path, "/sim/capture") ||
					strings.Contains(path, "/sim/econ") {
					t.Errorf("subsystem cross-import in %s: %q", rel, path)
				}
			}

			// ai / ai/* rules
			if strings.HasPrefix(rel, "ai/") {
				if strings.Contains(path, "raylib") || strings.Contains(path, "/client") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// mapgen rules
			if strings.HasPrefix(rel, "mapgen/") {
				if strings.Contains(path, "/sim") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") ||
					strings.Contains(path, "raylib") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// third-party physics library isolation: nothing outside sim/phys/<backend> may import one
			isPhysLib := !strings.HasPrefix(path, "github.com/whisk/project-aa/sim/phys/") &&
				(strings.Contains(path, "gox2d") ||
					strings.Contains(path, "box2d") ||
					strings.Contains(path, "jakecoffman/cp"))
			if isPhysLib && !strings.HasPrefix(rel, "sim/phys/") {
				t.Errorf("physics library imported outside sim/phys/<backend> in %s: %q", rel, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}
