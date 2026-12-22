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
		if u.Collapsed {
			if u.HP > 0.5 {
				info.Line1 = fmt.Sprintf("Rebuilding %d%% (offline until 100%%)  •  %s", int(math.Round(vec.Clamp(u.HP/u.MaxHP, 0, 1)*100)), hpTxt)
			} else {
				info.Line1 = "COLLAPSED SHELL (offline)  •  Send Engineer to rebuild"
			}
		} else if u.UnderConstruction {
			info.Line1 = fmt.Sprintf("Constructing %d%%  •  %s", int(math.Round(vec.Clamp(u.BuildProgress, 0, 1)*100)), hpTxt)
		} else if u.IsFactory {
			if u.FacilityTotal > 1 && u.FacilityAlive == 0 {
				info.Line1 = fmt.Sprintf("%s  •  Complex OFFLINE (0/%d)", hpTxt, u.FacilityTotal)
			} else if len(u.BuildQueue) > 0 && u.BuildTimeLeftSec > 0 {
				if playerTeam < 0 || u.Team == playerTeam {
					itemName := u.BuildQueue[0]
					if idDef, ok := gd.Units.Units[itemName]; ok && idDef.Name != "" {
						itemName = idDef.Name
					}
					info.Line1 = fmt.Sprintf("%s  •  Building %s (%s)", hpTxt, itemName, formatBuildCountdown(u.BuildTimeLeftSec))
				} else {
					info.Line1 = fmt.Sprintf("%s  •  Producing (%s)", hpTxt, formatBuildCountdown(u.BuildTimeLeftSec))
				}
			} else if u.FacilityTotal > 1 {
				info.Line1 = fmt.Sprintf("%s  •  Complex %d/%d (%d%% speed)", hpTxt, u.FacilityAlive, u.FacilityTotal, int(math.Round(u.FacilityEfficiency*100)))
			} else {
				info.Line1 = hpTxt + "  •  Idle"
			}
		} else if u.FacilityTotal > 1 {
			info.Line1 = fmt.Sprintf("%s  •  Complex %d/%d online (%d%%)", hpTxt, u.FacilityAlive, u.FacilityTotal, int(math.Round(u.FacilityEfficiency*100)))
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
		info.Line2 = "Command HQ  •  Baseline energy + Engineer, Grunt, Buggy, Light tank"
	} else if hasDef && uDef.IsEngineer {
		info.Line2 = "Engineer  •  Right-click damaged units or collapsed facility shells to repair"
	} else if hasDef && uDef.PowerOutput > 0 {
		if u.FacilityTotal > 1 {
			info.Line2 = fmt.Sprintf("Power Plant Module (%d/%d online)  •  Supplies energy when intact", u.FacilityAlive, u.FacilityTotal)
		} else {
			info.Line2 = fmt.Sprintf("Power Supply  •  +%.1f energy/s when intact", uDef.PowerOutput)
		}
	} else if hasDef && uDef.RadarRadius > 0 {
		info.Line2 = fmt.Sprintf("Radar Station  •  %.0fu sensor sweep (penetrates terrain & forests)", uDef.RadarRadius)
	} else if hasDef && uDef.RepairBayRate > 0 {
		slots := uDef.RepairBaySlots
		if slots < 1 {
			slots = 1
		}
		info.Line2 = fmt.Sprintf("Repair Facility  •  %d free bays (%.0f HP/s each within %.0fu)", slots, uDef.RepairBayRate, uDef.RepairBayRadius)
	} else if u.IsFactory {
		if u.TypeKey == "robot_factory" {
			info.Line2 = "Robot Factory  •  Produces bipedal robots"
		} else {
			info.Line2 = "Vehicle Factory  •  Produces vehicles & Engineers"
		}
	}
	return info
}

