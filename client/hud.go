package client

import (
	"fmt"
	"math"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const topBarHeightPx float32 = 34.0

// hudState tracks transient client-only HUD interaction state (defence placement & idle factory cycling).
type hudState struct {
	armedDefenceKey string // "" = none, "gun_turret" = Turret [B], "howitzer_turret" = Howitzer [N]
	idleFacCursor   int
}

func (h *hudState) toggleDefence(key string, sel *selectionState) {
	if h.armedDefenceKey == key {
		h.armedDefenceKey = ""
		return
	}
	h.armedDefenceKey = key
	if sel != nil {
		sel.attackMoveArmed = false
		sel.attackGroundArmed = false
		sel.patrolArmed = false
	}
}

// collectIdleFactories returns a deterministic ascending-ID slice of friendly idle factories
// for the top-bar counter and '.' cycling.
func collectIdleFactories(snaps []sim.UnitSnapshot, playerTeam int) []*sim.UnitSnapshot {
	var idleFacs []*sim.UnitSnapshot
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() || u.Team != playerTeam {
			continue
		}
		if u.Kind == sim.EntityStructure && u.IsFactory && len(u.BuildQueue) == 0 {
			idleFacs = append(idleFacs, u)
		}
	}
	return idleFacs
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
	h.armedDefenceKey = ""
	if cam != nil {
		cam.X = target.Pos.X
		cam.Y = target.Pos.Y
		cam.Clamp()
	}
}

// topBarHeightFor returns the total logical height of the match top bar (automatically switching
// to a clean 2-row compact layout when ScreenW/Scale < 1180 so 200% UI scale at 1280x720 fits
// without button collisions).
func topBarHeightFor(screenW, scale float32) float32 {
	return ui.ToolbarHeight(screenW, scale, topBarHeightPx, 30, 1180)
}

