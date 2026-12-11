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
			} else if uDef.Wheeled {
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

func tooltipCardRect(ctx *ui.Context, x, y float32, info unitTooltipInfo, topOffset, minCardW, extraH float32) ui.Rect {
	titleSz := ui.MeasureTextBold(info.Title, 14)
	badgeSz := ui.MeasureTextBold(info.Badge, 10)
	l1Sz := ui.MeasureText(info.Line1, 12)
	l2Sz := ui.MeasureText(info.Line2, 11)

	textW := titleSz.X + badgeSz.X + ctx.S(24)
	if l1Sz.X > textW {
		textW = l1Sz.X
	}
	if l2Sz.X > textW {
		textW = l2Sz.X
	}
	iconSize := ctx.S(34)
	pad := ctx.S(10)
	cardW := pad + iconSize + ctx.S(10) + textW + pad
	if cardW < ctx.S(190) {
		cardW = ctx.S(190)
	}
	if cardW < minCardW {
		cardW = minCardW
	}
	cardH := tooltipCardHeight(ctx, info) + extraH

	// Clamp cleanly inside screen bounds
	if x+cardW > ctx.ScreenW-ctx.S(8) {
		x = ctx.ScreenW - cardW - ctx.S(8)
	}
	if x < ctx.S(8) {
		x = ctx.S(8)
	}
	if y+cardH > ctx.ScreenH-ctx.S(8) {
		y = ctx.ScreenH - cardH - ctx.S(8)
	}
	if y < topOffset+ctx.S(8) {
		y = topOffset + ctx.S(8)
	}
	return ui.R(x, y, cardW, cardH)
}

func drawTooltipCard(ctx *ui.Context, x, y float32, info unitTooltipInfo, topOffset, minCardW, extraH float32) ui.Rect {
	badgeSz := ui.MeasureTextBold(info.Badge, 10)
	iconSize := ctx.S(34)
	pad := ctx.S(10)

	accent := ui.TeamAccent(info.Team)
	r := tooltipCardRect(ctx, x, y, info, topOffset, minCardW, extraH)
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), rl.NewColor(12, 17, 24, 236))
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), accent)

	ctx.UnitIcon(ui.R(r.X+pad, r.Y+ctx.S(8), iconSize, iconSize), info.TypeKey, accent)

	tx := r.X + pad + iconSize + ctx.S(10)
	ty := r.Y + ctx.S(7)
	ctx.BoldLabel(tx, ty, info.Title, 14, rl.RayWhite)

	// Team badge top-right inside card
	bw := badgeSz.X + ctx.S(10)
	bh := ctx.S(15)
	bx := r.X + r.W - bw - pad
	by := r.Y + ctx.S(7)
	rl.DrawRectangle(int32(bx), int32(by), int32(bw), int32(bh), rl.NewColor(20, 28, 38, 235))
	rl.DrawRectangleLines(int32(bx), int32(by), int32(bw), int32(bh), accent)
	ui.DrawTextBold(info.Badge, bx+ctx.S(5), by+ctx.S(2), 10, accent)

	curY := ty + ctx.S(18)
	if info.ShowHP {
		barW := r.W - (tx - r.X) - pad
		col := rl.NewColor(80, 225, 95, 235)
		if info.HPFrac < 0.35 {
			col = rl.NewColor(245, 72, 64, 235)
		} else if info.HPFrac < 0.65 {
			col = rl.NewColor(245, 198, 60, 235)
		}
		ctx.ProgressBar(ui.R(tx, curY, barW, ctx.S(4)), info.HPFrac, col)
		curY += ctx.S(8)
	}
	if info.Line1 != "" {
		ctx.Label(tx, curY, info.Line1, 12, ctx.Style.TextPrimary)
		curY += ctx.S(15)
	}
	if info.Line2 != "" {
		ctx.Label(tx, curY, info.Line2, 11, ctx.Style.TextMuted)
	}
	return r
}