// enrichFacilityUnitTooltip enriches a single-module unit tooltip with live map-defined FacilitySnapshot
// values (such as explicit map-defined PowerOutput or active Repair Bay slot count).
func enrichFacilityUnitTooltip(info unitTooltipInfo, u *sim.UnitSnapshot, view sim.View) unitTooltipInfo {
	if u == nil || view == nil || u.FacilityID <= 0 {
		return info
	}
	for _, f := range view.Facilities() {
		if f.ID != u.FacilityID {
			continue
		}
		if f.TotalModules == 1 && f.Name != "" {
			info.Title = f.Name
		}
		switch f.Kind {
		case "power_station":
			if f.TotalModules == 1 {
				if u.Collapsed {
					info.Line2 = fmt.Sprintf("%s  •  +%.1f energy/s once rebuilt to 100%%", f.Name, f.MaxPowerOutput)
				} else {
					info.Line2 = fmt.Sprintf("%s  •  +%.1f energy/s (map-defined output)", f.Name, f.PowerOutput)
				}
			} else {
				info.Line2 = fmt.Sprintf("Power Plant (%d/%d online)  •  +%.1f / %.1f energy/s total", f.AliveModules, f.TotalModules, f.PowerOutput, f.MaxPowerOutput)
			}
		case "radar":
			if !u.Collapsed && f.RadarRadius > 0 {
				info.Line2 = fmt.Sprintf("Radar Station  •  %.0fu sensor sweep (penetrates terrain & forests)", f.RadarRadius)
			}
		case "repair_facility":
			if !u.Collapsed && f.ActiveRepairBays > 0 {
				info.Line2 = fmt.Sprintf("Repair Facility  •  %d simultaneous free bays (135 HP/s each)", f.ActiveRepairBays)
			}
		}
		break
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
		case "engineer":
			return 0
		case "grunt_robot":
			return 1
		case "rocket_robot":
			return 2
		case "sniper_robot":
			return 3
		case "scout_buggy":
			return 4
		case "light_tank":
			return 5
		case "medium_tank":
			return 6
		case "heavy_tank":
			return 7
		case "artillery":
			return 8
		case "long_range_artillery":
			return 9
		case "missile_launcher":
			return 10
		case "gun_turret":
			return 11
		case "howitzer_turret":
			return 12
		case "hq":
			return 13
		case "factory", "robot_factory":
			return 14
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

func buildStanceFooterPills(world *sim.World, playerTeam int, stances selectionStanceSummary) []ui.FooterPillSpec {
	if world == nil || len(stances.vehicleIDs) == 0 {
		return nil
	}
	moveLbl, moveCol := moveStancePill(stances.moveStance, stances.moveMixed)
	fireLbl, fireCol := fireStancePill(stances.fireStance, stances.fireMixed)
	return []ui.FooterPillSpec{
		{
			Label:  moveLbl,
			Accent: moveCol,
			OnClick: func() {
				enqueueCycleMoveStance(world, playerTeam, stances)
			},
		},
		{
			Label:  fireLbl,
			Accent: fireCol,
			OnClick: func() {
				enqueueCycleFireStance(world, playerTeam, stances)
			},
		},
	}
}

func unitAutoCardSpec(ctx *ui.Context, info unitTooltipInfo, footerPills []ui.FooterPillSpec) ui.AutoCardSpec {
	accent := ui.TeamAccent(info.Team)
	barCol := ui.HealthColor(info.HPFrac, ctx.Style)
	return ui.AutoCardSpec{
		Title:       info.Title,
		Badge:       info.Badge,
		BadgeColor:  accent,
		IconTypeKey: info.TypeKey,
		Accent:      accent,
		BgColor:     ctx.Style.DockBg,
		ShowBar:     info.ShowHP,
		BarFrac:     info.HPFrac,
		BarColor:    barCol,
		Lines: []ui.AutoCardLine{
			{Text: info.Line1, Size: 12, Color: ctx.Style.TextPrimary},
			{Text: info.Line2, Size: 11, Color: ctx.Style.TextMuted},
		},
		FooterPills: footerPills,
		MinW:        190,
		MaxWFrac:    0.46,
	}
}

// facilityComplexTooltipInfo builds a unified inspector readout when every selected unit
// belongs to the same multi-building FacilityComplex (Power Station, Radar, Repair Facility,
// Vehicle Factory, or Robot Factory). Returns (info, true) if selected is a single complex.
func buildFacilityComplexTooltipInfo(
	selected []*sim.UnitSnapshot,
	view sim.View,
	gd *data.GameData,
	playerTeam int,
) (unitTooltipInfo, bool) {
	if len(selected) < 2 || gd == nil {
		return unitTooltipInfo{}, false
	}
	facID := selected[0].FacilityID
	if facID <= 0 {
		return unitTooltipInfo{}, false
	}
	for _, u := range selected[1:] {
		if u.FacilityID != facID {
			return unitTooltipInfo{}, false
		}
	}

	var facSnap *sim.FacilitySnapshot
	if view != nil {
		for _, f := range view.Facilities() {
			if f.ID == facID {
				cp := f
				facSnap = &cp
				break
			}
		}
	}

	primary := selected[0]
	for _, u := range selected {
		if !u.Collapsed && u.HP > 0 {
			primary = u
			break
		}
	}

	badge := "NEUTRAL"
	if primary.Team == 0 {
		badge = "BLUE"
	} else if primary.Team == 1 {
		badge = "RED"
	}

	title := "FACILITY COMPLEX"
	if facSnap != nil && facSnap.Name != "" {
		title = strings.ToUpper(facSnap.Name)
	} else if uDef, ok := gd.Units.Units[primary.TypeKey]; ok && uDef.Name != "" {
		title = strings.ToUpper(uDef.Name)
	}

	var sumHP, sumMaxHP float64
	aliveCnt := 0
	collapsedCnt := 0
	rebuildingCnt := 0
	modParts := make([]string, 0, len(selected))
	for _, u := range selected {
		sumMaxHP += u.MaxHP
		if !u.Collapsed {
			sumHP += u.HP
			if u.HP > 0 {
				aliveCnt++
			}
		} else {
			collapsedCnt++
			if u.HP > 0.5 {
				rebuildingCnt++
			}
		}
		shortName := u.TypeKey
		switch u.TypeKey {
		case "power_generator":
			shortName = "Turbine"
		case "power_cooling_tower":
			shortName = "Cooling"
		case "radar_array":
			shortName = "Dish"
		case "radar_control":
			shortName = "Bunker"
		case "repair_bay":
			shortName = "Bay"
		case "factory":
			shortName = "Hall"
		case "robot_factory":
			shortName = "Robo-Hall"
		}
		if u.Collapsed {
			if u.HP > 0.5 && u.MaxHP > 0 {
				modParts = append(modParts, fmt.Sprintf("%s REBUILD %d%%", shortName, int(math.Round(vec.Clamp(u.HP/u.MaxHP, 0, 1)*100))))
			} else {
				modParts = append(modParts, fmt.Sprintf("%s OFFLINE", shortName))
			}
		} else if u.MaxHP > 0 {
			modParts = append(modParts, fmt.Sprintf("%s %d%%", shortName, int(math.Round(vec.Clamp(u.HP/u.MaxHP, 0, 1)*100))))
		}
	}

	totalCnt := len(selected)
	if facSnap != nil && facSnap.TotalModules > 0 {
		totalCnt = facSnap.TotalModules
		aliveCnt = facSnap.AliveModules
	} else if primary.FacilityTotal > 0 {
		totalCnt = primary.FacilityTotal
		aliveCnt = primary.FacilityAlive
	}
	eff := primary.FacilityEfficiency
	if facSnap != nil {
		eff = facSnap.Efficiency
	}
	pct := int(math.Round(vec.Clamp(eff, 0, 1) * 100))

	var line1 string
	if aliveCnt == 0 {
		if rebuildingCnt > 0 {
			line1 = fmt.Sprintf("OFFLINE (0/%d)  •  Rebuilding (stays offline until 100%%)", totalCnt)
		} else {
			line1 = fmt.Sprintf("OFFLINE (0/%d)  •  Send Engineer to rebuild shells", totalCnt)
		}
	} else if facSnap != nil {
		switch facSnap.Kind {
		case "power_station":
			line1 = fmt.Sprintf("%d/%d online  •  +%.1f / %.1f energy/s", aliveCnt, totalCnt, facSnap.PowerOutput, facSnap.MaxPowerOutput)
		case "radar":
			line1 = fmt.Sprintf("%d/%d online  •  %.0fu sensor sweep (sees through forests)", aliveCnt, totalCnt, facSnap.RadarRadius)
		case "repair_facility":
			bayRate := 135.0
			bayRad := 15.0
			if uDef, ok := gd.Units.Units[primary.TypeKey]; ok && uDef.RepairBayRate > 0 {
				bayRate = uDef.RepairBayRate
				if uDef.RepairBayRadius > 0 {
					bayRad = uDef.RepairBayRadius
				}
			}
			line1 = fmt.Sprintf("%d/%d bays online  •  Free %.0f HP/s/bay (%.0fu range)", aliveCnt, totalCnt, bayRate, bayRad)
		default:
			if len(primary.BuildQueue) > 0 && primary.BuildTimeLeftSec > 0 {
				if playerTeam < 0 || primary.Team == playerTeam {
					itemName := primary.BuildQueue[0]
					if idDef, ok := gd.Units.Units[itemName]; ok && idDef.Name != "" {
						itemName = idDef.Name
					}
					line1 = fmt.Sprintf("%d/%d halls (%d%% spd)  •  Building %s (%s)", aliveCnt, totalCnt, pct, itemName, formatBuildCountdown(primary.BuildTimeLeftSec))
				} else {
					line1 = fmt.Sprintf("%d/%d halls (%d%% spd)  •  Producing (%s)", aliveCnt, totalCnt, pct, formatBuildCountdown(primary.BuildTimeLeftSec))
				}
			} else {
				line1 = fmt.Sprintf("%d/%d halls online (%d%% build speed)  •  Idle", aliveCnt, totalCnt, pct)
			}
		}
	} else {
		line1 = fmt.Sprintf("%d/%d modules online (%d%% output)", aliveCnt, totalCnt, pct)
	}

	line2 := "Modules: " + strings.Join(modParts, "  ·  ")
	if collapsedCnt > 0 && aliveCnt > 0 {
		line2 += "  •  Engineer rebuilds collapsed shells"
	}

	hpFrac := float32(0)
	if sumMaxHP > 0 {
		hpFrac = float32(vec.Clamp(sumHP/sumMaxHP, 0, 1))
	}
	return unitTooltipInfo{
		Title:   title,
		Badge:   badge,
		Line1:   line1,
		Line2:   line2,
		TypeKey: primary.TypeKey,
		Team:    primary.Team,
		ShowHP:  sumMaxHP > 0,
		HPFrac:  hpFrac,
	}, true
}

func multiAutoCardSpec(ctx *ui.Context, title, summary string, team int, footerPills []ui.FooterPillSpec) ui.AutoCardSpec {
	accent := ui.TeamAccent(team)
	return ui.AutoCardSpec{
		Title:   title,
		Accent:  accent,
		BgColor: ctx.Style.DockBg,
		Lines: []ui.AutoCardLine{
			{Text: summary, Size: 12, Color: ctx.Style.TextPrimary},
		},
		FooterPills: footerPills,
		MinW:        180,
		MaxWFrac:    0.46,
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
	footerPills := buildStanceFooterPills(world, playerTeam, stances)
	showStances := len(footerPills) > 0

	var activeSpec ui.AutoCardSpec
	var activeDockRect ui.Rect
	hasSelectionDock := false
	if len(selected) == 1 {
		uInfo := enrichFacilityUnitTooltip(buildUnitTooltipInfo(selected[0], gd, playerTeam), selected[0], view)
		activeSpec = unitAutoCardSpec(ctx, uInfo, footerPills)
		w, h := ctx.MeasureAutoCard(activeSpec)
		activeDockRect = ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
		hasSelectionDock = true
	} else if len(selected) > 1 {
		if cInfo, ok := buildFacilityComplexTooltipInfo(selected, view, gd, playerTeam); ok {
			activeSpec = unitAutoCardSpec(ctx, cInfo, footerPills)
		} else {
			title, summary := buildSelectionSummaryLines(selected, gd)
			activeSpec = multiAutoCardSpec(ctx, title, summary, selected[0].Team, footerPills)
		}
		w, h := ctx.MeasureAutoCard(activeSpec)
		activeDockRect = ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
		hasSelectionDock = true
	}

	pointerOnInteractiveDock := showStances && hasSelectionDock && activeDockRect.Contains(ctx.MouseX, ctx.MouseY)

	// 1. Hover priority: show hovered unit/building cleanly in the bottom-left dock (no stance pills)
	if !ctx.ConsumedMouse && !pointerOnInteractiveDock && (sel == nil || !sel.boxDragging) && cam != nil {
		rlCam := cam.RaylibCamera()
		if hovered := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, ctx.MouseX, ctx.MouseY); hovered != nil {
			hInfo := enrichFacilityUnitTooltip(buildUnitTooltipInfo(hovered, gd, playerTeam), hovered, view)
			spec := unitAutoCardSpec(ctx, hInfo, nil)
			w, h := ctx.MeasureAutoCard(spec)
			r := ctx.DockRect(ui.AnchorBottomLeft, w, h, 12, 12, topOffset)
			ctx.DrawAutoCard(r, spec)
			return
		}
	}

	// 2. Fallback: show active selection in the same bottom-left dock
	if hasSelectionDock {
		ctx.DrawAutoCard(activeDockRect, activeSpec)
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
			foundLiveFac := false
			for _, fac := range view.Facilities() {
				if fac.SectorID != s.ID {
					continue
				}
				foundLiveFac = true
				switch fac.Kind {
				case "power_station":
					if fac.AliveModules == 0 {
						parts = append(parts, "Power OFFLINE")
					} else if fac.TotalModules > 1 {
						parts = append(parts, fmt.Sprintf("Power Plant %d/%d (+%.1f/s)", fac.AliveModules, fac.TotalModules, fac.PowerOutput))
					} else {
						parts = append(parts, fmt.Sprintf("Power (+%.1f/s)", fac.PowerOutput))
					}
				case "radar":
					if fac.AliveModules == 0 {
						parts = append(parts, "Radar OFFLINE")
					} else {
						parts = append(parts, fmt.Sprintf("Radar (%.0fu)", fac.RadarRadius))
					}
				case "repair_facility":
					if fac.AliveModules == 0 {
						parts = append(parts, "Repair OFFLINE")
					} else {
						parts = append(parts, fmt.Sprintf("Repair (%d bays)", fac.ActiveRepairBays))
					}
				case "robot_factory":
					if fac.AliveModules == 0 {
						parts = append(parts, "Robot Fac OFFLINE")
					} else {
						parts = append(parts, "Robot Fac")
					}
				default:
					if fac.AliveModules == 0 {
						parts = append(parts, "Vehicle Fac OFFLINE")
					} else {
						parts = append(parts, "Vehicle Fac")
					}
				}
			}
			if !foundLiveFac {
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
