package client

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const topBarHeightPx float32 = 34.0

// hudState tracks transient client-only HUD interaction state (turret placement & idle cycling).
type hudState struct {
	buildTurretArmed bool
	idleFacCursor    int
	idleUnitCursor   int
}

// collectIdleLists returns deterministic ascending-ID slices of friendly idle factories
// and idle combat vehicles for top-bar counters and '.' / ',' cycling.
func collectIdleLists(snaps []sim.UnitSnapshot, playerTeam int) (idleFacs []*sim.UnitSnapshot, idleUnits []*sim.UnitSnapshot) {
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() || u.Team != playerTeam {
			continue
		}
		if u.Kind == sim.EntityStructure && u.IsFactory && len(u.BuildQueue) == 0 {
			idleFacs = append(idleFacs, u)
		} else if u.Kind == sim.EntityVehicle && u.Order.Kind == sim.OrderNone {
			idleUnits = append(idleUnits, u)
		}
	}
	return idleFacs, idleUnits
}

func (h *hudState) cycleIdleFactory(idleFacs []*sim.UnitSnapshot, sel *selectionState, cam *Camera) {
	if len(idleFacs) == 0 || sel == nil {
		return
	}
	idx := h.idleFacCursor % len(idleFacs)
	h.idleFacCursor = (idx + 1) % len(idleFacs)
	target := idleFacs[idx]
	sel.clear()
	sel.selected[target.ID] = true
	h.buildTurretArmed = false
	if cam != nil {
		cam.X = target.Pos.X
		cam.Y = target.Pos.Y
		cam.Clamp()
	}
}

func (h *hudState) cycleIdleUnit(idleUnits []*sim.UnitSnapshot, sel *selectionState, cam *Camera, selectAll bool) {
	if len(idleUnits) == 0 || sel == nil {
		return
	}
	sel.clear()
	h.buildTurretArmed = false
	if selectAll {
		var sum vec.Vec2
		for _, u := range idleUnits {
			sel.selected[u.ID] = true
			sum = sum.Add(u.Pos)
		}
		if cam != nil {
			avg := sum.Scale(1.0 / float64(len(idleUnits)))
			cam.X = avg.X
			cam.Y = avg.Y
			cam.Clamp()
		}
		return
	}
	idx := h.idleUnitCursor % len(idleUnits)
	h.idleUnitCursor = (idx + 1) % len(idleUnits)
	target := idleUnits[idx]
	sel.selected[target.ID] = true
	if cam != nil {
		cam.X = target.Pos.X
		cam.Y = target.Pos.Y
		cam.Clamp()
	}
}