func multiSelectionCardRect(ctx *ui.Context, title, summary string, minCardW, extraH float32) ui.Rect {
	tSz := ui.MeasureTextBold(title, 13)
	sSz := ui.MeasureText(summary, 12)
	pad := ctx.S(10)
	cw := float32(math.Max(float64(tSz.X), float64(sSz.X))) + pad*2
	if cw < ctx.S(180) {
		cw = ctx.S(180)
	}
	if cw < minCardW {
		cw = minCardW
	}
	ch := ctx.S(46) + extraH
	return ui.R(ctx.S(12), ctx.ScreenH-ch-ctx.S(12), cw, ch)
}

func tooltipCardHeight(ctx *ui.Context, info unitTooltipInfo) float32 {
	cardH := ctx.S(46)
	if info.Line2 != "" {
		cardH += ctx.S(16)
	}
	if info.ShowHP {
		cardH += ctx.S(8)
	}
	return cardH
}

// drawUnitHoverAndSelectionTooltip renders a single fixed bottom-left inspector dock (zero
// battlefield overlap): shows the unit/building currently under the cursor while hovering,
// otherwise shows the active single-unit or multi-unit selection (with clickable stance pills
// when world != nil and owned mobile vehicles are selected).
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

	// Precompute active selection & stance controls so hovering over the interactive dock itself
	// never gets preempted by a unit rendered underneath the bottom-left card.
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

	var stanceMinW, stanceExtraH float32
	if showStances {
		_, _, _, _, _, _, rowW := stancePillMetrics(ctx, stances)
		stanceMinW = ctx.S(10)*2 + rowW
		stanceExtraH = ctx.S(28)
	}

	var singleInfo unitTooltipInfo
	var multiTitle, multiSummary string
	var activeDockRect ui.Rect
	if len(selected) == 1 {
		singleInfo = buildUnitTooltipInfo(selected[0], gd, playerTeam)
		cardH := tooltipCardHeight(ctx, singleInfo) + stanceExtraH
		activeDockRect = tooltipCardRect(ctx, ctx.S(12), ctx.ScreenH-cardH-ctx.S(12), singleInfo, topOffset, stanceMinW, stanceExtraH)
	} else if len(selected) > 1 {
		multiTitle, multiSummary = buildSelectionSummaryLines(selected, gd)
		activeDockRect = multiSelectionCardRect(ctx, multiTitle, multiSummary, stanceMinW, stanceExtraH)
	}

	pointerOnInteractiveDock := showStances && activeDockRect.Contains(ctx.MouseX, ctx.MouseY)

	// 1. Hover priority: show hovered unit/building cleanly in the bottom-left dock (no stance pills)
	if !ctx.ConsumedMouse && !pointerOnInteractiveDock && (sel == nil || !sel.boxDragging) && cam != nil {
		rlCam := cam.RaylibCamera()
		if hovered := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, ctx.MouseX, ctx.MouseY); hovered != nil {
			info := buildUnitTooltipInfo(hovered, gd, playerTeam)
			cardH := tooltipCardHeight(ctx, info)
			drawTooltipCard(ctx, ctx.S(12), ctx.ScreenH-cardH-ctx.S(12), info, topOffset, 0, 0)
			return
		}
	}

	// 2. Fallback: show active selection in the same bottom-left dock
	if len(selected) == 1 {
		cardH := tooltipCardHeight(ctx, singleInfo) + stanceExtraH
		r := drawTooltipCard(ctx, ctx.S(12), ctx.ScreenH-cardH-ctx.S(12), singleInfo, topOffset, stanceMinW, stanceExtraH)
		if showStances {
			drawStancePillRow(ctx, r, world, playerTeam, stances)
		}
	} else if len(selected) > 1 {
		pad := ctx.S(10)
		r := activeDockRect
		accent := ui.TeamAccent(selected[0].Team)
		rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), rl.NewColor(12, 17, 24, 232))
		rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), accent)
		ctx.BoldLabel(r.X+pad, r.Y+ctx.S(7), multiTitle, 13, accent)
		ctx.Label(r.X+pad, r.Y+ctx.S(25), multiSummary, 12, ctx.Style.TextPrimary)
		if showStances {
			drawStancePillRow(ctx, r, world, playerTeam, stances)
		}
	}
}