// drawTopBar renders the thin full-width match HUD bar via ui.Toolbar (stored resources,
// income/demand, efficiency %, sector ownership count, match clock, defence placement toggles,
// idle factory counter, pitch/isoline toggles, Menu, and Help). Returns (barHeightPx, menuClicked).
func (h *hudState) drawTopBar(
	ctx *ui.Context,
	view sim.View,
	snaps []sim.UnitSnapshot,
	sel *selectionState,
	cam *Camera,
	tr *render.TerrainRenderer,
	playerTeam int,
	paused bool,
	spectator bool,
	showHelp *bool,
) (float32, bool) {
	tb := ctx.BeginToolbar(topBarHeightPx, 30, 8, 6, ctx.Theme.ToolbarWrapLogicalW)
	twoRow := tb.TwoRow()
	ec := view.PlayerEconomy(playerTeam)
	accent := ui.TeamAccent(playerTeam)
	menuClicked := false

	// 1. Stored resource bar + numeric readout
	barW := float32(136)
	if twoRow {
		barW = 104
	}
	resRect := tb.Row1Left(barW).InsetXY(0, ctx.S(3))
	frac := float32(0)
	if ec.Cap > 0 {
		frac = float32(vec.Clamp(ec.Stored/ec.Cap, 0, 1))
	}
	fillCol := rl.NewColor(64, 162, 236, 235)
	if ec.Efficiency < 0.995 {
		fillCol = rl.NewColor(232, 92, 74, 235)
	}
	ctx.ProgressBar(resRect, frac, fillCol)
	rl.DrawRectangleLines(int32(resRect.X), int32(resRect.Y), int32(resRect.W), int32(resRect.H), ctx.Style.PanelBorder)
	resTxt := fmt.Sprintf("%.0f / %.0f", math.Round(ec.Stored), ec.Cap)
	if twoRow {
		resTxt = fmt.Sprintf("%.0f/%.0f", math.Round(ec.Stored), ec.Cap)
	}
	ctx.CenteredBoldLabel(resRect, resTxt, 12, rl.RayWhite)

	// 2. +income / -demand / efficiency %
	incR := tb.Row1Left(40)
	ui.DrawMonoText(fmt.Sprintf("+%.1f", ec.IncomeRate), int32(incR.X), int32(incR.Y+ctx.S(5)), ctx.FontSize(13), ctx.Style.Good)
	demCol := ctx.Style.TextMuted
	if ec.DemandRate > 0.05 {
		demCol = rl.NewColor(248, 186, 78, 255)
	}
	demR := tb.Row1Left(42)
	ui.DrawMonoText(fmt.Sprintf("-%.1f", ec.DemandRate), int32(demR.X), int32(demR.Y+ctx.S(5)), ctx.FontSize(13), demCol)
	effPct := int(math.Round(vec.Clamp(ec.Efficiency, 0, 1) * 100.0))
	effCol := ctx.Style.Good
	if effPct < 100 {
		effCol = ctx.Style.Danger
	}
	effR := tb.Row1Left(36)
	ui.DrawMonoText(fmt.Sprintf("%3d%%", effPct), int32(effR.X), int32(effR.Y+ctx.S(5)), ctx.FontSize(13), effCol)

	// 3. Sector count
	tb.Row1Divider()
	secTxt := fmt.Sprintf("Sectors %d/%d", ec.SectorsOwned, ec.TotalSectors)
	if twoRow {
		secTxt = fmt.Sprintf("Sec %d/%d", ec.SectorsOwned, ec.TotalSectors)
	}
	secR := tb.Row1LeftPx(ui.MeasureTextBold(secTxt, ctx.FontSize(13)).X + ctx.S(4))
	ctx.BoldLabel(secR.X, secR.Y+ctx.S(5), secTxt, 13, accent)

	// 4. Match clock (MM:SS)
	tb.Row1Divider()
	tickRate := view.GameData().Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	totalSec := int(view.Tick()) / tickRate
	clockR := tb.Row1Left(44)
	ui.DrawMonoText(fmt.Sprintf("%02d:%02d", totalSec/60, totalSec%60), int32(clockR.X), int32(clockR.Y+ctx.S(5)), ctx.FontSize(13), ctx.Style.TextPrimary)

	// Row 1 right side: Menu + Help
	menuRect := tb.Row1Right(64)
	if ctx.Button(menuRect, "Menu", false, accent) {
		menuClicked = true
	}
	ctx.RegisterHoverTooltip(ui.TooltipSpec{
		ID:     "topbar_menu",
		Anchor: menuRect,
		Title:  "Pause Menu [Esc]",
		Lines:  []string{"Pause match, adjust Settings, Restart, or return to Title"},
		Accent: accent,
	})

	helpW := float32(70)
	helpLbl := "? Help"
	if twoRow {
		helpW = 48
		helpLbl = "?"
	}
	helpRect := tb.Row1Right(helpW)
	if ctx.Button(helpRect, helpLbl, *showHelp, accent) {
		*showHelp = !*showHelp
	}
	ctx.RegisterHoverTooltip(ui.TooltipSpec{
		ID:     "topbar_help",
		Anchor: helpRect,
		Title:  "Controls Reference [?]",
		Lines:  []string{"Toggle keyboard & mouse/trackpad quick reference"},
		Accent: accent,
	})

	// 5. Defence placement buttons ([B] Turret, [N] Howitzer) + Idle Factory ('.') counter
	if !spectator {
		turDef := view.GameData().Units.Units["gun_turret"]
		turLabel := fmt.Sprintf("[B] Turret (%.0f)", turDef.Cost)
		turW := float32(120)
		if twoRow {
			turLabel = fmt.Sprintf("[B] Tur %.0f", turDef.Cost)
			turW = 86
		}
		btnRect := tb.CtrlLeft(turW)
		if ctx.Button(btnRect, turLabel, h.armedDefenceKey == "gun_turret", accent) {
			h.toggleDefence("gun_turret", sel)
		}
		ctx.RegisterHoverTooltip(buildDefenceTooltipSpec("topbar_turret", btnRect, "gun_turret", view.GameData(), accent))

		if howDef, hasHow := view.GameData().Units.Units["howitzer_turret"]; hasHow {
			howLabel := fmt.Sprintf("[N] Howitzer (%.0f)", howDef.Cost)
			howW := float32(136)
			if twoRow {
				howLabel = fmt.Sprintf("[N] How %.0f", howDef.Cost)
				howW = 92
			}
			howRect := tb.CtrlLeft(howW)
			if ctx.Button(howRect, howLabel, h.armedDefenceKey == "howitzer_turret", accent) {
				h.toggleDefence("howitzer_turret", sel)
			}
			ctx.RegisterHoverTooltip(buildDefenceTooltipSpec("topbar_howitzer", howRect, "howitzer_turret", view.GameData(), accent))
		}

		idleFacs := collectIdleFactories(snaps, playerTeam)
		facAccent := rl.NewColor(246, 186, 68, 255)
		facW := float32(78)
		if twoRow {
			facW = 68
		}
		facRect := tb.CtrlLeft(facW)
		if ctx.Button(facRect, fmt.Sprintf("[.] Fac %d", len(idleFacs)), len(idleFacs) > 0, facAccent) {
			h.cycleIdleFactory(idleFacs, sel, cam)
		}
		ctx.RegisterHoverTooltip(ui.TooltipSpec{
			ID:     "topbar_idle_fac",
			Anchor: facRect,
			Title:  "Idle Factories [.]",
			Lines:  []string{"Cycle camera & selection through idle friendly HQ/factories"},
			Accent: facAccent,
		})
	}

	// 6. View toggles (Pitch, Isolines) + PAUSED badge on right side
	if cam != nil {
		pitchW := float32(72)
		if twoRow {
			pitchW = 64
		}
		pitchRect := tb.CtrlRight(pitchW)
		if ctx.Button(pitchRect, fmt.Sprintf("[V] %.0f°", math.Round(cam.PitchDeg)), false, accent) {
			cam.CyclePitch()
		}
		ctx.RegisterHoverTooltip(ui.TooltipSpec{
			ID:     "topbar_pitch",
			Anchor: pitchRect,
			Title:  "Camera Tilt [V / Q / E]",
			Lines:  []string{"Cycle camera angle presets (70° / 60° / 80°)"},
			Accent: accent,
		})
	}
	if tr != nil {
		isoW := float32(82)
		if twoRow {
			isoW = 72
		}
		isoRect := tb.CtrlRight(isoW)
		isoMode := tr.ContourMode()
		isoLbl := fmt.Sprintf("[I] Iso %s", isoMode.Label())
		if twoRow {
			isoLbl = fmt.Sprintf("[I] %s", isoMode.Label())
		}
		if ctx.Button(isoRect, isoLbl, isoMode == render.ContourDense, accent) {
			tr.CycleContourMode()
		}
		ctx.RegisterHoverTooltip(ui.TooltipSpec{
			ID:     "topbar_iso",
			Anchor: isoRect,
			Title:  "Terrain Isolines [I]",
			Lines:  []string{"Cycle elevation contour density: 1x / 2x / Off"},
			Accent: accent,
		})
	}
	if paused {
		ctx.Badge(tb.CtrlRight(74), "PAUSED", rl.NewColor(210, 62, 54, 235), rl.RayWhite)
	}
	return tb.TotalHeight(), menuClicked
}