// drawTopBar renders the thin full-width Phase 1 match HUD bar (stored resources, income/demand,
// efficiency %, sector ownership count, match clock, Build Turret toggle, idle factory/unit
// counters, pitch toggle, and Help button).
func (h *hudState) drawTopBar(
	ctx *ui.Context,
	view sim.View,
	snaps []sim.UnitSnapshot,
	sel *selectionState,
	cam *Camera,
	playerTeam int,
	paused bool,
	spectator bool,
	showHelp *bool,
) {
	bar := ui.R(0, 0, ctx.ScreenW, ctx.S(topBarHeightPx))
	ctx.Panel(bar)

	ec := view.PlayerEconomy(playerTeam)
	pad := ctx.S(10)
	yMid := bar.Y + ctx.S(7)

	// 1. Stored resource bar + numeric readout
	barX := pad
	barW := ctx.S(148)
	barH := ctx.S(20)
	frac := float32(0)
	if ec.Cap > 0 {
		frac = float32(vec.Clamp(ec.Stored/ec.Cap, 0, 1))
	}
	fillCol := rl.NewColor(64, 162, 236, 235)
	if ec.Efficiency < 0.995 {
		fillCol = rl.NewColor(232, 92, 74, 235)
	}
	ctx.ProgressBar(ui.R(barX, yMid, barW, barH), frac, fillCol)
	rl.DrawRectangleLines(int32(barX), int32(yMid), int32(barW), int32(barH), ctx.Style.PanelBorder)
	resTxt := fmt.Sprintf("%.0f / %.0f", math.Round(ec.Stored), ec.Cap)
	ctx.CenteredBoldLabel(ui.R(barX, yMid, barW, barH), resTxt, 13, rl.RayWhite)

	// 2. +income / -demand / efficiency %
	x := barX + barW + ctx.S(14)
	ui.DrawMonoText(fmt.Sprintf("+%.1f", ec.IncomeRate), int32(x), int32(yMid+ctx.S(2)), ctx.FontSize(14), ctx.Style.Good)
	x += ctx.S(54)
	demCol := ctx.Style.TextMuted
	if ec.DemandRate > 0.05 {
		demCol = rl.NewColor(248, 186, 78, 255)
	}
	ui.DrawMonoText(fmt.Sprintf("-%.1f", ec.DemandRate), int32(x), int32(yMid+ctx.S(2)), ctx.FontSize(14), demCol)
	x += ctx.S(58)
	effPct := int(math.Round(vec.Clamp(ec.Efficiency, 0, 1) * 100.0))
	effCol := ctx.Style.Good
	if effPct < 100 {
		effCol = ctx.Style.Danger
	}
	ui.DrawMonoText(fmt.Sprintf("%3d%%", effPct), int32(x), int32(yMid+ctx.S(2)), ctx.FontSize(14), effCol)

	// 3. Sector count
	x += ctx.S(52)
	rl.DrawLine(int32(x), int32(bar.Y+6), int32(x), int32(bar.Y+bar.H-6), ctx.Style.PanelBorder)
	x += ctx.S(12)
	secTxt := fmt.Sprintf("Sectors %d/%d", ec.SectorsOwned, ec.TotalSectors)
	ctx.BoldLabel(x, yMid+ctx.S(2), secTxt, 14, ui.TeamAccent(playerTeam))

	// 4. Match clock (MM:SS)
	x += ctx.S(112)
	rl.DrawLine(int32(x), int32(bar.Y+6), int32(x), int32(bar.Y+bar.H-6), ctx.Style.PanelBorder)
	x += ctx.S(12)
	tickRate := view.GameData().Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	totalSec := int(view.Tick()) / tickRate
	clockTxt := fmt.Sprintf("%02d:%02d", totalSec/60, totalSec%60)
	ui.DrawMonoText(clockTxt, int32(x), int32(yMid+ctx.S(2)), ctx.FontSize(14), ctx.Style.TextPrimary)

	// 5. Phase 1 "Build Turret" button (gun_turret) + Idle Factory ('.') & Idle Army (',') counters
	x += ctx.S(58)
	if !spectator {
		turDef := view.GameData().Units.Units["gun_turret"]
		turLabel := fmt.Sprintf("[B] Turret (%.0f)", turDef.Cost)
		btnRect := ui.R(x, bar.Y+ctx.S(4), ctx.S(136), ctx.S(26))
		if ctx.Button(btnRect, turLabel, h.buildTurretArmed, ui.TeamAccent(playerTeam)) {
			h.buildTurretArmed = !h.buildTurretArmed
			if h.buildTurretArmed && sel != nil {
				sel.attackMoveArmed = false
				sel.attackGroundArmed = false
			}
		}
		x += ctx.S(144)

		idleFacs, idleUnits := collectIdleLists(snaps, playerTeam)
		facAccent := rl.NewColor(246, 186, 68, 255)
		facActive := len(idleFacs) > 0
		facRect := ui.R(x, bar.Y+ctx.S(4), ctx.S(86), ctx.S(26))
		if ctx.Button(facRect, fmt.Sprintf("[.] Fac %d", len(idleFacs)), facActive, facAccent) {
			h.cycleIdleFactory(idleFacs, sel, cam)
		}
		x += ctx.S(92)

		unitAccent := rl.NewColor(96, 206, 248, 255)
		unitActive := len(idleUnits) > 0
		unitRect := ui.R(x, bar.Y+ctx.S(4), ctx.S(92), ctx.S(26))
		if ctx.Button(unitRect, fmt.Sprintf("[,] Idle %d", len(idleUnits)), unitActive, unitAccent) {
			h.cycleIdleUnit(idleUnits, sel, cam, ctx.ShiftDown)
		}
	}

	// 6. Right side: PAUSED badge + clickable camera pitch preset button + Help button
	helpW := ctx.S(76)
	helpRect := ui.R(ctx.ScreenW-helpW-ctx.S(10), bar.Y+ctx.S(4), helpW, ctx.S(26))
	if ctx.Button(helpRect, "? Help", *showHelp, ui.TeamAccent(playerTeam)) {
		*showHelp = !*showHelp
	}
	rightX := helpRect.X
	if cam != nil {
		pitchW := ctx.S(78)
		pitchRect := ui.R(rightX-pitchW-ctx.S(8), bar.Y+ctx.S(4), pitchW, ctx.S(26))
		pitchLbl := fmt.Sprintf("[V] %.0fd", math.Round(cam.PitchDeg))
		if ctx.Button(pitchRect, pitchLbl, false, ui.TeamAccent(playerTeam)) {
			cam.CyclePitch()
		}
		rightX = pitchRect.X
	}
	if paused {
		pw := ctx.S(82)
		pRect := ui.R(rightX-pw-ctx.S(8), bar.Y+ctx.S(4), pw, ctx.S(26))
		ctx.Badge(pRect, "PAUSED", rl.NewColor(210, 62, 54, 235), rl.RayWhite)
	}
}

