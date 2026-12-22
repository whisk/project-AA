package client

import (
	"fmt"
	"math"
	"strconv"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	slowReloadBarMinTotalSec = 2.0
	slowReloadBarMinRemSec   = 0.02
)

var controlGroupDisplayOrder = [10]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 0}

func drawAttackMoveReticle2D(mx, my float32, col rl.Color) {
	c := rl.NewVector2(mx, my)
	shadow := rl.NewColor(10, 14, 18, 180)
	rl.DrawRing(c, 8.5, 11.5, 0, 360, 24, shadow)
	rl.DrawRing(c, 9.2, 10.8, 0, 360, 24, col)
	const gap, outer float32 = 5.0, 14.0
	rl.DrawLineEx(rl.NewVector2(mx-outer, my), rl.NewVector2(mx-gap, my), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx+gap, my), rl.NewVector2(mx+outer, my), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx, my-outer), rl.NewVector2(mx, my-gap), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx, my+gap), rl.NewVector2(mx, my+outer), 1.8, col)
}

// formatBuildCountdown formats remaining factory build seconds concisely as M:SS (e.g. "0:34", "1:12").
func formatBuildCountdown(timeLeftSec float64) string {
	if timeLeftSec <= 0 {
		return "0:00"
	}
	sec := int(math.Ceil(timeLeftSec))
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// shouldShowBuildTimer reports whether a unit should display the public factory/HQ countdown timer.
func shouldShowBuildTimer(u *sim.UnitSnapshot) bool {
	return u != nil && u.Kind.IsAlive() && u.IsFactory && len(u.BuildQueue) > 0 && u.BuildTimeLeftSec > 0
}

// shouldShowRechargeBar reports whether a slow-reloading unit is actively reloading and needs a recharge bar.
func shouldShowRechargeBar(u *sim.UnitSnapshot) bool {
	return u != nil && u.Kind.IsAlive() && u.ReloadTotal >= slowReloadBarMinTotalSec && u.ReloadRemaining > slowReloadBarMinRemSec
}

// shouldShowDeployBar reports whether a unit with a weapon setup delay (e.g. MLRS) is currently deploying.
func shouldShowDeployBar(u *sim.UnitSnapshot) bool {
	return u != nil && u.Kind.IsAlive() && u.DeployTotal > 0 && u.DeployProgress < 0.999
}

// rechargeBarFraction computes left-to-right fill progress [0..1] for a weapon reload bar.
func rechargeBarFraction(reloadRemaining, reloadTotal float64) float32 {
	if reloadTotal <= 0 {
		return 0
	}
	return float32(vec.Clamp(1.0-reloadRemaining/reloadTotal, 0, 1))
}

// buildUnitGroupLabels builds a unitID -> compact group badge string map (ordered 1..9, 0).
// Returns nil without allocating when no control groups are populated.
func buildUnitGroupLabels(groups [10][]uint32) map[uint32]string {
	hasAny := false
	for _, g := range groups {
		if len(g) > 0 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return nil
	}
	labels := make(map[uint32]string, 16)
	for _, g := range controlGroupDisplayOrder {
		if len(groups[g]) == 0 {
			continue
		}
		digit := strconv.Itoa(g)
		seen := make(map[uint32]bool, len(groups[g]))
		for _, id := range groups[g] {
			if seen[id] {
				continue
			}
			seen[id] = true
			if prev, ok := labels[id]; ok {
				labels[id] = prev + "," + digit
			} else {
				labels[id] = digit
			}
		}
	}
	return labels
}

func drawFacilityWorldOverlays(view sim.View, cam *Camera, playerTeam int) {
	if view == nil || cam == nil {
		return
	}
	rlCam := cam.RaylibCamera()
	ter := view.Terrain()
	now := rl.GetTime()

	// 1. Friendly Radar Complex sweep rings in world space (translucent cyan perimeter + rotating sweep ray)
	for _, rz := range view.RadarZones() {
		if playerTeam >= 0 && rz.Team != playerTeam {
			continue
		}
		if rz.Radius <= 1.0 {
			continue
		}
		cz := 0.0
		if ter != nil {
			cz = ter.HeightAt(rz.Center.X, rz.Center.Y)
		}
		const segs = 64
		ringCol := rl.NewColor(72, 224, 252, 92)
		var prev rl.Vector2
		for i := 0; i <= segs; i++ {
			a := float64(i) * (2.0 * math.Pi / segs)
			wx := rz.Center.X + math.Cos(a)*rz.Radius
			wy := rz.Center.Y + math.Sin(a)*rz.Radius
			wz := cz
			if ter != nil {
				wz = ter.HeightAt(wx, wy)
			}
			sp := rl.GetWorldToScreen(rl.NewVector3(float32(wx), float32(wz+0.5), float32(wy)), rlCam)
			if i > 0 {
				rl.DrawLineEx(prev, sp, 1.4, ringCol)
			}
			prev = sp
		}
		// Subtle rotating sweep ray
		sweepAng := now * 0.95
		sx := rz.Center.X + math.Cos(sweepAng)*rz.Radius
		sy := rz.Center.Y + math.Sin(sweepAng)*rz.Radius
		sz := cz
		if ter != nil {
			sz = ter.HeightAt(sx, sy)
		}
		p0 := rl.GetWorldToScreen(rl.NewVector3(float32(rz.Center.X), float32(cz+0.8), float32(rz.Center.Y)), rlCam)
		p1 := rl.GetWorldToScreen(rl.NewVector3(float32(sx), float32(sz+0.8), float32(sy)), rlCam)
		rl.DrawLineEx(p0, p1, 1.3, rl.NewColor(92, 236, 255, 118))
	}

	// 2. Active Repair Bay & Engineer welding beams
	pulse := float32(0.65 + 0.35*math.Sin(now*16.0))
	for _, lk := range view.RepairLinks() {
		z0, z1 := 1.5, 1.2
		if ter != nil {
			z0 = ter.HeightAt(lk.SourcePos.X, lk.SourcePos.Y) + 2.2
			z1 = ter.HeightAt(lk.TargetPos.X, lk.TargetPos.Y) + 1.2
		}
		p0 := rl.GetWorldToScreen(rl.NewVector3(float32(lk.SourcePos.X), float32(z0), float32(lk.SourcePos.Y)), rlCam)
		p1 := rl.GetWorldToScreen(rl.NewVector3(float32(lk.TargetPos.X), float32(z1), float32(lk.TargetPos.Y)), rlCam)
		col := rl.NewColor(72, 242, 132, uint8(190*pulse))
		if !lk.FreeBay {
			col = rl.NewColor(246, 214, 78, uint8(195*pulse))
		}
		rl.DrawLineEx(p0, p1, 2.2, col)
		rl.DrawCircleV(p1, 3.2*pulse+1.5, rl.NewColor(220, 255, 228, uint8(220*pulse)))
	}
}

func drawUnitStatusBars(snaps []sim.UnitSnapshot, alpha float64, cam *Camera, sel *selectionState, showAll bool, hbMode HealthBarMode, playerTeam int) {
	if hbMode == HealthBarsAlways {
		showAll = true
	}
	rlCam := cam.RaylibCamera()
	var unitGroups map[uint32]string
	if sel != nil {
		unitGroups = buildUnitGroupLabels(sel.groups)
	}
	shownComplexTimer := make(map[int]bool, 8)

	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() {
			continue
		}
		isSel := sel != nil && sel.isSelected(u.ID)
		damaged := !u.Indestructible && u.HP < u.MaxHP-0.5
		showBuildTimer := shouldShowBuildTimer(u) && !u.Collapsed
		if showBuildTimer && u.FacilityID > 0 {
			if shownComplexTimer[u.FacilityID] {
				showBuildTimer = false
			} else {
				shownComplexTimer[u.FacilityID] = true
			}
		}
		showCollapsed := u.Kind == sim.EntityStructure && u.Collapsed
		showRecharge := shouldShowRechargeBar(u)
		showDeploy := shouldShowDeployBar(u)
		groupLbl := ""
		if unitGroups != nil && (playerTeam < 0 || u.Team == playerTeam) {
			groupLbl = unitGroups[u.ID]
		}
		hasGroup := groupLbl != ""
		showCoverPip := isSel && (u.Concealed || u.InCover)
		showByMode := isSel || showAll || (hbMode != HealthBarsSelected && damaged)
		drawHP := !u.Indestructible && !showCollapsed && u.MaxHP > 0 && (showByMode || u.UnderConstruction || showBuildTimer)
		if !drawHP && !showCollapsed && !u.UnderConstruction && !u.Sinking && !showRecharge && !showDeploy && !showBuildTimer && !hasGroup && !showCoverPip {
			continue
		}
		rect := unitScreenRect(u, alpha, rlCam, cam, 9.0)

		barW := float32(28)
		if u.IsHQ {
			barW = float32(math.Round(vec.Clamp(float64(rect.W)*0.84, 48, 180)))
		} else if u.IsFactory || u.FacilityID > 0 {
			barW = float32(math.Round(vec.Clamp(float64(rect.W)*0.92, 42, 164)))
		} else if u.Radius >= 2.5 {
			barW = 42
		}
		const barH float32 = 4
		bars := ui.NewWorldBarStack(rect.X+rect.W*0.5, rect.Y-barH-5, barW)

		// Collapsed facility shell: show amber rebuild bar + crisp OFFLINE / REBUILD % pill.
		if showCollapsed {
			rebuildFrac := float32(0)
			if u.MaxHP > 0 {
				rebuildFrac = float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
			}
			if rebuildFrac > 0.005 {
				bars.AddBar(barH, rebuildFrac, rl.NewColor(246, 194, 62, 240))
			} else {
				bars.AddEmptyBar(barH)
			}
			if isSel || showAll || rebuildFrac > 0.005 {
				pillTxt := "OFFLINE"
				pillCol := rl.NewColor(246, 86, 78, 240)
				if rebuildFrac > 0.005 {
					pillTxt = fmt.Sprintf("REBUILD %d%%", int(math.Round(float64(rebuildFrac)*100)))
					pillCol = rl.NewColor(246, 198, 68, 245)
				}
				ui.WorldPill(bars.CenterX(), bars.NextY(), pillTxt, 10, pillCol, pillCol, 0, 14)
			}
		}

		// Primary bar (top): Health — wider (4px), green/yellow/orange over black.
		if drawHP {
			frac := float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
			col := rl.NewColor(80, 225, 95, 235)
			if frac < 0.35 {
				col = rl.NewColor(246, 118, 48, 235)
			} else if frac < 0.65 {
				col = rl.NewColor(245, 204, 58, 235)
			}
			bars.AddBar(barH, frac, col)
		}

		if showDeploy {
			bars.AddBar(2, float32(u.DeployProgress), rl.NewColor(255, 208, 108, 245))
		}
		if showRecharge {
			bars.AddBar(2, rechargeBarFraction(u.ReloadRemaining, u.ReloadTotal), rl.NewColor(244, 248, 255, 245))
		}
		if showCoverPip {
			pipTxt := "COV"
			pipCol := rl.NewColor(112, 226, 146, 235)
			if u.Concealed {
				pipTxt = "STL"
				pipCol = rl.NewColor(102, 224, 248, 240)
			}
			ui.WorldPip(bars.RightX()+4, bars.TopY()-2, pipTxt, 10, pipCol)
		}

		if u.UnderConstruction {
			bars.AddBar(2, float32(u.BuildProgress), rl.NewColor(244, 248, 255, 245))
		} else if u.Sinking {
			bars.AddBar(2, float32(1.0-u.SinkProgress), rl.NewColor(70, 185, 255, 240))
		}

		if showBuildTimer {
			accent := ui.TeamAccent(u.Team)
			bars.AddBar(2, float32(u.BuildProgress), rl.NewColor(244, 248, 255, 245))
			timerTxt := formatBuildCountdown(u.BuildTimeLeftSec)
			ui.WorldPill(bars.CenterX(), bars.NextY()+1, timerTxt, 12, accent, rl.RayWhite, 34, 16)
		}

		if hasGroup {
			accent := ui.TeamAccent(u.Team)
			sz := ui.MeasureTextBold(groupLbl, 11)
			gh := float32(math.Ceil(float64(sz.Y))) + 2
			if gh < 15 {
				gh = 15
			}
			ui.WorldPillAt(rect.X-2, rect.Y+rect.H-gh+2, groupLbl, 11, accent, rl.RayWhite, 15, 15)
		}
	}
}

