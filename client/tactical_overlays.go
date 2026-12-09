package client

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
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

func drawUnitStatusBars(snaps []sim.UnitSnapshot, alpha float64, cam *Camera, sel *selectionState, showAll bool, playerTeam int) {
	rlCam := cam.RaylibCamera()
	var unitGroups map[uint32]string
	if sel != nil {
		unitGroups = buildUnitGroupLabels(sel.groups)
	}

	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() {
			continue
		}
		isSel := sel != nil && sel.isSelected(u.ID)
		damaged := !u.Indestructible && u.HP < u.MaxHP-0.5
		showBuildTimer := shouldShowBuildTimer(u)
		showRecharge := shouldShowRechargeBar(u)
		groupLbl := ""
		if unitGroups != nil && (playerTeam < 0 || u.Team == playerTeam) {
			groupLbl = unitGroups[u.ID]
		}
		hasGroup := groupLbl != ""
		drawHP := !u.Indestructible && u.MaxHP > 0 && (damaged || isSel || showAll || u.UnderConstruction || showBuildTimer)
		if !drawHP && !u.UnderConstruction && !u.Sinking && !showRecharge && !showBuildTimer && !hasGroup {
			continue
		}
		rect := unitScreenRect(u, alpha, rlCam, cam, 9.0)

		barW := int32(28)
		if u.IsHQ {
			barW = int32(math.Round(vec.Clamp(float64(rect.W)*0.84, 48, 180)))
		} else if u.IsFactory {
			barW = int32(math.Round(vec.Clamp(float64(rect.W)*0.96, 44, 170)))
		} else if u.Radius >= 2.5 {
			barW = 42
		}
		barH := int32(4)
		bx := int32(rect.X+rect.W*0.5) - barW/2
		by := int32(rect.Y) - barH - 5
		nextY := by

		// Primary bar (top): Health — wider (4px), green/yellow/orange over black.
		if drawHP {
			frac := float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
			col := rl.NewColor(80, 225, 95, 235)
			if frac < 0.35 {
				col = rl.NewColor(246, 118, 48, 235)
			} else if frac < 0.65 {
				col = rl.NewColor(245, 204, 58, 235)
			}
			rl.DrawRectangle(bx-1, by-1, barW+2, barH+2, rl.NewColor(6, 8, 12, 230))
			rl.DrawRectangle(bx, by, int32(float32(barW)*frac), barH, col)
			nextY = by + barH + 2
		}

		// Secondary bars (below health): Reload / Build / Factory progress — thinner (2px), white over black.
		drawSecondaryProgress := func(frac float64) {
			const secH int32 = 2
			rl.DrawRectangle(bx-1, nextY-1, barW+2, secH+2, rl.NewColor(6, 8, 12, 232))
			rl.DrawRectangle(bx, nextY, int32(float64(barW)*vec.Clamp(frac, 0, 1)), secH, rl.NewColor(244, 248, 255, 245))
			nextY += secH + 2
		}

		if showRecharge {
			drawSecondaryProgress(float64(rechargeBarFraction(u.ReloadRemaining, u.ReloadTotal)))
		}

		if u.UnderConstruction {
			drawSecondaryProgress(u.BuildProgress)
		} else if u.Sinking {
			frac := float32(vec.Clamp(1.0-u.SinkProgress, 0, 1))
			rl.DrawRectangle(bx-1, nextY-1, barW+2, 4, rl.NewColor(6, 8, 12, 225))
			rl.DrawRectangle(bx, nextY, int32(float32(barW)*frac), 2, rl.NewColor(70, 185, 255, 240))
			nextY += 4
		}

		if showBuildTimer {
			accent := ui.TeamAccent(u.Team)
			drawSecondaryProgress(u.BuildProgress)
			timerTxt := formatBuildCountdown(u.BuildTimeLeftSec)
			const timerFontSize int32 = 12
			sz := ui.MeasureTextBold(timerTxt, timerFontSize)
			tw := int32(math.Ceil(float64(sz.X)))
			th := int32(math.Ceil(float64(sz.Y)))
			pw := tw + 10
			if pw < 34 {
				pw = 34
			}
			ph := th + 2
			if ph < 16 {
				ph = 16
			}
			px := int32(rect.X+rect.W*0.5) - pw/2
			py := nextY + 1
			rl.DrawRectangle(px, py, pw, ph, rl.NewColor(10, 15, 22, 228))
			rl.DrawRectangleLines(px, py, pw, ph, accent)
			tx := float32(px) + (float32(pw)-sz.X)*0.5
			ty := float32(py) + (float32(ph)-sz.Y)*0.5
			ui.DrawTextBold(timerTxt, tx, ty, timerFontSize, rl.RayWhite)
		}

		if hasGroup {
			const grpFontSize int32 = 11
			sz := ui.MeasureTextBold(groupLbl, grpFontSize)
			tw := int32(math.Ceil(float64(sz.X)))
			th := int32(math.Ceil(float64(sz.Y)))
			gw := tw + 8
			if gw < 15 {
				gw = 15
			}
			gh := th + 2
			if gh < 15 {
				gh = 15
			}
			gx := int32(rect.X) - 2
			gy := int32(rect.Y+rect.H) - gh + 2
			accent := ui.TeamAccent(u.Team)
			rl.DrawRectangle(gx, gy, gw, gh, rl.NewColor(10, 15, 22, 232))
			rl.DrawRectangleLines(gx, gy, gw, gh, accent)
			tx := float32(gx) + (float32(gw)-sz.X)*0.5
			ty := float32(gy) + (float32(gh)-sz.Y)*0.5
			ui.DrawTextBold(groupLbl, tx, ty, grpFontSize, rl.RayWhite)
		}
	}
}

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
				parts = append(parts, fmt.Sprintf("MG %.0f / %.2fs", wDef.Damage, wDef.ReloadSec))
				if wDef.ArmoredMult > 0 && wDef.ArmoredMult < 0.5 {
					parts = append(parts, "anti-soft")
				}
			case wDef.Kind == "artillery":
				parts = append(parts, fmt.Sprintf("Howitzer %.0f / %.1fs", wDef.Damage, wDef.ReloadSec))
			case wDef.Salvo > 1:
				parts = append(parts, fmt.Sprintf("Twin %dx%.0f / %.1fs", wDef.Salvo, wDef.Damage, wDef.ReloadSec))
			default:
				parts = append(parts, fmt.Sprintf("Cannon %.0f / %.1fs", wDef.Damage, wDef.ReloadSec))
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
		info.Line2 = "Command HQ  •  Produces vehicles"
	} else if u.IsFactory {
		info.Line2 = "Sector Factory  •  Produces vehicles"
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
		case "gun_turret":
			return 5
		case "hq":
			return 6
		case "factory":
			return 7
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