// drawFactoryPopup renders the contextual Z-style production popup anchored next to the selected
// friendly HQ or Factory (supports multi-factory selection by queueing at the least-busy factory).
func (h *hudState) drawFactoryPopup(
	ctx *ui.Context,
	world *sim.World,
	view sim.View,
	snaps []sim.UnitSnapshot,
	sel *selectionState,
	cam *Camera,
	playerTeam int,
	topOffset float32,
	minimapRect ui.Rect,
) {
	if world == nil || len(sel.selected) == 0 {
		return
	}
	var facs []*sim.UnitSnapshot
	for i := range snaps {
		u := &snaps[i]
		if sel.selected[u.ID] && u.Kind == sim.EntityStructure && u.IsFactory && u.Team == playerTeam {
			facs = append(facs, u)
		}
	}
	if len(facs) == 0 {
		return
	}

	primary := facs[0]
	facIDs := make([]uint32, len(facs))
	anyRepeat := false
	totalDraw := 0.0
	for i, f := range facs {
		facIDs[i] = f.ID
		if f.RepeatQueue {
			anyRepeat = true
		}
		totalDraw += f.BuildDrawRate
	}

	rlCam := cam.RaylibCamera()
	anchorRect := unitScreenRect(primary, 1.0, rlCam, cam, 14.0)

	popW := ctx.S(276)
	popH := ctx.S(222)
	px := anchorRect.X + anchorRect.W + ctx.S(14)
	if px+popW > ctx.ScreenW-ctx.S(10) {
		px = anchorRect.X - popW - ctx.S(14)
	}
	py := anchorRect.Y - ctx.S(16)
	if px < ctx.S(10) {
		px = ctx.S(10)
	}
	if py < topOffset+ctx.S(8) {
		py = topOffset + ctx.S(8)
	}
	if py+popH > ctx.ScreenH-ctx.S(10) {
		py = ctx.ScreenH - popH - ctx.S(10)
	}
	// Never cover the minimap in the top-right corner
	if minimapRect.W > 0 && minimapRect.H > 0 {
		overlapsX := px < minimapRect.X+minimapRect.W && px+popW > minimapRect.X
		overlapsY := py < minimapRect.Y+minimapRect.H && py+popH > minimapRect.Y
		if overlapsX && overlapsY {
			if minimapRect.X-popW-ctx.S(10) >= ctx.S(10) {
				px = minimapRect.X - popW - ctx.S(10)
			} else if minimapRect.Y+minimapRect.H+ctx.S(8)+popH <= ctx.ScreenH-ctx.S(10) {
				py = minimapRect.Y + minimapRect.H + ctx.S(8)
			}
		}
	}

	panel := ui.R(px, py, popW, popH)
	ctx.Panel(panel)
	accent := ui.TeamAccent(playerTeam)

	// Header: Title + flow draw + Repeat toggle
	title := "FACTORY"
	if len(facs) > 1 {
		title = fmt.Sprintf("FACTORIES (%d)", len(facs))
	} else if primary.IsHQ {
		title = "HEADQUARTERS"
	}
	ctx.BoldLabel(panel.X+ctx.S(10), panel.Y+ctx.S(7), title, 14, accent)
	flowStr := "IDLE"
	flowCol := ctx.Style.TextMuted
	if totalDraw > 0.05 {
		flowStr = fmt.Sprintf("-%.1f/s", totalDraw)
		flowCol = rl.NewColor(248, 186, 78, 255)
	}
	ctx.Label(panel.X+ctx.S(128), panel.Y+ctx.S(9), flowStr, 12, flowCol)

	repRect := ui.R(panel.X+panel.W-ctx.S(72), panel.Y+ctx.S(5), ctx.S(64), ctx.S(20))
	repLbl := "Repeat"
	if anyRepeat {
		repLbl = "Repeat*"
	}
	if ctx.Button(repRect, repLbl, anyRepeat, accent) {
		world.Enqueue(sim.Command{
			Kind:    sim.CmdToggleRepeat,
			Player:  playerTeam,
			UnitIDs: facIDs,
		})
	}

	rl.DrawLine(int32(panel.X+ctx.S(8)), int32(panel.Y+ctx.S(30)), int32(panel.X+panel.W-ctx.S(8)), int32(panel.Y+ctx.S(30)), ctx.Style.PanelBorder)

	// 2x2 Grid of Phase 1 playable unit build buttons
	gd := view.GameData()
	gridX := panel.X + ctx.S(10)
	gridY := panel.Y + ctx.S(38)
	cellW := ctx.S(124)
	cellH := ctx.S(48)
	gapX := ctx.S(8)
	gapY := ctx.S(8)

	for idx, key := range sim.Phase1BuildableUnits {
		uDef, ok := gd.Units.Units[key]
		if !ok {
			continue
		}
		colIdx := idx % 2
		rowIdx := idx / 2
		r := ui.R(gridX+float32(colIdx)*(cellW+gapX), gridY+float32(rowIdx)*(cellH+gapY), cellW, cellH)
		clicked, _ := ctx.Card(r, accent, false)
		ctx.UnitIcon(ui.R(r.X+ctx.S(5), r.Y+ctx.S(8), ctx.S(32), ctx.S(32)), key, accent)
		ctx.Label(r.X+ctx.S(40), r.Y+ctx.S(9), shortUnitLabel(key, uDef.Name), 12, ctx.Style.TextPrimary)
		ctx.Label(r.X+ctx.S(40), r.Y+ctx.S(27), fmt.Sprintf("%.0f  %.0fs", uDef.Cost, uDef.BuildSec), 11, ctx.Style.TextMuted)
		if clicked {
			world.Enqueue(sim.Command{
				Kind:    sim.CmdQueueUnit,
				Player:  playerTeam,
				UnitIDs: facIDs,
				Arg:     key,
			})
		}
	}

	// Queue strip (5 slots, right-click or left-click a filled slot to dequeue)
	qY := gridY + 2*(cellH+gapY) + ctx.S(4)
	ctx.Label(panel.X+ctx.S(10), qY, "QUEUE (click slot to cancel)", 11, ctx.Style.TextMuted)
	slotY := qY + ctx.S(16)
	maxQ := gd.Economy.FactoryMaxQueue
	if maxQ <= 0 {
		maxQ = 5
	}
	slotW := ctx.S(48)
	slotH := ctx.S(34)
	slotGap := ctx.S(4)
	for s := 0; s < maxQ; s++ {
		sr := ui.R(panel.X+ctx.S(10)+float32(s)*(slotW+slotGap), slotY, slotW, slotH)
		hover := sr.Contains(ctx.MouseX, ctx.MouseY)
		if hover {
			ctx.ConsumedMouse = true
		}
		bg := ctx.Style.BarBg
		border := ctx.Style.PanelBorder
		if s < len(primary.BuildQueue) {
			bg = ctx.Style.CardBg
			if hover {
				bg = rl.NewColor(72, 32, 34, 240)
				border = ctx.Style.Danger
			}
		}
		rl.DrawRectangle(int32(sr.X), int32(sr.Y), int32(sr.W), int32(sr.H), bg)
		rl.DrawRectangleLines(int32(sr.X), int32(sr.Y), int32(sr.W), int32(sr.H), border)

		if s < len(primary.BuildQueue) {
			qKey := primary.BuildQueue[s]
			ctx.CenteredLabel(ui.R(sr.X, sr.Y, sr.W, sr.H-ctx.S(6)), queueAbbrev(qKey), 11, ctx.Style.TextPrimary)
			if s == 0 {
				ctx.ProgressBar(ui.R(sr.X+2, sr.Y+sr.H-6, sr.W-4, 4), float32(primary.BuildProgress), ctx.Style.Good)
			}
			if hover && (ctx.MousePressed || ctx.RightPressed) {
				world.Enqueue(sim.Command{
					Kind:    sim.CmdDequeueUnit,
					Player:  playerTeam,
					UnitIDs: []uint32{primary.ID},
					Value:   float64(s),
				})
			}
		}
	}

	ctx.Label(panel.X+ctx.S(10), panel.Y+panel.H-ctx.S(18), "Right-click ground to set rally point", 11, ctx.Style.TextMuted)
}

