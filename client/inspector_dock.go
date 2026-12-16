package client

import (
	"fmt"
	"math"
	"sort"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

type unitTooltipInfo struct {
	Title   string
	Badge   string
	Line1   string
	Line2   string
	TypeKey string
	Team    int
	ShowHP  bool
	HPFrac  float32
}

// buildUnitTooltipInfo constructs concise, readable identification & status lines for hovering or
// selecting a single living unit, turret, HQ, or factory.
func buildUnitTooltipInfo(u *sim.UnitSnapshot, gd *data.GameData, playerTeam int) unitTooltipInfo {
	if u == nil || gd == nil {
		return unitTooltipInfo{}
	}
	uDef, hasDef := gd.Units.Units[u.TypeKey]
	title := u.TypeKey
	if hasDef && uDef.Name != "" {
		title = uDef.Name
	}

	badge := "NEUTRAL"
	if u.Team == 0 {
		badge = "BLUE"
	} else if u.Team == 1 {
		badge = "RED"
	}

	info := unitTooltipInfo{
		Title:   title,
		Badge:   badge,
		TypeKey: u.TypeKey,
		Team:    u.Team,
	}

	// Line 1: HP / construction / speed / production status
	if u.Indestructible {
		if u.IsFactory {
			if len(u.BuildQueue) > 0 && u.BuildTimeLeftSec > 0 {
				if playerTeam < 0 || u.Team == playerTeam {
					itemName := u.BuildQueue[0]
					if idDef, ok := gd.Units.Units[itemName]; ok && idDef.Name != "" {
						itemName = idDef.Name
					}
					info.Line1 = fmt.Sprintf("Building %s (%s)", itemName, formatBuildCountdown(u.BuildTimeLeftSec))
				} else {
					info.Line1 = fmt.Sprintf("Producing (%s)", formatBuildCountdown(u.BuildTimeLeftSec))
				}
			} else if u.Team < 0 {
				info.Line1 = "Neutral factory (capture sector to claim)"
			} else {
				info.Line1 = "Indestructible  •  Idle"
			}
		} else {
			info.Line1 = "Indestructible"
		}
	} else if u.MaxHP > 0 {
		info.ShowHP = true
		info.HPFrac = float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
		hpTxt := fmt.Sprintf("HP %.0f / %.0f", math.Ceil(u.HP), math.Round(u.MaxHP))
		if u.UnderConstruction {
			info.Line1 = fmt.Sprintf("Constructing %d%%  •  %s", int(math.Round(vec.Clamp(u.BuildProgress, 0, 1)*100)), hpTxt)
		} else if u.IsFactory {
			if len(u.BuildQueue) > 0 && u.BuildTimeLeftSec > 0 {
				if playerTeam < 0 || u.Team == playerTeam {
					itemName := u.BuildQueue[0]
					if idDef, ok := gd.Units.Units[itemName]; ok && idDef.Name != "" {
						itemName = idDef.Name
					}
					info.Line1 = fmt.Sprintf("%s  •  Building %s (%s)", hpTxt, itemName, formatBuildCountdown(u.BuildTimeLeftSec))
				} else {
					info.Line1 = fmt.Sprintf("%s  •  Producing (%s)", hpTxt, formatBuildCountdown(u.BuildTimeLeftSec))
				}
			} else {
				info.Line1 = hpTxt + "  •  Idle"
			}
		} else if !uDef.Static && uDef.Speed > 0 {
			info.Line1 = fmt.Sprintf("%s  •  Speed %.1f", hpTxt, uDef.Speed)
			if uDef.Robot {
				info.Line1 += "  •  Robot"
				if u.Concealed {
					info.Line1 += "  •  STEALTH"
				} else if u.InCover {
					info.Line1 += "  •  COVER"
				}
			} else if uDef.IsWheeled() {
				info.Line1 += "  •  Wheeled"
			}
		} else {
			info.Line1 = hpTxt
		}
	}

	// Line 2: Weapon / role summary
	if hasDef && uDef.Weapon != "" {
		if wDef, ok := gd.Weapons.Weapons[uDef.Weapon]; ok {
			var parts []string
			switch {
			case wDef.Kind == "bullet":
				wLbl := "MG"
				if uDef.Weapon == "grunt_rifle" {
					wLbl = "Rifle"
				} else if uDef.Weapon == "sniper_rifle" {
					wLbl = "Sniper"
				}
				parts = append(parts, fmt.Sprintf("%s %.0f / %.2fs", wLbl, wDef.Damage, wDef.ReloadSec))
				if wDef.ArmoredMult > 0 && wDef.ArmoredMult < 0.5 {
					parts = append(parts, "anti-soft")
				}
			case wDef.Kind == "artillery":
				parts = append(parts, fmt.Sprintf("Howitzer %.0f / %.1fs", wDef.Damage, wDef.ReloadSec))
			case wDef.Kind == "rocket":
				if wDef.Salvo > 1 {
					parts = append(parts, fmt.Sprintf("Rockets %dx%.0f / %.1fs", wDef.Salvo, wDef.Damage, wDef.ReloadSec))
				} else {
					parts = append(parts, fmt.Sprintf("Rocket %.0f / %.1fs", wDef.Damage, wDef.ReloadSec))
				}
			case wDef.Salvo > 1:
				parts = append(parts, fmt.Sprintf("Twin %dx%.0f / %.1fs", wDef.Salvo, wDef.Damage, wDef.ReloadSec))
			default:
				parts = append(parts, fmt.Sprintf("Cannon %.0f / %.1fs", wDef.Damage, wDef.ReloadSec))
			}
			if shouldShowDeployBar(u) {
				parts = append(parts, fmt.Sprintf("Deploying %d%%", int(math.Round(vec.Clamp(u.DeployProgress, 0, 1)*100))))
			} else if u.DeployTotal > 0 {
				parts = append(parts, fmt.Sprintf("Setup: %.1fs", u.DeployTotal))
			} else if wDef.SetupSec > 0 {
				parts = append(parts, fmt.Sprintf("Setup: %.1fs", wDef.SetupSec))
			}
			if uDef.FireWhenStopped {
				parts = append(parts, "fires stopped")
			}
			if shouldShowRechargeBar(u) {
				parts = append(parts, fmt.Sprintf("reloading %.1fs", u.ReloadRemaining))
			}
			info.Line2 = strings.Join(parts, "  •  ")
		}
	} else if u.IsHQ {
		info.Line2 = "Command HQ  •  Grunt, Buggy, Light tank"
	} else if u.IsFactory {
		if u.TypeKey == "robot_factory" {
			info.Line2 = "Robot Factory  •  Produces bipedal robots"
		} else {
			info.Line2 = "Vehicle Factory  •  Produces vehicles"
		}
	}
	return info
}

// buildSelectionSummaryLines formats a compact multi-unit breakdown ("2x Scout buggy, 1x Light tank").
func buildSelectionSummaryLines(selected []*sim.UnitSnapshot, gd *data.GameData) (string, string) {
	if len(selected) == 0 {
		return "", ""
	}
	counts := make(map[string]int, 6)
	for _, u := range selected {
		counts[u.TypeKey]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	orderRank := func(k string) int {
		switch k {
		case "scout_buggy":
			return 0
		case "light_tank":
			return 1
		case "medium_tank":
			return 2
		case "heavy_tank":
			return 3
		case "artillery":
			return 4
		case "long_range_artillery":
			return 5
		case "missile_launcher":
			return 6
		case "gun_turret":
			return 7
		case "howitzer_turret":
			return 8
		case "hq":
			return 9
		case "factory":
			return 10
		default:
			return 99
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := orderRank(keys[i]), orderRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		name := k
		if gd != nil {
			if uDef, ok := gd.Units.Units[k]; ok && uDef.Name != "" {
				name = uDef.Name
			}
		}
		parts = append(parts, fmt.Sprintf("%dx %s", counts[k], name))
	}
	return fmt.Sprintf("Selected (%d)", len(selected)), strings.Join(parts, ", ")
}

var mixedStanceColor = rl.NewColor(142, 150, 162, 255)

func nextFireStance(s sim.FireStance) sim.FireStance {
	switch s {
	case sim.FireAtWill:
		return sim.HoldFire
	default:
		return sim.FireAtWill
	}
}

func nextMoveStance(s sim.MoveStance) sim.MoveStance {
	switch s {
	case sim.MoveManeuver:
		return sim.MoveRoam
	case sim.MoveRoam:
		return sim.MoveHold
	default:
		return sim.MoveManeuver
	}
}

func moveStancePill(s sim.MoveStance, mixed bool) (string, rl.Color) {
	if mixed {
		return "[J] Mixed", mixedStanceColor
	}
	switch s {
	case sim.MoveHold:
		return "[J] Hold", rl.NewColor(246, 186, 68, 255)
	case sim.MoveRoam:
		return "[J] Roam", rl.NewColor(242, 118, 74, 255)
	default:
		return "[J] Maneuver", rl.NewColor(84, 198, 232, 255)
	}
}

func fireStancePill(s sim.FireStance, mixed bool) (string, rl.Color) {
	if mixed {
		return "[F] Mixed", mixedStanceColor
	}
	switch s {
	case sim.HoldFire:
		return "[F] Hold Fire", rl.NewColor(218, 96, 92, 255)
	default:
		return "[F] Fire at Will", rl.NewColor(88, 224, 118, 255)
	}
}

type selectionStanceSummary struct {
	vehicleIDs []uint32
	fireStance sim.FireStance
	fireMixed  bool
	moveStance sim.MoveStance
	moveMixed  bool
}

func summarizeSelectionStances(selected []*sim.UnitSnapshot, playerTeam int) selectionStanceSummary {
	var out selectionStanceSummary
	for _, u := range selected {
		if u == nil || !u.Kind.IsVehicle() {
			continue
		}
		if playerTeam >= 0 && u.Team != playerTeam {
			continue
		}
		if len(out.vehicleIDs) == 0 {
			out.fireStance = u.FireStance
			out.moveStance = u.MoveStance
		} else {
			if u.FireStance != out.fireStance {
				out.fireMixed = true
			}
			if u.MoveStance != out.moveStance {
				out.moveMixed = true
			}
		}
		out.vehicleIDs = append(out.vehicleIDs, u.ID)
	}
	return out
}

func collectSelectedStances(snaps []sim.UnitSnapshot, sel *selectionState, playerTeam int) selectionStanceSummary {
	if sel == nil || len(sel.selected) == 0 {
		return selectionStanceSummary{}
	}
	var out selectionStanceSummary
	for i := range snaps {
		u := &snaps[i]
		if !sel.selected[u.ID] || !u.Kind.IsVehicle() {
			continue
		}
		if playerTeam >= 0 && u.Team != playerTeam {
			continue
		}
		if len(out.vehicleIDs) == 0 {
			out.fireStance = u.FireStance
			out.moveStance = u.MoveStance
		} else {
			if u.FireStance != out.fireStance {
				out.fireMixed = true
			}
			if u.MoveStance != out.moveStance {
				out.moveMixed = true
			}
		}
		out.vehicleIDs = append(out.vehicleIDs, u.ID)
	}
	return out
}

func nextMoveStanceForSelection(stances selectionStanceSummary) sim.MoveStance {
	if stances.moveMixed {
		return sim.MoveManeuver
	}
	return nextMoveStance(stances.moveStance)
}

func nextFireStanceForSelection(stances selectionStanceSummary) sim.FireStance {
	if stances.fireMixed {
		return sim.FireAtWill
	}
	return nextFireStance(stances.fireStance)
}

func enqueueCycleMoveStance(world *sim.World, playerTeam int, stances selectionStanceSummary) bool {
	if world == nil || len(stances.vehicleIDs) == 0 {
		return false
	}
	next := nextMoveStanceForSelection(stances)
	world.Enqueue(sim.Command{
		Kind:    sim.CmdSetMoveStance,
		Player:  playerTeam,
		UnitIDs: append([]uint32(nil), stances.vehicleIDs...),
		Value:   float64(next),
	})
	return true
}

func enqueueCycleFireStance(world *sim.World, playerTeam int, stances selectionStanceSummary) bool {
	if world == nil || len(stances.vehicleIDs) == 0 {
		return false
	}
	next := nextFireStanceForSelection(stances)
	world.Enqueue(sim.Command{
		Kind:    sim.CmdSetFireStance,
		Player:  playerTeam,
		UnitIDs: append([]uint32(nil), stances.vehicleIDs...),
		Value:   float64(next),
	})
	return true
}

func stancePillMetrics(ctx *ui.Context, stances selectionStanceSummary) (moveLbl string, moveCol rl.Color, moveW float32, fireLbl string, fireCol rl.Color, fireW float32, rowW float32) {
	moveLbl, moveCol = moveStancePill(stances.moveStance, stances.moveMixed)
	fireLbl, fireCol = fireStancePill(stances.fireStance, stances.fireMixed)
	fs := ctx.FontSize(11)
	mSz := ui.MeasureTextBold(moveLbl, fs)
	fSz := ui.MeasureTextBold(fireLbl, fs)
	moveW = mSz.X + ctx.S(16)
	fireW = fSz.X + ctx.S(16)
	rowW = moveW + ctx.S(6) + fireW
	return
}

func drawStancePill(ctx *ui.Context, r ui.Rect, label string, accent rl.Color) bool {
	hover := r.Contains(ctx.MouseX, ctx.MouseY)
	if hover {
		ctx.ConsumedMouse = true
	}
	bg := rl.NewColor(
		uint8(14+int(accent.R)/7),
		uint8(18+int(accent.G)/7),
		uint8(24+int(accent.B)/7),
		236,
	)
	border := rl.NewColor(accent.R, accent.G, accent.B, 210)
	fg := accent
	if hover {
		bg = rl.NewColor(
			uint8(24+int(accent.R)/4),
			uint8(30+int(accent.G)/4),
			uint8(38+int(accent.B)/4),
			248,
		)
		border = accent
		fg = rl.RayWhite
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangle(int32(r.X), int32(r.Y), 2, int32(r.H), accent)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)
	ctx.CenteredBoldLabel(r, label, 11, fg)
	return hover && ctx.MousePressed
}

func drawStancePillRow(ctx *ui.Context, r ui.Rect, world *sim.World, playerTeam int, stances selectionStanceSummary) {
	if world == nil || len(stances.vehicleIDs) == 0 {
		return
	}
	if r.Contains(ctx.MouseX, ctx.MouseY) {
		ctx.ConsumedMouse = true
	}
	pad := ctx.S(10)
	pillH := ctx.S(20)
	pillGap := ctx.S(6)
	pillY := r.Y + r.H - pillH - ctx.S(7)

	divY := int32(pillY - ctx.S(5))
	rl.DrawLine(int32(r.X+pad), divY, int32(r.X+r.W-pad), divY, rl.NewColor(44, 58, 76, 195))

	moveLbl, moveCol, moveW, fireLbl, fireCol, fireW, _ := stancePillMetrics(ctx, stances)
	moveRect := ui.R(r.X+pad, pillY, moveW, pillH)
	fireRect := ui.R(moveRect.X+moveRect.W+pillGap, pillY, fireW, pillH)

	if drawStancePill(ctx, moveRect, moveLbl, moveCol) {
		enqueueCycleMoveStance(world, playerTeam, stances)
	}
	if drawStancePill(ctx, fireRect, fireLbl, fireCol) {
		enqueueCycleFireStance(world, playerTeam, stances)
	}
}

func unitAutoCardSpec(ctx *ui.Context, info unitTooltipInfo, minCardW, extraBottom float32) ui.AutoCardSpec {
	accent := ui.TeamAccent(info.Team)
	barCol := ui.HealthColor(info.HPFrac, ctx.Style)
	minWLogical := float32(190)
	if ctx != nil && ctx.Scale > 0 && minCardW/ctx.Scale > minWLogical {
		minWLogical = minCardW / ctx.Scale
	}
	return ui.AutoCardSpec{
		Title:       info.Title,
		Badge:       info.Badge,
		BadgeColor:  accent,
		IconTypeKey: info.TypeKey,
		Accent:      accent,
		BgColor:     rl.NewColor(12, 17, 24, 236),
		ShowBar:     info.ShowHP,
		BarFrac:     info.HPFrac,
		BarColor:    barCol,
		Lines: []ui.AutoCardLine{
			{Text: info.Line1, Size: 12, Color: ctx.Style.TextPrimary},
			{Text: info.Line2, Size: 11, Color: ctx.Style.TextMuted},
		},
		MinW:        minWLogical,
		MaxWFrac:    0.46,
		ExtraBottom: extraBottom,
	}
}

func multiAutoCardSpec(ctx *ui.Context, title, summary string, team int, minCardW, extraBottom float32) ui.AutoCardSpec {
	accent := ui.TeamAccent(team)
	minWLogical := float32(180)
	if ctx != nil && ctx.Scale > 0 && minCardW/ctx.Scale > minWLogical {
		minWLogical = minCardW / ctx.Scale
	}
	return ui.AutoCardSpec{
		Title:   title,
		Accent:  accent,
		BgColor: rl.NewColor(12, 17, 24, 232),
		Lines: []ui.AutoCardLine{
			{Text: summary, Size: 12, Color: ctx.Style.TextPrimary},
		},
		MinW:        minWLogical,
		MaxWFrac:    0.46,
		ExtraBottom: extraBottom,
	}
}

// drawUnitHoverAndSelectionTooltip renders a single fixed bottom-left inspector dock via ui.AutoCard
// (zero battlefield overlap): shows the unit/building currently under the cursor while hovering,
// otherwise shows the active single-unit or multi-unit selection with clickable stance pills.
func drawUnitHoverAndSelectionTooltip(
	ctx *ui.Context,
	world *sim.World,
	view sim.View,
	snaps []sim.UnitSnapshot,
	alpha float64,
	hoverPos vec.Vec3,
	hoverOK bool,
	cam *Camera,
	sel *selectionState,
	topOffset float32,
	playerTeam int,
) {
	if ctx == nil || view == nil || len(snaps) == 0 {
		return
	}
	gd := view.GameData()

	var selected []*sim.UnitSnapshot
	if sel != nil && len(sel.selected) > 0 {
		for i := range snaps {
			u := &snaps[i]
			if sel.selected[u.ID] && u.Kind.IsSelectable() {
				selected = append(selected, u)
			}
		}
	}
	stances := summarizeSelectionStances(selected, playerTeam)
	showStances := world != nil && len(stances.vehicleIDs) > 0

	var stanceMinW, stanceExtraLogical float32
	if showStances {
		_, _, _, _, _, _, rowW := stancePillMetrics(ctx, stances)
		stanceMinW = ctx.S(10)*2 + rowW
		stanceExtraLogical = 28
	}

	var activeSpec ui.AutoCardSpec
	var activeDockRect ui.Rect
	hasSelectionDock := false
	if len(selected) == 1 {
		activeSpec = unitAutoCardSpec(ctx, buildUnitTooltipInfo(selected[0], gd, playerTeam), stanceMinW, stanceExtraLogical)
		w, h := ctx.MeasureAutoCard(activeSpec)
		activeDockRect = ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
		hasSelectionDock = true
	} else if len(selected) > 1 {
		title, summary := buildSelectionSummaryLines(selected, gd)
		activeSpec = multiAutoCardSpec(ctx, title, summary, selected[0].Team, stanceMinW, stanceExtraLogical)
		w, h := ctx.MeasureAutoCard(activeSpec)
		activeDockRect = ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
		hasSelectionDock = true
	}

	pointerOnInteractiveDock := showStances && hasSelectionDock && activeDockRect.Contains(ctx.MouseX, ctx.MouseY)

	// 1. Hover priority: show hovered unit/building cleanly in the bottom-left dock (no stance pills)
	if !ctx.ConsumedMouse && !pointerOnInteractiveDock && (sel == nil || !sel.boxDragging) && cam != nil {
		rlCam := cam.RaylibCamera()
		if hovered := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, ctx.MouseX, ctx.MouseY); hovered != nil {
			spec := unitAutoCardSpec(ctx, buildUnitTooltipInfo(hovered, gd, playerTeam), 0, 0)
			w, h := ctx.MeasureAutoCard(spec)
			r := ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
			ctx.DrawAutoCard(r, spec)
			return
		}
	}

	// 2. Fallback: show active selection in the same bottom-left dock
	if hasSelectionDock {
		ctx.DrawAutoCard(activeDockRect, activeSpec)
		if showStances {
			drawStancePillRow(ctx, activeDockRect, world, playerTeam, stances)
		}
	}
}

// drawCornerTerrainReadout renders a compact fixed bottom-right corner readout describing the
// hovered sector (name, owner/home, income, factory type) and terrain cell (surface/bridge,
// elevation, slope class, vehicle speed modifier). Zero floating battlefield tooltips!
func drawCornerTerrainReadout(
	ctx *ui.Context,
	view sim.View,
	ter *terrain.Terrain,
	hoverPos vec.Vec3,
	hoverOK bool,
	playerTeam int,
) {
	if ctx == nil || view == nil || ter == nil || !hoverOK {
		return
	}
	// Hide while cursor is hovering over UI chrome so the corner stays crisp.
	if ctx.ConsumedMouse {
		return
	}
	if hoverPos.X < 0 || hoverPos.X >= float64(ter.Width) || hoverPos.Y < 0 || hoverPos.Y >= float64(ter.Height) {
		return
	}

	// 1. Sector line
	secTitle := "Wilderness"
	secBadge := ""
	secBadgeCol := rl.NewColor(140, 152, 168, 220)
	secMeta := ""
	sid := ter.SectorAt(hoverPos.X, hoverPos.Y)
	if sid >= 0 {
		for _, s := range view.SectorStates() {
			if s.ID != sid {
				continue
			}
			secTitle = s.Name
			if secTitle == "" {
				secTitle = fmt.Sprintf("Sector %d", s.ID+1)
			}
			switch s.Owner {
			case 0:
				secBadge = "BLUE"
				secBadgeCol = ui.TeamAccent(0)
			case 1:
				secBadge = "RED"
				secBadgeCol = ui.TeamAccent(1)
			default:
				secBadge = "NEUTRAL"
				secBadgeCol = rl.NewColor(140, 152, 168, 220)
			}
			if s.HomePlayer >= 0 {
				secBadge += " HQ"
			}
			var parts []string
			if s.Income > 0 {
				parts = append(parts, fmt.Sprintf("+%.1f/s", s.Income))
			}
			for _, fac := range ter.Meta.Factories {
				if fac.SectorID == s.ID {
					switch fac.Kind {
					case "robot_factory":
						parts = append(parts, "Robot Fac")
					default:
						parts = append(parts, "Factory")
					}
					break
				}
			}
			if s.Contested {
				parts = append(parts, "CONTESTED")
			}
			secMeta = strings.Join(parts, "  •  ")
			break
		}
	}

	// 2. Terrain / Bridge line (water-relative elevation + data-driven wading thresholds)
	surf := ter.SurfaceAt(hoverPos.X, hoverPos.Y)
	zVal := ter.HeightAt(hoverPos.X, hoverPos.Y)
	bridgeLabel := ""
	onIntactBridge := false
	if deckZ, _, bIdx, sIdx, onBridge := ter.BridgeDeckAt(hoverPos.X, hoverPos.Y); onBridge {
		zVal = deckZ
		if bIdx >= 0 && bIdx < len(ter.Bridges) && sIdx >= 0 && sIdx < len(ter.Bridges[bIdx].Segments) {
			seg := &ter.Bridges[bIdx].Segments[sIdx]
			if seg.Destroyed {
				bridgeLabel = fmt.Sprintf("Bridge #%d (Collapsed)", seg.BridgeID)
			} else {
				bridgeLabel = fmt.Sprintf("Bridge #%d", seg.BridgeID)
				onIntactBridge = true
			}
		}
	}
	uniWade, heavyWade := terrainWadeThresholds(view.GameData())
	slopeClass := ter.SlopeClassAt(hoverPos.X, hoverPos.Y)
	line2, effSlope := formatCornerTerrainReadoutLine(surf, zVal, ter.WaterLevel, slopeClass, bridgeLabel, onIntactBridge, uniWade, heavyWade)
	slopeCol := ctx.Style.TextMuted
	switch effSlope {
	case terrain.SlopeSteep:
		slopeCol = ctx.Style.Warning
	case terrain.SlopeCliff:
		slopeCol = ctx.Style.Danger
	}

	spec := ui.AutoCardSpec{
		Title:       secTitle,
		Badge:       secBadge,
		BadgeColor:  secBadgeCol,
		MetaRight:   secMeta,
		BorderColor: ctx.Style.PanelBorder,
		BgColor:     rl.NewColor(12, 17, 24, 218),
		Lines: []ui.AutoCardLine{
			{Text: line2, Size: 11, Color: slopeCol},
		},
		MinW:     220,
		MaxWFrac: 0.44,
	}
	w, h := ctx.MeasureAutoCard(spec)
	r := ctx.DockRect(ui.AnchorBottomRight, w, h, 12, 12, 0)
	ctx.DrawAutoCard(r, spec)
	_ = playerTeam
}

// terrainWadeThresholds derives live universal (wheeled) & heavy-armor wading depth limits
// directly from units.json (*0.88 NavGrid safety margin).
func terrainWadeThresholds(gd *data.GameData) (uniWade, heavyWade float64) {
	uniWade = 0.48
	heavyWade = 1.28
	if gd == nil || len(gd.Units.Units) == 0 {
		return uniWade, heavyWade
	}
	minW, maxW := 99.0, 0.0
	for _, u := range gd.Units.Units {
		if u.Static || u.WadeDepth <= 0 {
			continue
		}
		eff := u.WadeDepth * 0.88
		if eff < minW {
			minW = eff
		}
		if eff > maxW {
			maxW = eff
		}
	}
	if minW < 90.0 {
		uniWade = minW
	}
	if maxW > 0 {
		heavyWade = maxW
	}
	return uniWade, heavyWade
}

// formatCornerTerrainReadoutLine formats the bottom-right HUD terrain summary line using
// water-relative elevation, live wading depth bands, and cliff/bridge passability rules.
func formatCornerTerrainReadoutLine(
	surf data.SurfaceDef,
	zVal, waterLevel float64,
	slopeClass terrain.SlopeClass,
	bridgeLabel string,
	onIntactBridge bool,
	uniWade, heavyWade float64,
) (string, terrain.SlopeClass) {
	surfLabel := prettySurfaceName(surf.Name)
	inWater := false
	waterDepth := 0.0
	if bridgeLabel != "" {
		surfLabel = bridgeLabel
	} else if zVal < waterLevel {
		inWater = true
		waterDepth = waterLevel - zVal
	} else if surf.IsDeepWater() {
		// Edge 2u water cell whose 1u interpolated height sits right at WaterLevel.
		inWater = true
		waterDepth = 0.0
	}

	if inWater {
		switch {
		case waterDepth <= uniWade:
			surfLabel = fmt.Sprintf("Fordable Water (%.1fm)", waterDepth)
		case waterDepth <= heavyWade:
			surfLabel = fmt.Sprintf("Shallow Water (%.1fm)", waterDepth)
		default:
			surfLabel = fmt.Sprintf("Deep Water (%.1fm)", waterDepth)
		}
	}

	effSlope := terrain.SlopeGentle
	slopeLbl := "Gentle"
	if !onIntactBridge {
		effSlope = slopeClass
		switch slopeClass {
		case terrain.SlopeSteep:
			slopeLbl = "Steep"
		case terrain.SlopeCliff:
			slopeLbl = "Cliff"
		}
	}

	spdLbl := "Impassable"
	if onIntactBridge {
		mod := surf.SpeedFor(data.LocomotionTracks)
		if mod <= 0 {
			mod = data.MaxSurfaceSpeedCap
		}
		spdLbl = fmt.Sprintf("%d%% spd", int(math.Round(mod*100)))
	} else if inWater {
		if effSlope != terrain.SlopeCliff {
			if waterDepth <= uniWade {
				spdLbl = "Wadeable"
			} else if waterDepth <= heavyWade {
				spdLbl = "Heavy Wade"
			}
		}
	} else if surf.AnyPassable() && effSlope != terrain.SlopeCliff {
		mod := surf.SpeedFor(data.LocomotionTracks)
		if mod <= 0 {
			mod = surf.SpeedFor(data.LocomotionFoot)
		}
		spdLbl = fmt.Sprintf("%d%% spd", int(math.Round(mod*100)))
		if surf.DPS > 0 {
			spdLbl += fmt.Sprintf(" (%.0f DPS)", surf.DPS)
		} else if !surf.PassableFor(data.LocomotionWheels) {
			spdLbl += " (no wheels)"
		}
	}

	relZ := zVal - waterLevel
	elevStr := fmt.Sprintf("Elev %+.1fm", relZ)
	if math.Abs(relZ) < 0.05 {
		elevStr = "Elev 0.0m"
	}
	return fmt.Sprintf("%s  •  %s  •  %s  •  %s", surfLabel, elevStr, slopeLbl, spdLbl), effSlope
}

func prettySurfaceName(name string) string {
	if name == "" {
		return "Ground"
	}
	parts := strings.Split(name, "_")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}
