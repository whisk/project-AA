package client

import (
	"fmt"
	"math"
	"strconv"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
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
		if u.Radius >= 2.5 {
			barW = 42
		}
		barH := int32(4)
		bx := int32(rect.X+rect.W*0.5) - barW/2
		by := int32(rect.Y) - barH - 5
		nextY := by

		if drawHP {
			frac := float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
			col := rl.NewColor(80, 225, 95, 235)
			if frac < 0.35 {
				col = rl.NewColor(245, 72, 64, 235)
			} else if frac < 0.65 {
				col = rl.NewColor(245, 198, 60, 235)
			}
			rl.DrawRectangle(bx-1, by-1, barW+2, barH+2, rl.NewColor(10, 14, 18, 210))
			rl.DrawRectangle(bx, by, int32(float32(barW)*frac), barH, col)
			nextY = by + barH + 2
		}

		if showRecharge {
			const rechargeH int32 = 3
			frac := rechargeBarFraction(u.ReloadRemaining, u.ReloadTotal)
			rl.DrawRectangle(bx-1, nextY-1, barW+2, rechargeH+2, rl.NewColor(10, 14, 18, 220))
			rl.DrawRectangle(bx, nextY, int32(float32(barW)*frac), rechargeH, rl.NewColor(246, 186, 56, 240))
			nextY += rechargeH + 2
		}

		if u.UnderConstruction {
			frac := float32(vec.Clamp(u.BuildProgress, 0, 1))
			rl.DrawRectangle(bx-1, nextY-1, barW+2, 4, rl.NewColor(10, 14, 18, 220))
			rl.DrawRectangle(bx, nextY, int32(float32(barW)*frac), 2, rl.NewColor(84, 224, 248, 245))
			nextY += 4
		} else if u.Sinking {
			frac := float32(vec.Clamp(1.0-u.SinkProgress, 0, 1))
			rl.DrawRectangle(bx-1, nextY-1, barW+2, 4, rl.NewColor(10, 14, 18, 210))
			rl.DrawRectangle(bx, nextY, int32(float32(barW)*frac), 2, rl.NewColor(70, 185, 255, 240))
			nextY += 4
		}

		if showBuildTimer {
			accent := ui.TeamAccent(u.Team)
			if !drawHP {
				// Indestructible sector factories have no HP bar: anchor a slim build-progress bar
				// at the exact same bar height so the countdown pill sits neatly underneath it.
				pFrac := float32(vec.Clamp(u.BuildProgress, 0, 1))
				rl.DrawRectangle(bx-1, by-1, barW+2, barH+2, rl.NewColor(10, 14, 18, 215))
				rl.DrawRectangle(bx, by, int32(float32(barW)*pFrac), barH, accent)
				nextY = by + barH + 2
			}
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
