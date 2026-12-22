package sim

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/econ"
	"github.com/whisk/project-aa/vec"
)

// FacilityComplex groups 1..N closely situated destructible/repairable sub-buildings
// (Factory halls, Power Station generators/towers, Radar arrays/bunkers, or Repair Bays)
// into a single unified sector facility whose output scales proportionally with surviving modules.
type FacilityComplex struct {
	ID             int
	Kind           string // mapfmt.FacilityVehicleFactory, FacilityRobotFactory, FacilityPowerStation, FacilityRadar, FacilityRepair
	SectorID       int
	Team           int      // -1 neutral, 0 player 0 (Blue), 1 player 1 (Red)
	MapPowerOutput float64  // explicit map-defined energy/s (overrides units.json fallback when > 0)
	Standalone     bool     // true for dedicated standalone Power Plants or standalone Radar Stations
	ModuleIDs      []uint32 // deterministic ascending UnitIDs of sibling modules
	Weights        []float64
	CanSpawn       []bool // parallel to ModuleIDs (true for factory exit bays)
	NextSpawnIdx   int    // deterministic round-robin spawn bay cursor

	// Shared Factory production state (used when Kind is vehicle_factory or robot_factory)
	BuildQueue    []string
	BuildSpent    float64
	BuildDrawRate float64
	RepeatQueue   bool
	RallyPos      vec.Vec2
	HasRally      bool

	// Throttled radar early-warning alert tick (observational, excluded from StateHash)
	lastRadarAlertTick int64
}

// IsFactory reports whether this complex produces mobile units.
func (fc *FacilityComplex) IsFactory() bool {
	return fc != nil && (fc.Kind == mapfmt.FacilityVehicleFactory || fc.Kind == mapfmt.FacilityRobotFactory)
}

// PrimaryTypeKey returns the representative structure type key for buildable-unit lookups.
func (fc *FacilityComplex) PrimaryTypeKey(w *World) string {
	if fc == nil {
		return ""
	}
	for _, mid := range fc.ModuleIDs {
		if u := w.units[mid]; u != nil {
			return u.TypeKey
		}
	}
	switch fc.Kind {
	case mapfmt.FacilityRobotFactory:
		return "robot_factory"
	case mapfmt.FacilityVehicleFactory:
		return "factory"
	case mapfmt.FacilityPowerStation:
		return "power_generator"
	case mapfmt.FacilityRadar:
		return "radar_array"
	case mapfmt.FacilityRepair:
		return "repair_bay"
	}
	return ""
}

// ModuleCounts returns (aliveOnlineModules, totalModules, efficiencyRatio 0..1).
// A collapsed module stays strictly offline until rebuilt to 100% HP.
func (fc *FacilityComplex) ModuleCounts(w *World) (alive, total int, eff float64) {
	if fc == nil || len(fc.ModuleIDs) == 0 {
		return 0, 0, 0
	}
	totalW := 0.0
	aliveW := 0.0
	for i, mid := range fc.ModuleIDs {
		u := w.units[mid]
		if u == nil {
			continue
		}
		total++
		wt := 1.0
		if i < len(fc.Weights) && fc.Weights[i] > 0 {
			wt = fc.Weights[i]
		}
		totalW += wt
		if !u.Collapsed && u.HP > 0 {
			alive++
			aliveW += wt
		}
	}
	if totalW > 0 {
		eff = aliveW / totalW
	}
	return alive, total, eff
}

// Center returns the geometric center of all sibling modules in this complex.
func (fc *FacilityComplex) Center(w *World) vec.Vec2 {
	if fc == nil || len(fc.ModuleIDs) == 0 {
		return vec.Vec2{}
	}
	var sum vec.Vec2
	n := 0
	for _, mid := range fc.ModuleIDs {
		if u := w.units[mid]; u != nil {
			sum = sum.Add(u.Pos)
			n++
		}
	}
	if n == 0 {
		return vec.Vec2{}
	}
	return sum.Scale(1.0 / float64(n))
}

// PowerOutput returns total live energy/s contributed by all intact modules in this facility.
// If the map explicitly specified FacilitySpec.PowerOutput > 0, that value is scaled by live
// module efficiency; otherwise it falls back to summing units.json PowerOutput across intact modules.
func (fc *FacilityComplex) PowerOutput(w *World) float64 {
	if fc == nil || fc.Kind != mapfmt.FacilityPowerStation {
		return 0
	}
	if fc.MapPowerOutput > 0 {
		_, _, eff := fc.ModuleCounts(w)
		return fc.MapPowerOutput * eff
	}
	out := 0.0
	for _, mid := range fc.ModuleIDs {
		u := w.units[mid]
		if u == nil || u.Collapsed || u.HP <= 0 {
			continue
		}
		out += w.gd.Units.Units[u.TypeKey].PowerOutput
	}
	return out
}