// drawBridgeStatusBars draws compact screen-space HP bars over any damaged intact bridge segment
// (or over the intact bridge segment under the cursor while holding Ctrl / Alt).
func drawBridgeStatusBars(ter *terrain.Terrain, cam *Camera, hoverPos vec.Vec3, hoverOK, showHover bool) {
	if ter == nil || len(ter.Bridges) == 0 || cam == nil {
		return
	}
	rlCam := cam.RaylibCamera()
	hovB, hovS := -1, -1
	if hoverOK && showHover {
		if _, _, bIdx, sIdx, onDeck := ter.BridgeDeckAt(hoverPos.X, hoverPos.Y); onDeck {
			hovB, hovS = bIdx, sIdx
		}
	}
	for bIdx, bs := range ter.Bridges {
		for sIdx := range bs.Segments {
			seg := &bs.Segments[sIdx]
			if seg.Destroyed || seg.MaxHP <= 0 {
				continue
			}
			damaged := seg.HP < seg.MaxHP-0.5
			hovered := bIdx == hovB && sIdx == hovS
			if !damaged && !hovered {
				continue
			}
			z := 0.5*(seg.DeckZ0+seg.DeckZ1) + 1.4
			sp := rl.GetWorldToScreen(rl.NewVector3(float32(seg.Pos.X), float32(z), float32(seg.Pos.Y)), rlCam)
			frac := float32(vec.Clamp(seg.HP/seg.MaxHP, 0, 1))
			fillCol := rl.NewColor(238, 174, 58, 240)
			if frac < 0.35 {
				fillCol = rl.NewColor(236, 72, 62, 245)
			} else if frac > 0.85 {
				fillCol = rl.NewColor(112, 214, 128, 230)
			}
			bars := ui.NewWorldBarStack(sp.X, sp.Y-8, 34)
			bars.AddBar(5, frac, fillCol)
		}
	}
}