func buildDefenceTooltipSpec(id string, anchor ui.Rect, typeKey string, gd *data.GameData, accent rl.Color) ui.TooltipSpec {
	uDef, ok := gd.Units.Units[typeKey]
	if !ok {
		return ui.TooltipSpec{ID: id, Anchor: anchor, Title: typeKey, Accent: accent}
	}
	flow := 0.0
	if uDef.BuildSec > 0 {
		flow = uDef.Cost / uDef.BuildSec
	}
	lines := []string{
		fmt.Sprintf("Cost %.0f  ·  Build %.0fs (%.1f/s)  ·  HP %.0f  ·  Class %s", uDef.Cost, uDef.BuildSec, flow, uDef.HP, uDef.Class),
	}
	if wDef, hasW := gd.Weapons.Weapons[uDef.Weapon]; hasW {
		dmgTxt := fmt.Sprintf("%.0f", wDef.Damage)
		if wDef.Salvo > 1 {
			dmgTxt = fmt.Sprintf("%dx%.0f", wDef.Salvo, wDef.Damage)
		}
		lines = append(lines, fmt.Sprintf("Weapon: %s dmg / %.2fs  ·  Range %.0fu", dmgTxt, wDef.ReloadSec, wDef.Range))
	}
	lines = append(lines, "Place in owned sectors (max 3/sector, outside flag ring)")
	return ui.TooltipSpec{
		ID:     id,
		Anchor: anchor,
		Title:  uDef.Name,
		Lines:  lines,
		Accent: accent,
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

	// Collect ordered union of producible units across all selected factories
	seenBuild := make(map[string]bool, 12)
	var buildable []string
	for _, f := range facs {
		for _, k := range view.BuildableUnitsForFactory(f.TypeKey) {
			if !seenBuild[k] {
				seenBuild[k] = true
				buildable = append(buildable, k)
			}
		}
	}
	if len(buildable) == 0 {
		buildable = view.BuildableUnits()
	}
	rows := factoryPopupRowCount(len(buildable))
	gridH := float32(rows)*48 + float32(rows-1)*8
	popW := ctx.S(276)
	popH := ctx.S(20 + 24 + 8 + gridH + 8 + 16 + 34 + 20)

	panel := ctx.PopupNear(anchorRect, popW, popH, topOffset, minimapRect)
	ctx.Panel(panel)
	accent := ui.TeamAccent(playerTeam)
	col := ctx.VBox(panel.Inset(ctx.S(10)), 6)

	// Header: Title + flow draw + Repeat toggle
	title := "VEHICLE FACTORY"
	if len(facs) > 1 {
		title = fmt.Sprintf("FACTORIES (%d)", len(facs))
	} else if primary.IsHQ {
		title = "HEADQUARTERS"
	} else if primary.TypeKey == "robot_factory" {
		title = "ROBOT FACTORY"
	}
	hdr := ctx.HBox(col.CutTop(22), 6)
	repLbl := "Repeat"
	if anyRepeat {
		repLbl = "Repeat*"
	}
	if ctx.Button(hdr.CutRight(64), repLbl, anyRepeat, accent) {
		world.Enqueue(sim.Command{
			Kind:    sim.CmdToggleRepeat,
			Player:  playerTeam,
			UnitIDs: facIDs,
		})
	}
	flowStr := "IDLE"
	flowCol := ctx.Style.TextMuted
	if totalDraw > 0.05 {
		flowStr = fmt.Sprintf("-%.1f/s", totalDraw)
		flowCol = rl.NewColor(248, 186, 78, 255)
	}
	flowR := hdr.CutRightPx(ui.MeasureText(flowStr, ctx.FontSize(12)).X + ctx.S(4))
	titleR := hdr.Remaining()
	ctx.BoldLabel(titleR.X, titleR.Y+ctx.S(2), title, 14, accent)
	ctx.Label(flowR.X, flowR.Y+ctx.S(4), flowStr, 12, flowCol)

	col.Divider()

	// 2-column grid of producible unit cards
	gd := view.GameData()
	gridRect := col.CutTop(gridH)
	grid := ctx.Grid(gridRect, 2, 48, 8, 8)

	for _, key := range buildable {
		uDef, ok := gd.Units.Units[key]
		if !ok {
			continue
		}
		canBuild, unlockRem, _ := view.CanBuildUnit(playerTeam, key)
		r := grid.Next()
		cardAccent := accent
		if !canBuild {
			cardAccent = ctx.Style.PanelBorder
		}
		clicked, _ := ctx.Card(r, cardAccent, false)
		ctx.UnitIcon(ui.R(r.X+ctx.S(5), r.Y+ctx.S(8), ctx.S(32), ctx.S(32)), key, cardAccent)
		lblCol := ctx.Style.TextPrimary
		subTxt := fmt.Sprintf("%.0f  %.0fs", uDef.Cost, uDef.BuildSec)
		if !canBuild {
			lblCol = ctx.Style.TextMuted
			if unlockRem > 0.5 {
				rem := int(math.Ceil(unlockRem))
				subTxt = fmt.Sprintf("Unlock %d:%02d", rem/60, rem%60)
			} else {
				subTxt = "MAX CAP"
			}
		}
		ctx.Label(r.X+ctx.S(40), r.Y+ctx.S(9), shortUnitLabel(key, uDef.Name), 12, lblCol)
		ctx.Label(r.X+ctx.S(40), r.Y+ctx.S(27), subTxt, 11, ctx.Style.TextMuted)
		// 0.4 s UI-only hover tooltip with full combat/economy stats and counter hints
		var tipLines []string
		flowRate := 0.0
		if uDef.BuildSec > 0 {
			flowRate = uDef.Cost / uDef.BuildSec
		}
		tipLines = append(tipLines, fmt.Sprintf("Cost %.0f  •  %.0fs (%.1f/s)", uDef.Cost, uDef.BuildSec, flowRate))
		classStr := string(uDef.Class)
		if classStr == "" {
			classStr = "S"
		}
		tipLines = append(tipLines, fmt.Sprintf("HP %.0f  •  Mass %.0f (%s)  •  Spd %.1f", uDef.HP, uDef.Mass, classStr, uDef.Speed))
		if uDef.Weapon != "" {
			if wDef, hasW := gd.Weapons.Weapons[uDef.Weapon]; hasW {
				dmgTxt := fmt.Sprintf("DMG %.0f", wDef.Damage)
				if wDef.Salvo > 1 {
					dmgTxt = fmt.Sprintf("DMG %dx%.0f", wDef.Salvo, wDef.Damage)
				}
				rngTxt := fmt.Sprintf("Rng %.0f", wDef.Range)
				if wDef.MinRange > 0 {
					rngTxt = fmt.Sprintf("Rng %.0f-%.0f", wDef.MinRange, wDef.Range)
				}
				tipLines = append(tipLines, fmt.Sprintf("%s  •  Reload %.1fs  •  %s", dmgTxt, wDef.ReloadSec, rngTxt))
				var hints []string
				if wDef.ArmoredMult > 0 && wDef.ArmoredMult < 0.6 {
					hints = append(hints, "Anti-soft / scout")
				}
				if wDef.HighArc || wDef.Kind == "artillery" {
					hints = append(hints, "Indirect fire")
				}
				if wDef.SetupSec > 0 {
					hints = append(hints, fmt.Sprintf("%.1fs deploy", wDef.SetupSec))
				}
				if uDef.DirectionalArmor {
					hints = append(hints, "Directional armor")
				} else if uDef.IsSoftArmor() {
					hints = append(hints, "Light armor")
				}
				if len(hints) > 0 {
					tipLines = append(tipLines, strings.Join(hints, "  •  "))
				}
			}
		}
		if !canBuild {
			if unlockRem > 0.5 {
				rem := int(math.Ceil(unlockRem))
				tipLines = append(tipLines, fmt.Sprintf("Locked: unlocks in %d:%02d", rem/60, rem%60))
			} else {
				tipLines = append(tipLines, "Unit cap reached")
			}
		}
		if r.Contains(ctx.MouseX, ctx.MouseY) {
			ctx.RegisterHoverTooltip(ui.TooltipSpec{
				ID:     "fac_unit_" + key,
				Anchor: r,
				Title:  uDef.Name,
				Lines:  tipLines,
				Accent: cardAccent,
			})
		}
		if clicked && canBuild {
			world.Enqueue(sim.Command{
				Kind:    sim.CmdQueueUnit,
				Player:  playerTeam,
				UnitIDs: facIDs,
				Arg:     key,
			})
		}
	}

	// Queue strip (5 slots, right-click or left-click a filled slot to dequeue)
	qLblR := col.CutTop(14)
	ctx.Label(qLblR.X, qLblR.Y, "QUEUE (click slot to cancel)", 11, ctx.Style.TextMuted)
	maxQ := gd.Economy.FactoryMaxQueue
	if maxQ <= 0 {
		maxQ = 5
	}
	slotCols := ctx.EqualCols(col.CutTop(34), maxQ, 4)
	for s, sr := range slotCols {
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
				ctx.ProgressBar(ui.R(sr.X+2, sr.Y+sr.H-5, sr.W-4, 3), float32(primary.BuildProgress), rl.NewColor(244, 248, 255, 245))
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

	hintR := col.CutTop(14)
	ctx.Label(hintR.X, hintR.Y, "Right-click ground to set rally point", 11, ctx.Style.TextMuted)
}

// drawTurretPlacement2D draws the green/red placement ghost, status tooltip, and live weapon range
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

func factoryPopupRowCount(numBuildable int) int {
	rows := (numBuildable + 1) / 2
	if rows < 1 {
		return 1
	}
	return rows
}

func shortUnitLabel(key, fallback string) string {
	switch key {
	case "grunt_robot":
		return "Grunt"
	case "rocket_robot":
		return "Rocket"
	case "sniper_robot":
		return "Sniper"
	case "scout_buggy":
		return "Buggy"
	case "light_tank":
		return "Light"
	case "medium_tank":
		return "Battle"
	case "heavy_tank":
		return "Assault"
	case "artillery":
		return "Artillery"
	case "long_range_artillery":
		return "Long Art"
	case "missile_launcher":
		return "MLRS"
	case "howitzer_turret":
		return "Howitzer"
	default:
		return fallback
	}
}

func queueAbbrev(key string) string {
	switch key {
	case "grunt_robot":
		return "GR"
	case "rocket_robot":
		return "RK"
	case "sniper_robot":
		return "SN"
	case "scout_buggy":
		return "BG"
	case "light_tank":
		return "LT"
	case "medium_tank":
		return "BT"
	case "heavy_tank":
		return "AT"
	case "artillery":
		return "ART"
	case "long_range_artillery":
		return "LRA"
	case "missile_launcher":
		return "MLRS"
	case "howitzer_turret":
		return "HOW"
	default:
		return "U"
	}
}

// dominationBannerState formats the active domination banner label and hold progress [0..1].
func dominationBannerState(dom sim.DominationStatus) (label string, progress float32, active bool) {
	if !dom.Active || dom.Team < 0 {
		return "", 0, false
	}
	teamName := "BLUE"
	if dom.Team == 1 {
		teamName = "RED"
	}
	label = fmt.Sprintf("%s DOMINATION — %s", teamName, formatBuildCountdown(dom.RemainingSec))
	if dom.TotalSec > 0 {
		progress = float32(vec.Clamp(1.0-dom.RemainingSec/dom.TotalSec, 0, 1))
	}
	return label, progress, true
}

// drawDominationBanner renders a high-contrast centered countdown banner below the top bar whenever
// either side holds all non-enemy-home sectors (visible to both players and spectators).
func drawDominationBanner(ctx *ui.Context, view sim.View, topOffset float32, timeSec float64) {
	if ctx == nil || view == nil || view.Winner() >= 0 {
		return
	}
	dom := view.Domination()
	label, frac, active := dominationBannerState(dom)
	if !active {
		return
	}
	accent := ui.TeamAccent(dom.Team)
	pulseFreq := 4.4
	if dom.RemainingSec <= 15.0 {
		pulseFreq = 8.5
	}
	pulse := 0.5 + 0.5*math.Sin(timeSec*pulseFreq)
	borderCol := rl.NewColor(
		uint8(math.Min(255, float64(accent.R)+pulse*42)),
		uint8(math.Min(255, float64(accent.G)+pulse*42)),
		uint8(math.Min(255, float64(accent.B)+pulse*42)),
		uint8(185+pulse*70),
	)

	panel := ctx.DockRect(ui.AnchorTopCenter, ctx.S(336), ctx.S(42), 0, 8, topOffset)
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), int32(panel.W), int32(panel.H), rl.NewColor(10, 14, 20, 236))
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), 4, int32(panel.H), accent)
	rl.DrawRectangle(int32(panel.X+panel.W-4), int32(panel.Y), 4, int32(panel.H), accent)
	rl.DrawRectangleLinesEx(rl.NewRectangle(panel.X, panel.Y, panel.W, panel.H), float32(1.5+0.9*pulse), borderCol)

	col := ctx.VBox(panel.InsetXY(ctx.S(12), ctx.S(4)), 3)
	ctx.CenteredBoldLabel(col.CutTop(22), label, 16, rl.RayWhite)
	barRect := col.CutTop(5)
	ctx.ProgressBar(barRect, frac, accent)
	rl.DrawRectangleLines(int32(barRect.X), int32(barRect.Y), int32(barRect.W), int32(barRect.H), rl.NewColor(54, 68, 86, 210))
}

