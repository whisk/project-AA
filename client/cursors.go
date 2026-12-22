package client

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// CursorAction identifies the contextual battlefield action badge rendered alongside the native
// OS hardware cursor (keeping native macOS pointer responsiveness at all times).
type CursorAction int

const (
	CursorDefault CursorAction = iota
	CursorAttack
	CursorAttackMove
	CursorAttackGround
	CursorPatrol
	CursorCapture
	CursorRepair
	CursorBuildValid
	CursorBuildInvalid
)

// ResolveContextCursor determines the contextual cursor badge for the hovered battlefield state.
func ResolveContextCursor(
	view sim.View,
	ter *terrain.Terrain,
	snaps []sim.UnitSnapshot,
	alpha float64,
	cam *Camera,
	sel *selectionState,
	hud *hudState,
	hoverPos vec.Vec3,
	hoverOK bool,
	mouseX, mouseY float32,
	playerTeam int,
	ctrlDown bool,
	spectator bool,
	uiBlocked bool,
) CursorAction {
	if uiBlocked || view == nil || cam == nil || (sel != nil && sel.boxDragging) {
		return CursorDefault
	}

	// 1. Defence placement mode
	if !spectator && hud != nil && hud.armedDefenceKey != "" && hoverOK {
		if ok, _ := view.CanPlaceDefence(playerTeam, hud.armedDefenceKey, hoverPos.XY()); ok {
			return CursorBuildValid
		}
		return CursorBuildInvalid
	}

	// 2. Armed tactical order modes
	if !spectator && sel != nil {
		if sel.attackMoveArmed {
			return CursorAttackMove
		}
		if sel.attackGroundArmed {
			return CursorAttackGround
		}
		if sel.patrolArmed {
			return CursorPatrol
		}
	}

	if spectator || sel == nil || sel.count() == 0 {
		return CursorDefault
	}

	// Check whether selection includes at least one friendly mobile vehicle (and whether any is an Engineer)
	hasMobile := false
	hasEngineer := false
	gd := view.GameData()
	for i := range snaps {
		u := &snaps[i]
		if sel.selected[u.ID] && u.Kind == sim.EntityVehicle && (playerTeam < 0 || u.Team == playerTeam) {
			hasMobile = true
			if gd != nil && gd.Units.Units[u.TypeKey].IsEngineer {
				hasEngineer = true
			}
		}
	}
	if !hasMobile {
		return CursorDefault
	}

	// 3. Ctrl + hovering an intact bridge -> force-fire bridge demolition cursor
	if ctrlDown && hoverOK && ter != nil && len(ter.Bridges) > 0 {
		if _, _, bIdx, sIdx, hit := ter.BridgeDeckAt(hoverPos.X, hoverPos.Y); hit {
			if bIdx >= 0 && bIdx < len(ter.Bridges) && sIdx >= 0 && sIdx < len(ter.Bridges[bIdx].Segments) && !ter.Bridges[bIdx].Segments[sIdx].Destroyed {
				return CursorAttackGround
			}
		}
	}

	// 4. Hovering a living enemy unit/structure -> Attack; neutral abandoned vehicle -> Capture;
	//    friendly damaged unit or damaged/collapsed facility with Engineers selected -> Repair!
	rlCam := cam.RaylibCamera()
	if hovered := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, mouseX, mouseY); hovered != nil {
		if hovered.Kind.IsAlive() && !hovered.Indestructible {
			if hasEngineer && hovered.Team == playerTeam && !hovered.UnderConstruction &&
				(hovered.Collapsed || (hovered.MaxHP > 0 && hovered.HP < hovered.MaxHP-0.5)) {
				return CursorRepair
			}
			if hovered.Team >= 0 && hovered.Team != playerTeam && (!hovered.Collapsed || hovered.HP > 0) {
				return CursorAttack
			}
			if hovered.Team < 0 && hovered.Kind == sim.EntityVehicle {
				return CursorCapture
			}
		}
	}

	// 5. Hovering an unowned sector flag -> Capture
	if hoverOK {
		const flagPickR = 5.5
		for _, sec := range view.SectorStates() {
			if !sec.HasFlag || sec.Owner == playerTeam {
				continue
			}
			if hoverPos.XY().Dist(sec.FlagPos) <= flagPickR {
				return CursorCapture
			}
		}
	}

	return CursorDefault
}