// MaxPowerOutput returns full 100%-intact energy/s capacity for this Power Plant / Power Supply.
func (fc *FacilityComplex) MaxPowerOutput(w *World) float64 {
	if fc == nil || fc.Kind != mapfmt.FacilityPowerStation {
		return 0
	}
	if fc.MapPowerOutput > 0 {
		return fc.MapPowerOutput
	}
	out := 0.0
	for _, mid := range fc.ModuleIDs {
		if u := w.units[mid]; u != nil {
			out += w.gd.Units.Units[u.TypeKey].PowerOutput
		}
	}
	return out
}

// RadarRadius returns live sensor sweep radius contributed by all intact modules in this Radar complex.
func (fc *FacilityComplex) RadarRadius(w *World) float64 {
	if fc == nil || fc.Kind != mapfmt.FacilityRadar {
		return 0
	}
	r := 0.0
	for _, mid := range fc.ModuleIDs {
		u := w.units[mid]
		if u == nil || u.Collapsed || u.HP <= 0 {
			continue
		}
		r += w.gd.Units.Units[u.TypeKey].RadarRadius
	}
	return r
}

// MaxRadarRadius returns full 100%-intact radar sweep radius for this Radar complex.
func (fc *FacilityComplex) MaxRadarRadius(w *World) float64 {
	if fc == nil || fc.Kind != mapfmt.FacilityRadar {
		return 0
	}
	r := 0.0
	for _, mid := range fc.ModuleIDs {
		if u := w.units[mid]; u != nil {
			r += w.gd.Units.Units[u.TypeKey].RadarRadius
		}
	}
	return r
}

// NextSpawnBay picks the next intact spawn-capable bay in deterministic round-robin order,
// automatically failing over to surviving sibling halls when a bay is destroyed.
func (fc *FacilityComplex) NextSpawnBay(w *World) *Unit {
	if fc == nil || len(fc.ModuleIDs) == 0 {
		return nil
	}
	n := len(fc.ModuleIDs)
	start := fc.NextSpawnIdx % n
	if start < 0 {
		start = 0
	}
	// First pass: prefer intact bays marked CanSpawn.
	for off := 0; off < n; off++ {
		idx := (start + off) % n
		if idx < len(fc.CanSpawn) && !fc.CanSpawn[idx] {
			continue
		}
		if u := w.units[fc.ModuleIDs[idx]]; u != nil && !u.Collapsed && u.HP > 0 {
			fc.NextSpawnIdx = (idx + 1) % n
			return u
		}
	}
	// Fallback: any intact sibling module in the complex.
	for off := 0; off < n; off++ {
		idx := (start + off) % n
		if u := w.units[fc.ModuleIDs[idx]]; u != nil && !u.Collapsed && u.HP > 0 {
			fc.NextSpawnIdx = (idx + 1) % n
			return u
		}
	}
	return nil
}

// SpawnFacilityComplex spawns a multi-building FacilitySpec into the live World and returns
// its FacilityID. Exposed so map loading, sandboxes, and unit tests share the exact same path.
func (w *World) SpawnFacilityComplex(spec mapfmt.FacilitySpec, destructible bool) int {
	if len(spec.Modules) == 0 {
		return 0
	}
	fid := spec.ID
	if fid <= 0 {
		fid = w.nextFacilityID
	}
	if fid >= w.nextFacilityID {
		w.nextFacilityID = fid + 1
	}
	owner := w.SectorOwner(spec.SectorID)
	fc := &FacilityComplex{
		ID:                 fid,
		Kind:               spec.Kind,
		SectorID:           spec.SectorID,
		Team:               owner,
		MapPowerOutput:     spec.PowerOutput,
		Standalone:         spec.Standalone,
		lastRadarAlertTick: -9999,
	}

	for _, mod := range spec.Modules {
		uDef, ok := w.gd.Units.Units[mod.TypeKey]
		if !ok {
			continue
		}
		uid := w.spawnStaticStructure(mod.TypeKey, uDef, owner, mod.Pos, spec.SectorID, !destructible)
		if u := w.units[uid]; u != nil {
			u.FacilityID = fid
			u.FacilityKind = spec.Kind
			wt := mod.Weight
			if wt <= 0 {
				wt = 1.0
			}
			canSpawn := mod.CanSpawnUnits || (fc.IsFactory() && uDef.IsFactory)
			fc.ModuleIDs = append(fc.ModuleIDs, uid)
			fc.Weights = append(fc.Weights, wt)
			fc.CanSpawn = append(fc.CanSpawn, canSpawn)
		}
	}
	if len(fc.ModuleIDs) == 0 {
		return 0
	}
	if fc.IsFactory() {
		fc.HasRally = true
		fc.RallyPos = w.defaultRallyPos(fc.Center(w), 8.0)
	}
	if fc.Kind == mapfmt.FacilityPowerStation {
		w.hasPowerStations = true
	}
	w.facilities = append(w.facilities, fc)
	sort.Slice(w.facilities, func(i, j int) bool { return w.facilities[i].ID < w.facilities[j].ID })
	if w.facilityByID == nil {
		w.facilityByID = make(map[int]*FacilityComplex, 16)
	}
	w.facilityByID[fc.ID] = fc
	return fid
}