// drawMatchResultOverlay renders the Phase 1 Victory / Defeat / Draw screen when an HQ is destroyed,
// returning true when the player requests a match restart (button click or R hotkey).
func drawMatchResultOverlay(ctx *ui.Context, view sim.View, playerTeam int) bool {
	winner := view.Winner()
	if winner < 0 {
		return false
	}

	title := "VICTORY"
	dominationWin := view.HQAlive(0) && view.HQAlive(1)
	subtitle := "Enemy HQ destroyed!"
	if dominationWin {
		subtitle = "Sector domination achieved!"
	}
	accent := ui.TeamAccent(0)
	if winner == 2 {
		title = "DRAW"
		subtitle = "Both HQs destroyed simultaneously"
		accent = rl.NewColor(238, 202, 78, 255)
	} else if winner != playerTeam {
		title = "DEFEAT"
		if dominationWin {
			subtitle = "Enemy achieved sector domination"
		} else {
			subtitle = "Your HQ was destroyed"
		}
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
	panel := ctx.DockRect(ui.AnchorTopCenter, ctx.S(528), ctx.S(36), 0, 10, topOffset)
	ctx.Panel(panel)
	accent := ui.TeamAccent(playerTeam)
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), 4, int32(panel.H), accent)

	hb := ctx.HBox(panel.InsetXY(ctx.S(12), ctx.S(5)), 10)
	btnR := hb.CutRight(136)
	lblR := hb.Remaining()
	ctx.Label(lblR.X+ctx.S(2), lblR.Y+ctx.S(5), "Match paused — queue units & give opening orders", 13, ctx.Style.TextPrimary)
	return ctx.Button(btnR, "[Space] Start Match", true, accent)
}
