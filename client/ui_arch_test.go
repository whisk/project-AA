package client

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUIFrameworkArchitecture enforces that screen-space HUD chrome, telemetry panels, menus,
// modals, and world-projected HUD bars/pills go through client/ui widgets rather than calling
// raw rl.DrawRectangle*, rl.DrawLine*, ui.DrawText*, or ui.DrawMonoText directly.
//
// Only an explicit allowlist of pure tactical world-vector / map-canvas files may call the
// specific low-level vector primitives needed for canvas rendering (minimap unit dots, radar
// rings, repair beams, selection marquee/paths, custom cursor reticles, AI spatial overlays).
func TestUIFrameworkArchitecture(t *testing.T) {
	forbidden := map[string]bool{
		"rl.DrawRectangle":        true,
		"rl.DrawRectangleRec":     true,
		"rl.DrawRectangleLines":   true,
		"rl.DrawRectangleLinesEx": true,
		"rl.DrawLine":             true,
		"rl.DrawLineV":            true,
		"rl.DrawLineEx":           true,
		"ui.DrawText":             true,
		"ui.DrawTextBold":         true,
		"ui.DrawMonoText":         true,
	}

	// Explicit per-file allowlist strictly for world-space vector / map-canvas drawing.
	// HUD/menu files (hud.go, inspector_dock.go, alerts.go, telemetry_hud.go, help_overlay.go,
	// snapshot_modal.go, model_sheet.go, screen_*.go, etc.) must have ZERO exemptions.
	canvasAllowlist := map[string]map[string]bool{
		// Live minimap canvas: unit/structure blips and camera viewport rectangle.
		"minimap.go": {
			"rl.DrawRectangle":        true,
			"rl.DrawRectangleLinesEx": true,
		},
		// Tactical selection marquee box and world-projected move/attack/rally path lines.
		"selection.go": {
			"rl.DrawRectangle":      true,
			"rl.DrawRectangleLines": true,
			"rl.DrawLineEx":         true,
		},
		// Custom tactical mouse cursor reticles & key badge.
		"cursors.go": {
			"rl.DrawLineEx":   true,
			"ui.DrawTextBold": true,
		},
		// World-space radar sweep rings, repair beams, attack-move reticle, turret barrel line.
		// Note: all unit/bridge/flag bars & pills use ui.WorldBarStack / ui.WorldPill (no raw rects/text!).
		"tactical_overlays.go": {
			"rl.DrawLineEx": true,
		},
		// World-projected AI debug spatial heatmap cells, path lines, and unit-anchored labels.
		// Note: the HUD summary box uses ctx.TextPanel (no raw HUD panel rects).
		"ai_debug.go": {
			"rl.DrawRectangle": true,
			"rl.DrawLineEx":    true,
			"ui.DrawTextBold":  true,
		},
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}

	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		allowed := canvasAllowlist[name]

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			full := pkgIdent.Name + "." + sel.Sel.Name
			if forbidden[full] && !allowed[full] {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d: forbidden direct %s call in HUD/menu file; use a client/ui framework widget instead", name, pos.Line, full)
			}
			return true
		})
	}
}