// FacilityDisplayName returns a human-readable title for a facility kind.
func FacilityDisplayName(kind string) string {
	switch kind {
	case mapfmt.FacilityVehicleFactory:
		return "Vehicle Factory"
	case mapfmt.FacilityRobotFactory:
		return "Robot Factory"
	case mapfmt.FacilityPowerStation:
		return "Power Plant"
	case mapfmt.FacilityRadar:
		return "Radar Station"
	case mapfmt.FacilityRepair:
		return "Repair Facility"
	default:
		return "Facility"
	}
}

// Facilities returns deterministic read-only snapshots of all multi-building facility complexes.
func (w *World) Facilities() []FacilitySnapshot {
	if len(w.facilities) == 0 {
		return nil
	}
	out := make([]FacilitySnapshot, 0, len(w.facilities))
	for _, fc := range w.facilities {
		alive, total, eff := fc.ModuleCounts(w)
		var bq []string
		if len(fc.BuildQueue) > 0 {
			bq = append([]string(nil), fc.BuildQueue...)
		}
		buildProg := 0.0
		buildTimeLeft := 0.0
		if len(fc.BuildQueue) > 0 {
			if itemDef, ok := w.gd.Units.Units[fc.BuildQueue[0]]; ok && itemDef.Cost > 0 {
				buildProg = vec.Clamp(fc.BuildSpent/itemDef.Cost, 0, 1)
				remCost := math.Max(0, itemDef.Cost-fc.BuildSpent)
				rate := fc.BuildDrawRate
				if rate <= 0.05 && eff > 0 {
					rate = (itemDef.Cost / math.Max(0.5, itemDef.BuildSec)) * eff
				}
				if rate > 0.05 {
					buildTimeLeft = math.Min(999.0, remCost/rate)
				}
			}
		}
		activeBays := 0
		if fc.Kind == mapfmt.FacilityRepair {
			for _, mid := range fc.ModuleIDs {
				if u := w.units[mid]; u != nil && !u.Collapsed && u.HP > 0 {
					slots := w.gd.Units.Units[u.TypeKey].RepairBaySlots
					if slots < 1 {
						slots = 1
					}
					activeBays += slots
				}
			}
		}
		facName := FacilityDisplayName(fc.Kind)
		if fc.Kind == mapfmt.FacilityPowerStation && total == 1 && !fc.Standalone {
			facName = "Power Supply"
		}
		out = append(out, FacilitySnapshot{
			ID:               fc.ID,
			Kind:             fc.Kind,
			Name:             facName,
			SectorID:         fc.SectorID,
			Team:             fc.Team,
			Center:           fc.Center(w),
			ModuleIDs:        append([]uint32(nil), fc.ModuleIDs...),
			AliveModules:     alive,
			TotalModules:     total,
			Efficiency:       eff,
			PowerOutput:      fc.PowerOutput(w),
			MaxPowerOutput:   fc.MaxPowerOutput(w),
			RadarRadius:      fc.RadarRadius(w),
			MaxRadarRadius:   fc.MaxRadarRadius(w),
			ActiveRepairBays: activeBays,
			BuildQueue:       bq,
			BuildProgress:    buildProg,
			BuildTimeLeftSec: buildTimeLeft,
			BuildDrawRate:    fc.BuildDrawRate,
			RepeatQueue:      fc.RepeatQueue,
			RallyPos:         fc.RallyPos,
			HasRally:         fc.HasRally,
		})
	}
	return out
}