// DrawContextCursor renders a crisp, minimal vector action indicator near the native OS pointer.
func DrawContextCursor(ctx *ui.Context, kind CursorAction, x, y float32) {
	if kind == CursorDefault {
		return
	}
	scale := float32(1.0)
	if ctx != nil && ctx.Scale >= 0.75 {
		scale = ctx.Scale
	}
	// Offset slightly down-right for non-reticle badges so the OS arrow tip remains unobscured;
	// armed target reticles stay centered directly on the cursor tip.
	switch kind {
	case CursorAttackMove:
		drawVectorReticle(x, y, 11*scale, rl.NewColor(248, 86, 78, 240))
	case CursorAttackGround:
		drawVectorReticle(x, y, 11*scale, rl.NewColor(255, 166, 56, 245))
	case CursorPatrol:
		drawVectorReticle(x, y, 10*scale, rl.NewColor(74, 218, 242, 245))
		drawCursorBadge(x+14*scale, y+14*scale, 8*scale, rl.NewColor(74, 218, 242, 240), "P")
	case CursorAttack:
		drawVectorReticle(x, y, 9*scale, rl.NewColor(248, 78, 72, 240))
	case CursorCapture:
		bx := x + 15*scale
		by := y + 15*scale
		r := 8.5 * scale
		rl.DrawCircleV(rl.NewVector2(bx, by), r+1.5, rl.NewColor(10, 14, 20, 215))
		rl.DrawCircleLines(int32(bx), int32(by), r, rl.NewColor(84, 232, 142, 245))
		// Mini flag icon inside badge
		poleX := bx - 2.5*scale
		rl.DrawLineEx(rl.NewVector2(poleX, by+4.5*scale), rl.NewVector2(poleX, by-4.5*scale), 1.6, rl.RayWhite)
		rl.DrawTriangle(
			rl.NewVector2(poleX+0.5, by-4.5*scale),
			rl.NewVector2(poleX+0.5, by-0.2*scale),
			rl.NewVector2(poleX+6.0*scale, by-2.4*scale),
			rl.NewColor(84, 232, 142, 255),
		)
	case CursorRepair:
		bx := x + 15*scale
		by := y + 15*scale
		r := 8.5 * scale
		rl.DrawCircleV(rl.NewVector2(bx, by), r+1.5, rl.NewColor(10, 14, 20, 220))
		rl.DrawCircleLines(int32(bx), int32(by), r, rl.NewColor(72, 242, 132, 245))
		// Crisp green repair cross badge
		rl.DrawLineEx(rl.NewVector2(bx-4.2*scale, by), rl.NewVector2(bx+4.2*scale, by), 2.4, rl.NewColor(72, 242, 132, 255))
		rl.DrawLineEx(rl.NewVector2(bx, by-4.2*scale), rl.NewVector2(bx, by+4.2*scale), 2.4, rl.NewColor(72, 242, 132, 255))
	case CursorBuildValid:
		bx := x + 15*scale
		by := y + 15*scale
		r := 8 * scale
		rl.DrawCircleV(rl.NewVector2(bx, by), r+1.5, rl.NewColor(10, 14, 20, 215))
		rl.DrawCircleLines(int32(bx), int32(by), r, rl.NewColor(84, 232, 134, 245))
		rl.DrawLineEx(rl.NewVector2(bx-4*scale, by), rl.NewVector2(bx+4*scale, by), 2.0, rl.NewColor(84, 232, 134, 255))
		rl.DrawLineEx(rl.NewVector2(bx, by-4*scale), rl.NewVector2(bx, by+4*scale), 2.0, rl.NewColor(84, 232, 134, 255))
	case CursorBuildInvalid:
		bx := x + 15*scale
		by := y + 15*scale
		r := 8 * scale
		rl.DrawCircleV(rl.NewVector2(bx, by), r+1.5, rl.NewColor(10, 14, 20, 215))
		rl.DrawCircleLines(int32(bx), int32(by), r, rl.NewColor(246, 86, 78, 245))
		rl.DrawLineEx(rl.NewVector2(bx-3.5*scale, by-3.5*scale), rl.NewVector2(bx+3.5*scale, by+3.5*scale), 2.0, rl.NewColor(246, 86, 78, 255))
		rl.DrawLineEx(rl.NewVector2(bx+3.5*scale, by-3.5*scale), rl.NewVector2(bx-3.5*scale, by+3.5*scale), 2.0, rl.NewColor(246, 86, 78, 255))
	}
}

func drawVectorReticle(x, y, rad float32, col rl.Color) {
	c := rl.NewVector2(x, y)
	dark := rl.NewColor(10, 14, 20, 200)
	rl.DrawCircleLines(int32(math.Round(float64(x))), int32(math.Round(float64(y))), rad+1.2, dark)
	rl.DrawCircleLines(int32(math.Round(float64(x))), int32(math.Round(float64(y))), rad, col)
	gap := rad * 0.42
	ext := rad * 1.45
	rl.DrawLineEx(rl.NewVector2(c.X-ext, c.Y), rl.NewVector2(c.X-gap, c.Y), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(c.X+gap, c.Y), rl.NewVector2(c.X+ext, c.Y), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(c.X, c.Y-ext), rl.NewVector2(c.X, c.Y-gap), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(c.X, c.Y+gap), rl.NewVector2(c.X, c.Y+ext), 1.8, col)
}

func drawCursorBadge(bx, by, r float32, col rl.Color, label string) {
	rl.DrawCircleV(rl.NewVector2(bx, by), r+1.5, rl.NewColor(10, 14, 20, 220))
	rl.DrawCircleLines(int32(bx), int32(by), r, col)
	sz := ui.MeasureTextBold(label, 11)
	ui.DrawTextBold(label, bx-sz.X*0.5, by-sz.Y*0.5, 11, col)
}