// drawTurretPlacement2D draws the green/red placement ghost, status pill, and live weapon range
// dots (plus inner MinRange dead-zone ring for static howitzers) while defence placement is armed.
func (h *hudState) drawTurretPlacement2D(
	view sim.View,
	ter *terrain.Terrain,
	cam *Camera,
	hoverPos vec.Vec3,
	hoverOK bool,
	playerTeam int,
) {
	if h.armedDefenceKey == "" || !hoverOK {
		return
	}
	gd := view.GameData()
	uDef, okDef := gd.Units.Units[h.armedDefenceKey]
	if !okDef {
		return
	}
	valid, reason := view.CanPlaceDefence(playerTeam, h.armedDefenceKey, hoverPos.XY())
	rlCam := cam.RaylibCamera()
	screenW := float32(rl.GetScreenWidth())
	screenH := float32(rl.GetScreenHeight())
	if screenW <= 0 {
		screenW = 1280
	}
	if screenH <= 0 {
		screenH = 720
	}
	pxPerWorld := float64(screenH) / math.Max(1.0, cam.OrthoHeight)

	// 1. Draw defence weapon range dots (green when valid, red when invalid) + inner MinRange dead-zone ring
	if wDef, hasW := gd.Weapons.Weapons[uDef.Weapon]; hasW && wDef.Range > 0 {
		dotR := float32(vec.Clamp(pxPerWorld*0.20, 1.35, 2.2))
		origin := hoverPos.XY()
		shooterZ := hoverPos.Z
		mapW, mapH := float64(ter.Width), float64(ter.Height)
		drawPlacementRing := func(baseRadius float64, useHighGround bool, r float32, col rl.Color) {
			stepWorld := vec.Clamp(baseRadius*0.042, 2.2, 4.2)
			count := int(math.Round((2.0 * math.Pi * baseRadius) / stepWorld))
			if count < 36 {
				count = 36
			}
			dAng := (2.0 * math.Pi) / float64(count)
			for i := 0; i < count; i++ {
				ang := float64(i) * dAng
				dir := vec.V2(math.Cos(ang), math.Sin(ang))
				dist := baseRadius
				if useHighGround {
					dist = effectiveRangeAlongDir(origin, shooterZ, dir, wDef, gd.Weapons, ter)
				}
				wx := origin.X + dir.X*dist
				wy := origin.Y + dir.Y*dist
				if wx < 0 || wx > mapW || wy < 0 || wy > mapH {
					continue
				}
				wz := math.Max(ter.HeightAt(wx, wy), ter.WaterLevel) + 0.30
				sp := rl.GetWorldToScreen(rl.NewVector3(float32(wx), float32(wz), float32(wy)), rlCam)
				if sp.X < -8 || sp.X > screenW+8 || sp.Y < -8 || sp.Y > screenH+8 {
					continue
				}
				rl.DrawCircleV(sp, r, col)
			}
		}

		dotCol := rl.NewColor(84, 232, 134, 155)
		if !valid {
			dotCol = rl.NewColor(246, 74, 68, 155)
		}
		drawPlacementRing(wDef.Range, true, dotR, dotCol)
		if wDef.MinRange > 0 {
			minCol := rl.NewColor(255, 168, 76, 155)
			if !valid {
				minCol = rl.NewColor(246, 98, 76, 135)
			}
			drawPlacementRing(wDef.MinRange, false, dotR*0.85, minCol)
		}
	}

	// 2. Draw defence footprint ghost ring at cursor
	py := math.Max(hoverPos.Z, ter.WaterLevel) + 0.30
	sp := rl.GetWorldToScreen(rl.NewVector3(float32(hoverPos.X), float32(py), float32(hoverPos.Y)), rlCam)
	rPx := float32(math.Max(10.0, uDef.Radius*pxPerWorld))
	fillCol := rl.NewColor(72, 224, 118, 72)
	ringCol := rl.NewColor(92, 248, 140, 235)
	defName := uDef.Name
	if defName == "" {
		defName = h.armedDefenceKey
	}
	msg := fmt.Sprintf("Place %s (%.0f)", defName, uDef.Cost)
	if !valid {
		fillCol = rl.NewColor(242, 74, 68, 78)
		ringCol = rl.NewColor(255, 92, 84, 240)
		msg = reason
	}
	rl.DrawCircleV(sp, rPx, fillCol)
	rl.DrawRing(sp, rPx-1.4, rPx+1.2, 0, 360, 28, ringCol)
	rl.DrawLineEx(sp, rl.NewVector2(sp.X+rPx*1.35, sp.Y), 2.5, ringCol)

	// Status pill above ghost via shared framework WorldPill
	ui.WorldPillAbove(sp.X, sp.Y-rPx-6, msg, 13, ringCol, rl.RayWhite, 0, 20)
}