// RadarZones returns active sensor sweep circles for all intact owned Radar complexes.
func (w *World) RadarZones() []RadarZoneSnapshot {
	if len(w.radarZones) == 0 {
		return nil
	}
	return append([]RadarZoneSnapshot(nil), w.radarZones...)
}

// RepairLinks returns active visual repair/welding beams from Repair Bays and Engineers this tick.
func (w *World) RepairLinks() []RepairLinkSnapshot {
	if len(w.repairLinks) == 0 {
		return nil
	}
	return append([]RepairLinkSnapshot(nil), w.repairLinks...)
}

// collapseFacilityModule converts a 0-HP facility sub-building into a persistent repairable rubble shell.
// It stays strictly offline (Collapsed=true, PartWreckHull) until an Engineer repairs it to 100% HP.
func (w *World) collapseFacilityModule(u *Unit) {
	if u == nil || u.Collapsed {
		return
	}
	u.Collapsed = true
	u.HP = 0
	u.PartKind = PartWreckHull
	u.doorOpen = 0
	u.doorHoldTimer = 0
	u.buildStallTimer = 0

	w.blasts = append(w.blasts, BlastEvent{
		Tick:   w.tick,
		Pos:    u.Pos,
		Z:      u.Z + 1.2,
		Radius: math.Max(4.5, u.Radius*1.35),
	})
	if u.Team == 0 || u.Team == 1 {
		fc := w.facilityByID[u.FacilityID]
		alive, total, _ := fc.ModuleCounts(w)
		label := w.unitDisplayName(u.TypeKey)
		if fc != nil {
			label = fmt.Sprintf("%s (%d/%d online)", FacilityDisplayName(fc.Kind), alive, total)
		}
		w.emitAlert(SeverityWarn, "facility_damaged", u.Team, u.ID, u.Pos,
			fmt.Sprintf("Module destroyed: %s", label))
		w.emitEvent(SeverityInfo, "facility_module_collapsed", u.Team, u.ID, u.Pos,
			fmt.Sprintf("%s collapsed (%d/%d remaining)", u.TypeKey, alive, total))
	}
}

// playerPowerIncome returns player's live energy/s income.
// On maps with Power Stations: ONLY HQ baseline + owned intact Power Station modules produce energy.
// On legacy maps with zero Power Stations: falls back cleanly to sectorIncome.
func (w *World) playerPowerIncome(player int) float64 {
	if player < 0 || player > 1 {
		return 0
	}
	if !w.hasPowerStations {
		_, _, homeInc, secInc := effectiveEconomyValues(w.gd, w.ter)
		if w.capture != nil {
			inc, _, _ := w.capture.SectorIncome(player, homeInc, secInc)
			return inc
		}
		return 0
	}
	inc := 0.0
	if w.HQAlive(player) {
		inc += w.gd.Economy.EffectiveHQBaseEnergy()
	}
	for _, fc := range w.facilities {
		if fc.Kind == mapfmt.FacilityPowerStation && fc.Team == player {
			inc += fc.PowerOutput(w)
		}
	}
	return inc
}

// rebuildRadarZones refreshes active Radar sweep zones for all owned intact Radar complexes
// and emits throttled early-warning radar_contact alerts when enemies enter sweep range.
func (w *World) rebuildRadarZones() {
	w.radarZones = w.radarZones[:0]
	for _, fc := range w.facilities {
		if fc.Kind != mapfmt.FacilityRadar || (fc.Team != 0 && fc.Team != 1) {
			continue
		}
		rad := fc.RadarRadius(w)
		if rad <= 1.0 {
			continue
		}
		center := fc.Center(w)
		w.radarZones = append(w.radarZones, RadarZoneSnapshot{
			FacilityID: fc.ID,
			Team:       fc.Team,
			Center:     center,
			Radius:     rad,
		})

		// Throttled radar early-warning alert (every 12s = 360 ticks) when an enemy enters radar range.
		if w.tick-fc.lastRadarAlertTick >= 360 {
			enemyTeam := 1 - fc.Team
			radSq := rad * rad
			for _, foe := range w.aliveTeam[enemyTeam] {
				if foe == nil || !foe.Kind.IsVehicle() || foe.HP <= 0 {
					continue
				}
				if foe.Pos.DistSq(center) <= radSq {
					fc.lastRadarAlertTick = w.tick
					w.emitAlert(SeverityInfo, "radar_contact", fc.Team, foe.ID, foe.Pos,
						"Radar detected enemy forces")
					break
				}
			}
		}
	}
}