// drawTurretPlacement2D draws the green/red placement ghost, status tooltip, and live weapon range
// dots while Phase 1 turret placement mode is armed.
func (h *hudState) drawTurretPlacement2D(
	view sim.View,
	ter *terrain.Terrain,
	cam *Camera,
	hoverPos vec.Vec3,
	hoverOK bool,
	playerTeam int,
) {
	if !h.buildTurretArmed || !hoverOK {
		return
	}
	gd := view.GameData()
	uDef, okDef := gd.Units.Units["gun_turret"]
	if !okDef {
		return
	}
	valid, reason := view.CanPlaceDefence(playerTeam, "gun_turret", hoverPos.XY())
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

	// 1. Draw turret weapon range dots (green when valid, red when invalid)
	if wDef, hasW := gd.Weapons.Weapons[uDef.Weapon]; hasW && wDef.Range > 0 {
		dotCol := rl.NewColor(84, 232, 134, 155)
		if !valid {
			dotCol = rl.NewColor(246, 74, 68, 155)
		}
		dotR := float32(vec.Clamp(pxPerWorld*0.20, 1.35, 2.2))
		stepWorld := vec.Clamp(wDef.Range*0.042, 2.2, 4.2)
		count := int(math.Round((2.0 * math.Pi * wDef.Range) / stepWorld))
		if count < 36 {
			count = 36
		}
		dAng := (2.0 * math.Pi) / float64(count)
		origin := hoverPos.XY()
		shooterZ := hoverPos.Z
		mapW, mapH := float64(ter.Width), float64(ter.Height)
		for i := 0; i < count; i++ {
			ang := float64(i) * dAng
			dir := vec.V2(math.Cos(ang), math.Sin(ang))
			dist := effectiveRangeAlongDir(origin, shooterZ, dir, wDef, gd.Weapons, ter)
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
			rl.DrawCircleV(sp, dotR, dotCol)
		}
	}

	// 2. Draw turret footprint ghost ring at cursor
	py := math.Max(hoverPos.Z, ter.WaterLevel) + 0.30
	sp := rl.GetWorldToScreen(rl.NewVector3(float32(hoverPos.X), float32(py), float32(hoverPos.Y)), rlCam)
	rPx := float32(math.Max(10.0, uDef.Radius*pxPerWorld))
	fillCol := rl.NewColor(72, 224, 118, 72)
	ringCol := rl.NewColor(92, 248, 140, 235)
	msg := fmt.Sprintf("Place Gun Turret (%.0f)", uDef.Cost)
	if !valid {
		fillCol = rl.NewColor(242, 74, 68, 78)
		ringCol = rl.NewColor(255, 92, 84, 240)
		msg = reason
	}
	rl.DrawCircleV(sp, rPx, fillCol)
	rl.DrawRing(sp, rPx-1.4, rPx+1.2, 0, 360, 28, ringCol)
	// Turret barrel silhouette hint
	rl.DrawLineEx(sp, rl.NewVector2(sp.X+rPx*1.35, sp.Y), 2.5, ringCol)

	// Status pill above ghost
	sz := ui.MeasureTextBold(msg, 13)
	tw := int32(math.Ceil(float64(sz.X)))
	bx := int32(sp.X) - tw/2 - 7
	by := int32(sp.Y - rPx - 26)
	rl.DrawRectangle(bx, by, tw+14, 20, rl.NewColor(12, 16, 22, 220))
	rl.DrawRectangleLines(bx, by, tw+14, 20, ringCol)
	ui.DrawTextBold(msg, float32(bx+7), float32(by+2), 13, rl.RayWhite)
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
			txt := "CONTESTED"
			sz := ui.MeasureTextBold(txt, 12)
			tw := int32(math.Ceil(float64(sz.X)))
			bx := int32(topPt.X) - tw/2 - 6
			by := int32(topPt.Y) - 20
			rl.DrawRectangle(bx, by, tw+12, 18, rl.NewColor(18, 18, 22, 225))
			rl.DrawRectangleLines(bx, by, tw+12, 18, arcCol)
			ui.DrawTextBold(txt, float32(bx+6), float32(by+2), 12, arcCol)
		} else {
			bw := int32(38)
			bh := int32(5)
			bx := int32(topPt.X) - bw/2
			by := int32(topPt.Y) - 10
			rl.DrawRectangle(bx-1, by-1, bw+2, bh+2, rl.NewColor(10, 14, 18, 220))
			rl.DrawRectangle(bx, by, int32(float64(bw)*vec.Clamp(s.CaptureProgress, 0, 1)), bh, arcCol)
		}
	}
}

