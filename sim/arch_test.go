package sim_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestArchitectureImports enforces the 9-workstream modularity boundaries across the repository:
//   - data/ must never import sim, client, ai, mapgen, telemetry, or raylib
//   - mapfmt/ and mapgen/ must never import sim, client, ai, telemetry, or raylib
//   - sim and sim/* must never import raylib, client, ai, or telemetry
//   - sim/combat, sim/capture, sim/econ must not import sibling sim/* packages or parent sim
//   - sim/nav and sim/path must only depend on vec, data, and sim/terrain (never combat/econ/capture/phys/sim)
//   - ai and ai/* must never import client, raylib, telemetry, or sim/phys, sim/econ, sim/capture, sim/combat
//   - telemetry/ must never import client, ai, or raylib
//   - client/render/models/ must stay self-contained (only raylib and vec; never sim, data, ai, or client/ui)
//   - third-party physics backends may only be imported inside sim/phys/<backend>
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
			if name == ".git" || name == "vendor" || name == ".rts-logs" {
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

			// 1. data/ isolation
			if strings.HasPrefix(rel, "data/") {
				if strings.Contains(path, "/sim") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") ||
					strings.Contains(path, "/mapgen") ||
					strings.Contains(path, "/telemetry") ||
					strings.Contains(path, "raylib") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// 2. mapfmt/ and mapgen/ isolation
			if strings.HasPrefix(rel, "mapgen/") || strings.HasPrefix(rel, "mapfmt/") {
				if strings.Contains(path, "/sim") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") ||
					strings.Contains(path, "/telemetry") ||
					strings.Contains(path, "raylib") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// 3. sim / sim/* isolation from client, raylib, ai, telemetry
			if rel == "sim" || strings.HasPrefix(rel, "sim/") {
				if strings.Contains(path, "raylib") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") ||
					strings.Contains(path, "/telemetry") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// 4. sim/combat, sim/capture, sim/econ leaf subsystem isolation
			if strings.HasPrefix(rel, "sim/combat/") ||
				strings.HasPrefix(rel, "sim/capture/") ||
				strings.HasPrefix(rel, "sim/econ/") {
				if strings.HasSuffix(path, "/sim") ||
					strings.Contains(path, "/sim/phys") ||
					strings.Contains(path, "/sim/terrain") ||
					strings.Contains(path, "/sim/path") ||
					strings.Contains(path, "/sim/nav") ||
					strings.Contains(path, "/sim/combat") ||
					strings.Contains(path, "/sim/capture") ||
					strings.Contains(path, "/sim/econ") {
					t.Errorf("subsystem cross-import in %s: %q", rel, path)
				}
			}

			// 5. Pathfinding & Navigation (sim/path, sim/nav) isolation
			if strings.HasPrefix(rel, "sim/path/") || strings.HasPrefix(rel, "sim/nav/") {
				if strings.HasSuffix(path, "/sim") ||
					strings.Contains(path, "/sim/phys") ||
					strings.Contains(path, "/sim/combat") ||
					strings.Contains(path, "/sim/capture") ||
					strings.Contains(path, "/sim/econ") {
					t.Errorf("navigation cross-import in %s: %q", rel, path)
				}
			}

			// 6. AI isolation
			if strings.HasPrefix(rel, "ai/") {
				if strings.Contains(path, "raylib") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/telemetry") ||
					strings.Contains(path, "/sim/phys") ||
					strings.Contains(path, "/sim/econ") ||
					strings.Contains(path, "/sim/capture") ||
					strings.Contains(path, "/sim/combat") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// 7. Telemetry isolation
			if strings.HasPrefix(rel, "telemetry/") {
				if strings.Contains(path, "raylib") ||
					strings.Contains(path, "/client") ||
					strings.Contains(path, "/ai") {
					t.Errorf("forbidden import in %s: %q", rel, path)
				}
			}

			// 8. Model Design (client/render/models/) isolation
			if strings.HasPrefix(rel, "client/render/models/") {
				if strings.Contains(path, "/sim") ||
					strings.Contains(path, "/data") ||
					strings.Contains(path, "/ai") ||
					strings.Contains(path, "/telemetry") ||
					strings.Contains(path, "/mapgen") ||
					strings.Contains(path, "/mapfmt") ||
					strings.Contains(path, "/client/ui") {
					t.Errorf("forbidden import in model package %s: %q", rel, path)
				}
			}

			// 9. Third-party physics backend isolation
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