// isInsideFriendlyRadar reports whether pos falls inside any active Radar sweep ring owned by team.
func (w *World) isInsideFriendlyRadar(team int, pos vec.Vec2) bool {
	for _, rz := range w.radarZones {
		if rz.Team == team && rz.Center.DistSq(pos) <= rz.Radius*rz.Radius {
			return true
		}
	}
	return false
}

// stepRepairFacilities executes free, fast bay-based repairs for every owned intact Repair Bay
// (1 friendly vehicle or robot per intact bay at ~135 HP/s).
func (w *World) stepRepairFacilities(dt float64) {
	w.repairLinks = w.repairLinks[:0]
	if len(w.facilities) == 0 {
		return
	}
	var claimed []uint32
	isClaimed := func(uid uint32) bool {
		for _, c := range claimed {
			if c == uid {
				return true
			}
		}
		return false
	}

	for _, fc := range w.facilities {
		if fc.Kind != mapfmt.FacilityRepair || (fc.Team != 0 && fc.Team != 1) {
			continue
		}
		for _, mid := range fc.ModuleIDs {
			bay := w.units[mid]
			if bay == nil || bay.Collapsed || bay.HP <= 0 {
				continue
			}
			bDef := w.gd.Units.Units[bay.TypeKey]
			rate := bDef.RepairBayRate
			if rate <= 0 {
				rate = 135.0
			}
			rad := bDef.RepairBayRadius
			if rad <= 0 {
				rad = 18.0
			}
			slots := bDef.RepairBaySlots
			if slots < 1 {
				slots = 1
			}
			radSq := rad * rad

			for slot := 0; slot < slots; slot++ {
				// Pick the most damaged unclaimed friendly mobile unit inside this bay's yard radius.
				var best *Unit
				bestFrac := 1.0
				for _, ally := range w.aliveTeam[fc.Team] {
					if ally == nil || !ally.Kind.IsVehicle() || ally.Sinking || ally.HP <= 0 || ally.HP >= ally.MaxHP-1e-4 {
						continue
					}
					if isClaimed(ally.ID) {
						continue
					}
					if ally.Pos.DistSq(bay.Pos) > radSq {
						continue
					}
					frac := ally.HP / math.Max(1.0, ally.MaxHP)
					if best == nil || frac < bestFrac-1e-6 || (math.Abs(frac-bestFrac) <= 1e-6 && ally.ID < best.ID) {
						best = ally
						bestFrac = frac
					}
				}
				if best == nil {
					break
				}
				claimed = append(claimed, best.ID)
				best.HP = math.Min(best.MaxHP, best.HP+rate*dt)
				w.repairLinks = append(w.repairLinks, RepairLinkSnapshot{
					SourceID:  bay.ID,
					TargetID:  best.ID,
					SourcePos: bay.Pos,
					TargetPos: best.Pos,
					Team:      fc.Team,
					FreeBay:   true,
				})
			}
		}
	}
}

// isValidEngineerRepairTarget reports whether eng can repair/rebuild tgt right now.
func (w *World) isValidEngineerRepairTarget(eng, tgt *Unit) bool {
	if eng == nil || tgt == nil || eng.ID == tgt.ID {
		return false
	}
	if tgt.Team != eng.Team || tgt.Indestructible || tgt.UnderConstruction {
		return false
	}
	if tgt.Kind == EntityVehicle {
		return !tgt.Sinking && tgt.HP > 0 && tgt.HP < tgt.MaxHP-1e-4
	}
	if tgt.Kind == EntityStructure {
		return tgt.Collapsed || (tgt.HP > 0 && tgt.HP < tgt.MaxHP-1e-4)
	}
	return false
}

// engineerRepairRange returns the center-to-center reach within which eng can weld/rebuild tgt.
func engineerRepairRange(eng, tgt *Unit) float64 {
	return eng.Radius + tgt.Radius + 5.0
}

// findIdleEngineerRepairTarget scans within idleLeash for the highest-priority friendly target
// needing repair: collapsed facility shells -> damaged facility modules -> damaged friendly units.
func (w *World) findIdleEngineerRepairTarget(eng *Unit, anchor vec.Vec2, leash float64) *Unit {
	if eng == nil || leash <= 0 || (eng.Team != 0 && eng.Team != 1) {
		return nil
	}
	leashSq := leash * leash
	var best *Unit
	bestPrio := 999
	bestDistSq := math.Inf(1)

	for _, id := range w.order {
		tgt := w.units[id]
		if !w.isValidEngineerRepairTarget(eng, tgt) {
			continue
		}
		dSq := anchor.DistSq(tgt.Pos)
		if dSq > leashSq {
			continue
		}
		prio := 2 // damaged mobile unit
		if tgt.Kind == EntityStructure {
			if tgt.Collapsed {
				prio = 0 // highest priority: restore collapsed facility modules!
			} else {
				prio = 1 // damaged structure/facility
			}
		}
		if prio < bestPrio || (prio == bestPrio && dSq < bestDistSq) {
			best = tgt
			bestPrio = prio
			bestDistSq = dSq
		}
	}
	return best
}