func shortUnitLabel(key, fallback string) string {
	switch key {
	case "light_tank":
		return "Light"
	case "medium_tank":
		return "Medium"
	case "heavy_tank":
		return "Heavy"
	case "artillery":
		return "Artillery"
	default:
		return fallback
	}
}

func queueAbbrev(key string) string {
	switch key {
	case "light_tank":
		return "LT"
	case "medium_tank":
		return "MT"
	case "heavy_tank":
		return "HT"
	case "artillery":
		return "ART"
	default:
		return "U"
	}
}

// drawMatchResultOverlay renders the Phase 1 Victory / Defeat / Draw screen when an HQ is destroyed,
// returning true when the player requests a match restart (button click or R hotkey).
func drawMatchResultOverlay(ctx *ui.Context, view sim.View, playerTeam int) bool {
	winner := view.Winner()
	if winner < 0 {
		return false
	}

	title := "VICTORY"
	subtitle := "Enemy HQ destroyed!"
	accent := ui.TeamAccent(0)
	if winner == 2 {
		title = "DRAW"
		subtitle = "Both HQs destroyed simultaneously"
		accent = rl.NewColor(238, 202, 78, 255)
	} else if winner != playerTeam {
		title = "DEFEAT"
		subtitle = "Your HQ was destroyed"
		accent = ui.TeamAccent(1)
	}

	// Subtle translucent backdrop dim
	rl.DrawRectangle(0, 0, int32(ctx.ScreenW), int32(ctx.ScreenH), rl.NewColor(8, 11, 16, 125))

	pw := ctx.S(360)
	ph := ctx.S(172)
	panel := ui.R((ctx.ScreenW-pw)*0.5, (ctx.ScreenH-ph)*0.5, pw, ph)
	ctx.Panel(panel)
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), int32(panel.W), 4, accent)

	ctx.CenteredBoldLabel(ui.R(panel.X, panel.Y+ctx.S(16), panel.W, ctx.S(38)), title, 32, accent)
	ctx.CenteredLabel(ui.R(panel.X, panel.Y+ctx.S(58), panel.W, ctx.S(22)), subtitle, 15, ctx.Style.TextPrimary)

	tickRate := view.GameData().Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	totalSec := int(view.Tick()) / tickRate
	ec := view.PlayerEconomy(playerTeam)
	stats := fmt.Sprintf("Time %02d:%02d   |   Sectors %d/%d", totalSec/60, totalSec%60, ec.SectorsOwned, ec.TotalSectors)
	ctx.CenteredLabel(ui.R(panel.X, panel.Y+ctx.S(86), panel.W, ctx.S(20)), stats, 13, ctx.Style.TextMuted)

	btnW := ctx.S(176)
	btnH := ctx.S(34)
	btn := ui.R(panel.X+(panel.W-btnW)*0.5, panel.Y+panel.H-btnH-ctx.S(18), btnW, btnH)
	clicked := ctx.Button(btn, "[R] Restart Match", false, accent)
	return clicked || rl.IsKeyPressed(rl.KeyR)
}

// drawOpeningPauseBanner shows a compact non-blocking banner below the top bar when a human match
// starts paused so the player can orient, queue units, and issue opening orders before starting.
// Returns true when the player clicks the Start button.
func drawOpeningPauseBanner(ctx *ui.Context, topOffset float32, playerTeam int) bool {
	pw := ctx.S(528)
	ph := ctx.S(36)
	panel := ui.R((ctx.ScreenW-pw)*0.5, topOffset+ctx.S(10), pw, ph)
	ctx.Panel(panel)
	accent := ui.TeamAccent(playerTeam)
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), 4, int32(panel.H), accent)

	ctx.Label(panel.X+ctx.S(14), panel.Y+ctx.S(10), "Match paused — queue units & give opening orders", 13, ctx.Style.TextPrimary)
	btnW := ctx.S(136)
	btn := ui.R(panel.X+panel.W-btnW-ctx.S(8), panel.Y+ctx.S(5), btnW, ctx.S(26))
	return ctx.Button(btn, "[Space] Start Match", true, accent)
}