// drawFlagCaptureOverlays2D draws crisp circular capture progress arcs and contested badges on
// sector flags whenever a capture is in progress or contested.
func drawFlagCaptureOverlays2D(view sim.View, ter *terrain.Terrain, cam *Camera) {
	secs := view.SectorStates()
	if len(secs) == 0 {
		return
	}
	rlCam := cam.RaylibCamera()
	screenH := float64(rl.GetScreenHeight())
	if screenH <= 0 {
		screenH = 720
	}
	pxPerWorld := screenH / math.Max(1.0, cam.OrthoHeight)

	for _, s := range secs {
		if !s.HasFlag || (s.CaptureProgress <= 0.001 && !s.Contested) {
			continue
		}
		wy := math.Max(ter.HeightAt(s.FlagPos.X, s.FlagPos.Y), ter.WaterLevel) + 0.35
		sp := rl.GetWorldToScreen(rl.NewVector3(float32(s.FlagPos.X), float32(wy), float32(s.FlagPos.Y)), rlCam)

		// Circular progress arc matching the 4u capture ring
		capR := view.GameData().Economy.FlagCaptureRadius
		if capR <= 0 {
			capR = 4.0
		}
		rPx := float32(math.Max(12.0, capR*pxPerWorld))
		arcCol := ui.TeamAccent(s.CapturingTeam)
		if s.Contested {
			arcCol = rl.NewColor(250, 206, 74, 240)
		}
		if s.CaptureProgress > 0.001 {
			endDeg := -90.0 + float32(vec.Clamp(s.CaptureProgress, 0, 1))*360.0
			rl.DrawRing(sp, rPx-2.2, rPx+1.4, -90, endDeg, 28, arcCol)
		}

		// Compact progress bar / CONTESTED pill right above the sheared flag top
		topPt := rl.GetWorldToScreen(rl.NewVector3(float32(s.FlagPos.X), float32(wy+11.4), float32(s.FlagPos.Y)), rlCam)
		if s.Contested {
			ui.WorldPillAbove(topPt.X, topPt.Y-2, "CONTESTED", 12, arcCol, arcCol, 0, 18)
		} else {
			bars := ui.NewWorldBarStack(topPt.X, topPt.Y-10, 38)
			bars.AddBar(5, float32(s.CaptureProgress), arcCol)
		}
	}
}