// stepEngineerRepairOrder drives an Engineer with OrderRepair into weld reach and activates
// its per-tick repair target for flow-economy processing.
func (w *World) stepEngineerRepairOrder(u *Unit) {
	tgt := w.units[u.order.TargetUnitID]
	if !w.isValidEngineerRepairTarget(u, tgt) {
		u.repairTargetID = 0
		w.advanceOrClearOrder(u)
		return
	}
	u.order.Target = tgt.Pos
	reach := engineerRepairRange(u, tgt)
	if u.Pos.Dist(tgt.Pos) <= reach {
		w.phys.ClearDrive(u.BodyID)
		u.waypoints = u.waypoints[:0]
		u.behavior = BehaviorRepairing
		u.repairTargetID = tgt.ID
		return
	}
	u.repairTargetID = 0
	u.behavior = BehaviorTransit
	u.driveToTarget(w, tgt.Pos, reach*0.82)
}

// driveToTarget is a thin helper delegating Engineer approach movement to the unified locomotion controller.
func (u *Unit) driveToTarget(w *World, goal vec.Vec2, stopRadius float64) {
	w.driveToGoal(u, goal, driveOptions{allowDirectShort: true, stopRadius: stopRadius})
}

// collectEngineerRepairConsumers appends deterministic flow consumers for every actively repairing Engineer.
func (w *World) collectEngineerRepairConsumers(consumers []econ.Consumer) ([]econ.Consumer, map[uint32]float64) {
	costPerHPByEng := make(map[uint32]float64)
	unitRate := w.gd.Economy.RepairHPPerSec
	if unitRate <= 0 {
		unitRate = 25.0
	}
	costFrac := w.gd.Economy.RepairCostFraction
	if costFrac <= 0 {
		costFrac = 0.4
	}
	structRate := w.gd.Economy.EffectiveFacilityRebuildHPPerSec()
	structRebuildCost := w.gd.Economy.EffectiveFacilityRebuildCost()

	for _, id := range w.order {
		eng := w.units[id]
		if eng.Kind != EntityVehicle || eng.repairTargetID == 0 || (eng.Team != 0 && eng.Team != 1) {
			continue
		}
		tgt := w.units[eng.repairTargetID]
		if !w.isValidEngineerRepairTarget(eng, tgt) || eng.Pos.Dist(tgt.Pos) > engineerRepairRange(eng, tgt)+1.5 {
			eng.repairTargetID = 0
			continue
		}
		missingHP := math.Max(0, tgt.MaxHP-tgt.HP)
		if missingHP <= 1e-4 {
			eng.repairTargetID = 0
			continue
		}
		var hpPerSec, costPerHP float64
		if tgt.Kind == EntityStructure {
			hpPerSec = structRate
			tDef := w.gd.Units.Units[tgt.TypeKey]
			baseCost := structRebuildCost
			if tDef.Cost > 0 {
				baseCost = tDef.Cost * costFrac
			}
			costPerHP = baseCost / math.Max(1.0, tgt.MaxHP)
		} else {
			hpPerSec = unitRate
			tDef := w.gd.Units.Units[tgt.TypeKey]
			baseCost := math.Max(40.0, tDef.Cost) * costFrac
			costPerHP = baseCost / math.Max(1.0, tgt.MaxHP)
		}
		if costPerHP < 1e-4 {
			costPerHP = 0.05
		}
		costPerHPByEng[eng.ID] = costPerHP
		consumers = append(consumers, econ.Consumer{
			ID:         engineerConsumerBaseID + uint64(eng.ID),
			Player:     eng.Team,
			DrawPerSec: hpPerSec * costPerHP,
			MaxSpend:   missingHP * costPerHP,
		})
	}
	return consumers, costPerHPByEng
}

const (
	facilityConsumerBaseID uint64 = 1 << 40
	engineerConsumerBaseID uint64 = 2 << 40
)

// applyEngineerRepairGrants applies proportional flow grants to Engineer repair/rebuild targets.
// Collapsed facility modules stay strictly offline until repaired to 100% HP!
func (w *World) applyEngineerRepairGrants(grants map[uint64]float64, costPerHPByEng map[uint32]float64) {
	for _, id := range w.order {
		eng := w.units[id]
		if eng.repairTargetID == 0 {
			continue
		}
		costPerHP, ok := costPerHPByEng[eng.ID]
		if !ok || costPerHP <= 0 {
			continue
		}
		grant := grants[engineerConsumerBaseID+uint64(eng.ID)]
		if grant <= 0 {
			continue
		}
		tgt := w.units[eng.repairTargetID]
		if tgt == nil {
			eng.repairTargetID = 0
			continue
		}
		healed := grant / costPerHP
		tgt.HP = math.Min(tgt.MaxHP, tgt.HP+healed)
		w.repairLinks = append(w.repairLinks, RepairLinkSnapshot{
			SourceID:  eng.ID,
			TargetID:  tgt.ID,
			SourcePos: eng.Pos,
			TargetPos: tgt.Pos,
			Team:      eng.Team,
			FreeBay:   false,
		})
		// Offline until 100% HP: restore collapsed facility module once fully rebuilt!
		if tgt.Collapsed && tgt.HP >= tgt.MaxHP-1e-4 {
			tgt.HP = tgt.MaxHP
			tgt.Collapsed = false
			tgt.PartKind = PartAssembled
			if tgt.Team == 0 || tgt.Team == 1 {
				fc := w.facilityByID[tgt.FacilityID]
				label := w.unitDisplayName(tgt.TypeKey)
				if fc != nil {
					alive, total, _ := fc.ModuleCounts(w)
					label = fmt.Sprintf("%s (%d/%d online)", FacilityDisplayName(fc.Kind), alive, total)
				}
				w.emitAlert(SeverityInfo, "facility_rebuilt", tgt.Team, tgt.ID, tgt.Pos,
					fmt.Sprintf("Rebuilt %s", label))
				w.emitEvent(SeverityInfo, "facility_module_rebuilt", tgt.Team, tgt.ID, tgt.Pos,
					fmt.Sprintf("%s rebuilt to 100%%", tgt.TypeKey))
			}
		}
		if !tgt.Collapsed && tgt.HP >= tgt.MaxHP-1e-4 {
			tgt.HP = tgt.MaxHP
			eng.repairTargetID = 0
		}
	}
}

// collectFacilityFactoryConsumers adds flow consumers for all active multi-building Factory complexes,
// scaling their draw rate proportionally to complex Efficiency (surviving modules / total modules).
func (w *World) collectFacilityFactoryConsumers(consumers []econ.Consumer, dt float64) []econ.Consumer {
	for _, fc := range w.facilities {
		fc.BuildDrawRate = 0
		if !fc.IsFactory() {
			continue
		}
		// Animate bay doors on all intact modules of this factory complex.
		_, _, eff := fc.ModuleCounts(w)
		for _, mid := range fc.ModuleIDs {
			if u := w.units[mid]; u != nil {
				w.updateComplexFactoryBayDoor(u, fc, dt)
			}
		}
		if (fc.Team != 0 && fc.Team != 1) || eff <= 0 || len(fc.BuildQueue) == 0 {
			continue
		}
		itemDef, ok := w.gd.Units.Units[fc.BuildQueue[0]]
		if !ok || itemDef.Cost <= 0 || itemDef.BuildSec <= 0 {
			fc.BuildQueue = fc.BuildQueue[1:]
			fc.BuildSpent = 0
			continue
		}
		rem := itemDef.Cost - fc.BuildSpent
		if rem <= 0 {
			rem = 0.001
		}
		consumers = append(consumers, econ.Consumer{
			ID:         facilityConsumerBaseID + uint64(fc.ID),
			Player:     fc.Team,
			DrawPerSec: (itemDef.Cost / itemDef.BuildSec) * eff,
			MaxSpend:   rem,
		})
	}
	return consumers
}

func (w *World) updateComplexFactoryBayDoor(mod *Unit, fc *FacilityComplex, dt float64) {
	if mod.Collapsed || mod.HP <= 0 {
		mod.doorOpen = 0
		mod.doorHoldTimer = 0
		return
	}
	targetOpen := 0.0
	if mod.doorHoldTimer > 0 {
		mod.doorHoldTimer = math.Max(0, mod.doorHoldTimer-dt)
		targetOpen = 1.0
	} else if fc != nil && len(fc.BuildQueue) > 0 {
		if itemDef, ok := w.gd.Units.Units[fc.BuildQueue[0]]; ok && itemDef.Cost > 0 {
			prog := fc.BuildSpent / itemDef.Cost
			if prog >= 0.85 {
				// Pre-open the next scheduled exit bay as production approaches 100%!
				nextBay := fc.peekNextSpawnBay(w)
				if nextBay != nil && nextBay.ID == mod.ID {
					targetOpen = vec.Clamp((prog-0.85)/0.15, 0, 1)
				}
			}
		}
	}
	rate := 2.8 * dt
	if mod.doorOpen < targetOpen {
		mod.doorOpen = math.Min(targetOpen, mod.doorOpen+rate)
	} else if mod.doorOpen > targetOpen {
		mod.doorOpen = math.Max(targetOpen, mod.doorOpen-rate*0.75)
	}
}

func (fc *FacilityComplex) peekNextSpawnBay(w *World) *Unit {
	if fc == nil || len(fc.ModuleIDs) == 0 {
		return nil
	}
	n := len(fc.ModuleIDs)
	start := fc.NextSpawnIdx % n
	if start < 0 {
		start = 0
	}
	for off := 0; off < n; off++ {
		idx := (start + off) % n
		if idx < len(fc.CanSpawn) && !fc.CanSpawn[idx] {
			continue
		}
		if u := w.units[fc.ModuleIDs[idx]]; u != nil && !u.Collapsed && u.HP > 0 {
			return u
		}
	}
	for off := 0; off < n; off++ {
		idx := (start + off) % n
		if u := w.units[fc.ModuleIDs[idx]]; u != nil && !u.Collapsed && u.HP > 0 {
			return u
		}
	}
	return nil
}

// applyFacilityFactoryGrants advances shared multi-building factory queues and rolls out finished
// units from the next surviving intact bay (failing over automatically if a bay is destroyed!).
func (w *World) applyFacilityFactoryGrants(grants map[uint64]float64, dt float64) {
	maxQ := w.gd.Economy.FactoryMaxQueue
	type complexSpawn struct {
		fc      *FacilityComplex
		bay     *Unit
		typeKey string
	}
	var finished []complexSpawn

	for _, fc := range w.facilities {
		if !fc.IsFactory() || len(fc.BuildQueue) == 0 {
			continue
		}
		grant := grants[facilityConsumerBaseID+uint64(fc.ID)]
		if grant <= 0 {
			continue
		}
		fc.BuildDrawRate = grant / dt
		itemDef := w.gd.Units.Units[fc.BuildQueue[0]]
		newSpent, newQ, doneKey := econ.ApplyFactoryGrant(fc.BuildSpent, itemDef.Cost, grant, fc.BuildQueue, fc.RepeatQueue, maxQ)
		fc.BuildSpent = newSpent
		fc.BuildQueue = newQ
		if doneKey != "" {
			if bay := fc.NextSpawnBay(w); bay != nil {
				bay.doorOpen = 1.0
				bay.doorHoldTimer = 0.90
				bay.rallyPos = fc.RallyPos
				bay.hasRally = fc.HasRally
				finished = append(finished, complexSpawn{fc: fc, bay: bay, typeKey: doneKey})
			}
		}
	}

	for _, req := range finished {
		w.spawnProducedUnit(req.bay, req.typeKey)
	}
}

// flipSectorFacilities transfers ownership of all facility complexes in sectorID when its flag flips,
// preserving active in-progress factory build progress (Z-style factory steal) across all sibling modules.
func (w *World) flipSectorFacilities(sectorID, newOwner int) {
	for _, fc := range w.facilities {
		if fc.SectorID != sectorID {
			continue
		}
		fc.Team = newOwner
		if fc.IsFactory() {
			if len(fc.BuildQueue) > 1 {
				fc.BuildQueue = fc.BuildQueue[:1]
			}
			fc.RepeatQueue = false
			fc.RallyPos = w.defaultRallyPos(fc.Center(w), 9.0)
			fc.HasRally = true
		}
		for _, mid := range fc.ModuleIDs {
			if u := w.units[mid]; u != nil {
				u.Team = newOwner
			}
		}
	}
}

// resolveUnitDefForFacility is a helper for data-driven unit production checks.
func (w *World) factoryComplexCanProduce(fc *FacilityComplex, unitKey string) bool {
	if fc == nil || !fc.IsFactory() {
		return false
	}
	return w.factoryCanProduce(fc.PrimaryTypeKey(w), unitKey)
}

var _ data.UnitDef // keep data import explicit
