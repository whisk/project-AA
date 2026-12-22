package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// navWadeSafetyFactor matches sim/terrain/nav.go's safety margin (0.88) on unit WadeDepth
// so neither validation nor geodesic fairness routes units into stall-depth water.
const navWadeSafetyFactor = 0.88

// FairnessConfig holds optional high-level category multipliers and classification thresholds
// for map fairness evaluation. Physical unit speeds, wading depths, slopes, surface multipliers,
// obstacle passability, capture durations, build times, unit costs, and power outputs are
// ALWAYS derived directly from RefineConfig.ResolvedGameData().
type FairnessConfig struct {
	// SideOwnershipRatio classifies an objective at travel times (t0, t1) as belonging to
	// Blue when t0 < t1*SideOwnershipRatio, Red when t1 < t0*SideOwnershipRatio, and Contested otherwise.
	SideOwnershipRatio float64 `json:"sideOwnershipRatio"`

	// Category multipliers applied on top of each subsystem's GameData-derived energy magnitude on the map.
	// Setting a multiplier to 1.0 weights that subsystem strictly by its physical economic/production
	// energy value over the match's characteristic strategic horizon.
	FactoryWeight   float64 `json:"factoryWeight"`
	PowerWeight     float64 `json:"powerWeight"`
	FlagWeight      float64 `json:"flagWeight"`
	SupportWeight   float64 `json:"supportWeight"`
	ClaimableWeight float64 `json:"claimableWeight"`

	// ReachShare is the blend share [0..1] of the global time-discounted strategic reach integral
	// across all map objectives (default 0.24).
	ReachShare float64 `json:"reachShare"`

	// HQSymmetryShare is the blend share [0..1] of directional HQ0<->HQ1 travel & starter-army parity (default 0.06).
	HQSymmetryShare float64 `json:"hqSymmetryShare"`
}

// DefaultFairnessConfig returns default fairness meta-weights (1.0 physical energy parity scaling
// across all active gameplay subsystems).
func DefaultFairnessConfig() FairnessConfig {
	return FairnessConfig{
		SideOwnershipRatio: 0.92,
		FactoryWeight:      1.0,
		PowerWeight:        1.0,
		FlagWeight:         1.0,
		SupportWeight:      1.0,
		ClaimableWeight:    1.0,
		ReachShare:         0.24,
		HQSymmetryShare:    0.06,
	}
}

func (fc FairnessConfig) withDefaults() FairnessConfig {
	def := DefaultFairnessConfig()
	if fc.SideOwnershipRatio <= 0 || fc.SideOwnershipRatio >= 1.0 {
		fc.SideOwnershipRatio = def.SideOwnershipRatio
	}
	if fc.FactoryWeight < 0 {
		fc.FactoryWeight = def.FactoryWeight
	}
	if fc.PowerWeight < 0 {
		fc.PowerWeight = def.PowerWeight
	}
	if fc.FlagWeight < 0 {
		fc.FlagWeight = def.FlagWeight
	}
	if fc.SupportWeight < 0 {
		fc.SupportWeight = def.SupportWeight
	}
	if fc.ClaimableWeight < 0 {
		fc.ClaimableWeight = def.ClaimableWeight
	}
	if fc.ReachShare < 0 || fc.ReachShare > 0.90 {
		fc.ReachShare = def.ReachShare
	}
	if fc.HQSymmetryShare < 0 || fc.HQSymmetryShare > 0.50 {
		fc.HQSymmetryShare = def.HQSymmetryShare
	}
	return fc
}

// MobilityProfile represents one data-driven (SizeClass, Locomotion) navigation profile
// aggregated from active mobile units in GameData.Units, with surface speeds expressed in
// actual world units per second (u/s) so Dijkstra distances represent real travel seconds.
type MobilityProfile struct {
	Name           string
	Locomotion     data.LocomotionType
	SizeClass      data.SizeClass
	Radius         float64
	WadeDepth      float64 // effective safe wade depth (world units)
	GentleMaxSlope float64
	MaxSlope       float64
	EarlyWeight    float64   // normalized [0..1] share in early expansion / capture / claim races
	CombatWeight   float64   // normalized [0..1] share in sustained frontline & factory projection
	BlendWeight    float64   // combined strategic mobility share
	BaseSpeedUS    float64   // representative base unit speed (u/s)
	MeanHP         float64   // representative HP (for DPS surface hazard scaling)
	RiverbedSpdUS  float64   // representative shallow-riverbed base speed (u/s) before wade depth scaling
	SurfSpeedUS    []float64 // per-surface actual speed in u/s (<= 0 means impassable for this profile)
}

// FairnessReport holds the full multi-system gameplay fairness evaluation for a MapPackage.
type FairnessReport struct {
	Score         float64 `json:"score"`
	FactoryParity float64 `json:"factoryParity"`
	PowerParity   float64 `json:"powerParity"`
	ReachParity   float64 `json:"reachParity"`
	FlagParity    float64 `json:"flagParity"`
	SupportParity float64 `json:"supportParity"`
	VehicleParity float64 `json:"vehicleParity"`
	HQSymmetry    float64 `json:"hqSymmetry"`

	BlueFactories      int     `json:"blueFactories"`
	ContestedFactories int     `json:"contestedFactories"`
	RedFactories       int     `json:"redFactories"`
	HalfMismatch       int     `json:"halfMismatch"`
	KindMismatch       int     `json:"kindMismatch"`
	MaxFacRelDiff      float64 `json:"maxFacRelDiff"`

	BluePower      float64 `json:"bluePower"`
	ContestedPower float64 `json:"contestedPower"`
	RedPower       float64 `json:"redPower"`
	PowerMismatch  float64 `json:"powerMismatch"`

	BlueClaimCost      float64 `json:"blueClaimCost"`
	ContestedClaimCost float64 `json:"contestedClaimCost"`
	RedClaimCost       float64 `json:"redClaimCost"`

	HQTravelSec  float64 `json:"hqTravelSec"`
	HorizonSec   float64 `json:"horizonSec"`
	BaseScaleSec float64 `json:"baseScaleSec"`
}

// realFairnessReport aliases FairnessReport so internal mapgen pipeline callers stay seamless.
type realFairnessReport = FairnessReport

func isMobileUnitAllowed(key string, u data.UnitDef, rules *mapfmt.MapRules) bool {
	if u.Static || u.Speed <= 0 {
		return false
	}
	if u.Movement != "" && u.Movement != data.MovementGround {
		return false
	}
	if rules != nil {
		if len(rules.AllowedUnits) > 0 {
			ok := false
			for _, a := range rules.AllowedUnits {
				if a == key {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
		for _, d := range rules.DisabledUnits {
			if d == key {
				return false
			}
		}
	}
	return true
}

func effectiveGentleSlope(cfg RefineConfig, gd *data.GameData) float64 {
	if cfg.GentleMaxSlope > 0 && (gd == nil || math.Abs(cfg.GentleMaxSlope-gd.Physics.GentleMaxSlope) > 1e-6) {
		return cfg.GentleMaxSlope
	}
	if gd != nil && gd.Physics.GentleMaxSlope > 0 {
		return gd.Physics.GentleMaxSlope
	}
	if cfg.GentleMaxSlope > 0 {
		return cfg.GentleMaxSlope
	}
	return 0.30
}

func effectiveLocomotionMaxSlope(cfg RefineConfig, gd *data.GameData, loc data.LocomotionType) float64 {
	baseMax := 0.65
	locMax := 0.65
	if gd != nil {
		if gd.Physics.MaxSlope > 0 {
			baseMax = gd.Physics.MaxSlope
		}
		locMax = gd.Physics.MaxSlopeFor(loc)
	}
	// If caller explicitly overrode cfg.MaxSlope away from gd.Physics.MaxSlope, scale proportionally.
	if cfg.MaxSlope > 0 && math.Abs(cfg.MaxSlope-baseMax) > 1e-6 && baseMax > 0 {
		return locMax * (cfg.MaxSlope / baseMax)
	}
	return locMax
}

// starterCountsFromRulesOrData derives the per-team turn-0 starter unit counts from MapRules
// (when custom StartUnits are configured) or from GameData's available starter unit definitions.
func starterCountsFromRulesOrData(gd *data.GameData, rules *mapfmt.MapRules, mapW, mapH int) [2]map[string]int {
	var out [2]map[string]int
	out[0] = make(map[string]int)
	out[1] = make(map[string]int)
	if gd == nil {
		return out
	}
	if rules != nil && (rules.NoDefaultSquad || len(rules.StartUnits) > 0) {
		for _, su := range rules.StartUnits {
			if su.Player != 0 && su.Player != 1 {
				continue
			}
			if u, ok := gd.Units.Units[su.Type]; ok && !u.Static {
				out[su.Player][su.Type]++
			}
		}
		return out
	}

	// Standard symmetric starter layout matching sim/rules.go SpawnStarterSquads.
	addBoth := func(key string, n int) {
		if u, ok := gd.Units.Units[key]; ok && isMobileUnitAllowed(key, u, rules) {
			out[0][key] += n
			out[1][key] += n
		}
	}
	if _, hasGrunt := gd.Units.Units["grunt_robot"]; hasGrunt && isMobileUnitAllowed("grunt_robot", gd.Units.Units["grunt_robot"], rules) {
		addBoth("grunt_robot", 2)
		addBoth("scout_buggy", 1)
		addBoth("light_tank", 1)
	} else if mapW >= 900 || mapH >= 900 {
		addBoth("scout_buggy", 2)
		addBoth("light_tank", 1)
	} else {
		addBoth("scout_buggy", 1)
		addBoth("light_tank", 1)
	}

	// Fallback if custom units.json renamed all default starter keys: pick fastest/cheapest mobile unit.
	if len(out[0]) == 0 {
		bestKey := ""
		bestCost := math.Inf(1)
		for k, u := range gd.Units.Units {
			if !isMobileUnitAllowed(k, u, rules) || u.IsEngineer {
				continue
			}
			c := u.Cost
			if c <= 0 {
				c = 100
			}
			if c < bestCost || (math.Abs(c-bestCost) <= 1e-6 && k < bestKey) {
				bestCost = c
				bestKey = k
			}
		}
		if bestKey != "" {
			out[0][bestKey] = 2
			out[1][bestKey] = 2
		}
	}
	return out
}

// BuildMobilityProfiles derives all active (SizeClass, Locomotion) mobility profiles, real u/s
// surface speeds, wading limits, slope limits, and early-vs-combat role weights directly from gd.
func BuildMobilityProfiles(gd *data.GameData, rules *mapfmt.MapRules, cfg RefineConfig, mapW, mapH int) []MobilityProfile {
	if gd == nil {
		gd = cfg.ResolvedGameData()
	}
	if gd == nil {
		return nil
	}

	starter := starterCountsFromRulesOrData(gd, rules, mapW, mapH)

	// Identify HQ-producible units and factory-producible units from gd.Units.
	hqProduces := make(map[string]bool)
	facProduces := make(map[string]bool)
	for _, u := range gd.Units.Units {
		if !u.Static || !u.IsFactory {
			continue
		}
		for _, pk := range u.Produces {
			facProduces[pk] = true
			if u.IsHQ {
				hqProduces[pk] = true
			}
		}
	}
	// If no explicit Produces lists exist (e.g. minimal fixture), all allowed mobile units are producible.
	if len(facProduces) == 0 {
		for k, u := range gd.Units.Units {
			if isMobileUnitAllowed(k, u, rules) {
				facProduces[k] = true
				if u.UnlockSec <= 0 {
					hqProduces[k] = true
				}
			}
		}
	}

	hqEnergy := gd.Economy.EffectiveHQBaseEnergy()
	if hqEnergy <= 0 {
		hqEnergy = 10.0
	}

	type unitEntry struct {
		key     string
		def     data.UnitDef
		earlyW  float64
		combatW float64
	}
	type groupKey struct {
		loc data.LocomotionType
		sc  data.SizeClass
	}
	groups := make(map[groupKey][]unitEntry)

	// Sort keys for complete determinism.
	keys := make([]string, 0, len(gd.Units.Units))
	for k := range gd.Units.Units {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		u := gd.Units.Units[k]
		if !isMobileUnitAllowed(k, u, rules) {
			continue
		}
		loc := u.EffectiveLocomotion()
		sc := u.Class
		if sc == "" {
			sc = data.SizeS
		}
		cost := math.Max(25.0, u.Cost)
		buildSec := math.Max(3.0, u.BuildSec)
		roleMult := 1.0
		if u.IsEngineer {
			roleMult = 0.28
		}

		// Early expansion weight: immediate turn-0 starter presence + HQ early production rate.
		startCnt := 0.5 * float64(starter[0][k]+starter[1][k])
		earlyW := startCnt * 1.15 * roleMult
		if hqProduces[k] {
			// Affordable, fast-building HQ units dominate early map expansion.
			affordScale := math.Min(2.0, (hqEnergy*35.0)/cost)
			earlyW += roleMult * affordScale * (25.0 / buildSec)
		}

		// Sustained combat/frontline weight across all buildable factory units.
		combatW := 0.0
		if facProduces[k] || startCnt > 0 {
			unlockFactor := 1.0 / (1.0 + math.Max(0, u.UnlockSec)/120.0)
			combatW = roleMult * unlockFactor * (math.Sqrt(cost) / buildSec)
		}
		if earlyW <= 0 && combatW <= 0 {
			combatW = 0.05 * roleMult
		}

		gk := groupKey{loc: loc, sc: sc}
		groups[gk] = append(groups[gk], unitEntry{
			key:     k,
			def:     u,
			earlyW:  earlyW,
			combatW: combatW,
		})
	}

	maxSurfID := len(gd.Surfaces.ByID)
	if maxSurfID < 16 {
		maxSurfID = 16
	}
	gentle := effectiveGentleSlope(cfg, gd)

	var profs []MobilityProfile
	var sumEarly, sumCombat float64

	for _, loc := range data.AllMobileLocomotions {
		for _, sc := range data.AllSizeClasses {
			entries := groups[groupKey{loc: loc, sc: sc}]
			if len(entries) == 0 {
				continue
			}
			rad := gd.Units.SizeClasses[sc]
			minWade := math.Inf(1)
			var gEarly, gCombat float64
			var wUnitSum, invBaseSpdSum, hpSum float64

			for _, e := range entries {
				if e.def.Radius > rad {
					rad = e.def.Radius
				}
				wd := e.def.WadeDepth
				if wd <= 0 {
					wd = gd.Physics.DefaultWadeDepthFor(loc)
				}
				if wd > 0 && wd < minWade {
					minWade = wd
				}
				gEarly += e.earlyW
				gCombat += e.combatW

				uw := e.earlyW + e.combatW
				if uw <= 0 {
					uw = 1.0
				}
				wUnitSum += uw
				invBaseSpdSum += uw / math.Max(0.2, e.def.Speed)
				hpSum += uw * math.Max(1.0, e.def.HP)
			}
			if math.IsInf(minWade, 1) || minWade <= 0 {
				minWade = gd.Physics.DefaultWadeDepthFor(loc)
			}
			if rad <= 0 {
				rad = 1.5
			}
			baseSpd := 8.0
			meanHP := 120.0
			if wUnitSum > 0 && invBaseSpdSum > 0 {
				baseSpd = wUnitSum / invBaseSpdSum
				meanHP = hpSum / wUnitSum
			}

			surfSpd := make([]float64, maxSurfID)
			for sid := 0; sid < maxSurfID; sid++ {
				if sid >= len(gd.Surfaces.ByID) || gd.Surfaces.ByID[sid].Name == "" {
					surfSpd[sid] = baseSpd * 0.75
					continue
				}
				sd := gd.Surfaces.ByID[sid]
				var passW, invSpdSum float64
				for _, e := range entries {
					uw := e.earlyW + e.combatW
					if uw <= 0 {
						uw = 1.0
					}
					mult := e.def.EffectiveSurfaceSpeed(sd, gd.Physics)
					if mult <= 1e-4 {
						continue
					}
					spd := e.def.Speed * mult
					// Apply heavy survival hazard penalty on DPS surfaces (e.g. lava) derived from sd.DPS / unit.HP.
					if sd.DPS > 0 {
						dpsRatio := sd.DPS / math.Max(10.0, e.def.HP)
						spd /= 1.0 + 18.0*dpsRatio
					}
					passW += uw
					invSpdSum += uw / math.Max(0.05, spd)
				}
				if passW <= 0 || invSpdSum <= 0 {
					surfSpd[sid] = 0 // impassable for this profile
				} else {
					// Scale by fraction of profile units able to traverse this surface.
					availFrac := passW / math.Max(1e-9, wUnitSum)
					surfSpd[sid] = (passW / invSpdSum) * availFrac
				}
			}

			// Representative shallow riverbed speed (sand/gravel/ground average) before ShallowWaterSpeedScale.
			riverbedSpd := surfSpd[SurfGround]
			if int(SurfSand) < len(surfSpd) && surfSpd[SurfSand] > 0 {
				riverbedSpd = 0.5 * (riverbedSpd + surfSpd[SurfSand])
			}
			if riverbedSpd <= 0 {
				riverbedSpd = baseSpd * 0.65
			}

			// Match sim/terrain/nav.go navMaxSlope (*0.92 safety margin against hard cliff limit).
			maxSl := effectiveLocomotionMaxSlope(cfg, gd, loc) * 0.92
			if maxSl <= gentle+0.02 {
				maxSl = gentle + 0.05
			}

			profs = append(profs, MobilityProfile{
				Name:           fmt.Sprintf("%s_%s", sc, loc),
				Locomotion:     loc,
				SizeClass:      sc,
				Radius:         rad,
				WadeDepth:      minWade * navWadeSafetyFactor,
				GentleMaxSlope: gentle,
				MaxSlope:       maxSl,
				EarlyWeight:    gEarly,
				CombatWeight:   gCombat,
				BaseSpeedUS:    baseSpd,
				MeanHP:         meanHP,
				RiverbedSpdUS:  riverbedSpd,
				SurfSpeedUS:    surfSpd,
			})
			sumEarly += gEarly
			sumCombat += gCombat
		}
	}

	if len(profs) == 0 {
		return nil
	}
	invN := 1.0 / float64(len(profs))
	var sumBlend float64
	for i := range profs {
		if sumEarly > 0 {
			profs[i].EarlyWeight /= sumEarly
		} else {
			profs[i].EarlyWeight = invN
		}
		if sumCombat > 0 {
			profs[i].CombatWeight /= sumCombat
		} else {
			profs[i].CombatWeight = invN
		}
		profs[i].BlendWeight = 0.52*profs[i].EarlyWeight + 0.48*profs[i].CombatWeight
		sumBlend += profs[i].BlendWeight
	}
	if sumBlend > 0 {
		for i := range profs {
			profs[i].BlendWeight /= sumBlend
		}
	}
	return profs
}

// obstacleBlocksProfile reports whether obstacle type obsType blocks units of profile prof,
// derived purely from GameData.Obstacles (PassClasses, CrushClasses, and physical solidity).
func obstacleBlocksProfile(obsType string, prof MobilityProfile, gd *data.GameData) bool {
	if gd == nil {
		return obsType != "bush" && obsType != "reeds"
	}
	oDef, ok := gd.Obstacles.Obstacles[obsType]
	if !ok {
		return true
	}
	for _, pc := range oDef.PassClasses {
		if pc == prof.SizeClass {
			return false
		}
	}
	for _, cc := range oDef.CrushClasses {
		if cc == prof.SizeClass {
			// Tracked heavy armor crushes structural/woodland obstacles; soft non-blocking
			// brush (e.g. bushes/reeds with low HP and no shell/vision block) is crushed by any class in CrushClasses.
			if prof.Locomotion == data.LocomotionTracks {
				return false
			}
			if !oDef.BlocksVision && !oDef.BlocksShells && oDef.HP <= 30.0 {
				return false
			}
		}
	}
	return true
}

// buildObstacleClearance2u rasterizes blocking static obstacles and trees for prof onto the 2u
// surface grid and returns the exact 2u Euclidean boundary clearance map (world units).
func buildObstacleClearance2u(
	sw, sh int,
	obstacles []mapfmt.ObstacleSpec,
	trees []mapfmt.TreeSpec,
	prof MobilityProfile,
	gd *data.GameData,
) []float64 {
	if len(obstacles) == 0 && len(trees) == 0 {
		return nil
	}
	cs := float64(mapfmt.SurfaceCellSize)
	blocked := make([]bool, sw*sh)
	anyStamped := false

	for _, obs := range obstacles {
		if !obstacleBlocksProfile(obs.Type, prof, gd) {
			continue
		}
		if obs.Type == "rock" && obs.Scale <= 2.4 && len(obs.Polygon) < 3 {
			continue
		}
		if len(obs.Polygon) >= 3 {
			minX, maxX := obs.Polygon[0].X, obs.Polygon[0].X
			minY, maxY := obs.Polygon[0].Y, obs.Polygon[0].Y
			for _, p := range obs.Polygon[1:] {
				if p.X < minX {
					minX = p.X
				}
				if p.X > maxX {
					maxX = p.X
				}
				if p.Y < minY {
					minY = p.Y
				}
				if p.Y > maxY {
					maxY = p.Y
				}
			}
			edgePadSq := 0.0
			if (maxX-minX) < 3.0 || (maxY-minY) < 3.0 {
				edgePadSq = 0.72 * 0.72
			}
			cx0 := clampInt(int(math.Floor((minX-0.75)/cs)), 0, sw-1)
			cx1 := clampInt(int(math.Ceil((maxX+0.75)/cs)), 0, sw-1)
			cy0 := clampInt(int(math.Floor((minY-0.75)/cs)), 0, sh-1)
			cy1 := clampInt(int(math.Ceil((maxY+0.75)/cs)), 0, sh-1)
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy)*cs + 1.0
				for cx := cx0; cx <= cx1; cx++ {
					idx := cy*sw + cx
					if blocked[idx] {
						continue
					}
					pt := vec.V2(float64(cx)*cs+1.0, wy)
					if pointInConvexPoly(pt, obs.Polygon) || (edgePadSq > 0 && distSqToConvexPoly(pt, obs.Polygon) <= edgePadSq) {
						blocked[idx] = true
						anyStamped = true
					}
				}
			}
		} else if obs.Scale > 0.4 {
			r := obs.Scale
			cx0 := clampInt(int(math.Floor((obs.Pos.X-r)/cs)), 0, sw-1)
			cx1 := clampInt(int(math.Ceil((obs.Pos.X+r)/cs)), 0, sw-1)
			cy0 := clampInt(int(math.Floor((obs.Pos.Y-r)/cs)), 0, sh-1)
			cy1 := clampInt(int(math.Ceil((obs.Pos.Y+r)/cs)), 0, sh-1)
			rSq := r * r
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy)*cs + 1.0
				dy := math.Max(0, math.Abs(wy-obs.Pos.Y)-1.0)
				for cx := cx0; cx <= cx1; cx++ {
					wx := float64(cx)*cs + 1.0
					dx := math.Max(0, math.Abs(wx-obs.Pos.X)-1.0)
					if dx*dx+dy*dy <= rSq {
						blocked[cy*sw+cx] = true
						anyStamped = true
					}
				}
			}
		}
	}

	if len(trees) > 0 && obstacleBlocksProfile("tree", prof, gd) {
		for _, tr := range trees {
			r := math.Max(1.05, tr.TrunkRadius)
			cx0 := clampInt(int(math.Floor((tr.Pos.X-r)/cs)), 0, sw-1)
			cx1 := clampInt(int(math.Ceil((tr.Pos.X+r)/cs)), 0, sw-1)
			cy0 := clampInt(int(math.Floor((tr.Pos.Y-r)/cs)), 0, sh-1)
			cy1 := clampInt(int(math.Ceil((tr.Pos.Y+r)/cs)), 0, sh-1)
			rSq := r * r
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy)*cs + 1.0
				dy := math.Max(0, math.Abs(wy-tr.Pos.Y)-1.0)
				for cx := cx0; cx <= cx1; cx++ {
					wx := float64(cx)*cs + 1.0
					dx := math.Max(0, math.Abs(wx-tr.Pos.X)-1.0)
					if dx*dx+dy*dy <= rSq {
						blocked[cy*sw+cx] = true
						anyStamped = true
					}
				}
			}
		}
	}

	if !anyStamped {
		return nil
	}
	return computeBoundaryClearance(blocked, sw, sh, cs)
}

func distSqToConvexPoly(pt vec.Vec2, poly []vec.Vec2) float64 {
	best := math.Inf(1)
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		ab := b.Sub(a)
		lenSq := ab.LenSq()
		t := 0.0
		if lenSq > 1e-9 {
			t = vec.Clamp(pt.Sub(a).Dot(ab)/lenSq, 0, 1)
		}
		proj := a.Add(ab.Scale(t))
		if dSq := pt.DistSq(proj); dSq < best {
			best = dSq
		}
	}
	return best
}

// characteristicTimescales computes the GameData-derived capture time, baseline time denominator
// tBase (in seconds), and strategic match horizon tau (in seconds).
func characteristicTimescales(gd *data.GameData, hqTravelSec float64) (tCap, tBase, tau float64) {
	tCap = 3.0
	tDom := 60.0
	if gd != nil {
		if gd.Economy.FlagCaptureSeconds > 0 {
			tCap = gd.Economy.FlagCaptureSeconds
		}
		if gd.Economy.DominationSeconds > 0 {
			tDom = gd.Economy.DominationSeconds
		}
	}

	// Derive early HQ production cycle and mean combat build time directly from gd.Units.
	earlyBuild := 18.0
	combatBuild := 35.0
	if gd != nil && len(gd.Units.Units) > 0 {
		hqProd := make(map[string]bool)
		if hq, ok := gd.Units.Units["hq"]; ok {
			for _, pk := range hq.Produces {
				hqProd[pk] = true
			}
		}
		var eSum, cSum float64
		var eCnt, cCnt int
		for k, u := range gd.Units.Units {
			if u.Static || u.BuildSec <= 0 {
				continue
			}
			cSum += u.BuildSec
			cCnt++
			if len(hqProd) == 0 || hqProd[k] {
				eSum += u.BuildSec
				eCnt++
			}
		}
		if eCnt > 0 {
			earlyBuild = eSum / float64(eCnt)
		} else if cCnt > 0 {
			earlyBuild = cSum / float64(cCnt)
		}
		if cCnt > 0 {
			combatBuild = cSum / float64(cCnt)
		}
	}

	tBase = tCap + 0.85*earlyBuild
	if tBase < 4.0 {
		tBase = 4.0
	}
	if hqTravelSec <= 0 || hqTravelSec >= 1e5 {
		hqTravelSec = 80.0
	}
	tau = 0.55*hqTravelSec + tDom + 0.65*combatBuild
	if tau < 20.0 {
		tau = 20.0
	}
	return tCap, tBase, tau
}

// factoryProductionFlowValue computes the GameData-derived sustained economic/tech value (in
// equivalent energy/sec) of owning a factory of kind facKind ("vehicle_factory" or "robot_factory").
func factoryProductionFlowValue(facKind string, gd *data.GameData, rules *mapfmt.MapRules) float64 {
	if gd == nil {
		return 14.0
	}
	typeKey := "factory"
	if facKind == mapfmt.FacilityRobotFactory || facKind == "robot" {
		typeKey = "robot_factory"
	}
	hqUnlocked := make(map[string]bool)
	if hq, ok := gd.Units.Units["hq"]; ok {
		for _, pk := range hq.Produces {
			hqUnlocked[pk] = true
		}
	}

	var roster []data.UnitDef
	if fDef, ok := gd.Units.Units[typeKey]; ok && len(fDef.Produces) > 0 {
		for _, pk := range fDef.Produces {
			if u, exists := gd.Units.Units[pk]; exists && isMobileUnitAllowed(pk, u, rules) {
				roster = append(roster, u)
			}
		}
	}
	if len(roster) == 0 {
		for k, u := range gd.Units.Units {
			if !isMobileUnitAllowed(k, u, rules) {
				continue
			}
			if (typeKey == "robot_factory") == u.Robot {
				roster = append(roster, u)
			}
		}
	}
	if len(roster) == 0 {
		return 10.0
	}

	var sumFlow, maxCost float64
	newTechCount := 0
	for _, u := range roster {
		flow := math.Max(20.0, u.Cost) / math.Max(3.0, u.BuildSec)
		sumFlow += flow
		if u.Cost > maxCost {
			maxCost = u.Cost
		}
	}
	if fDef, ok := gd.Units.Units[typeKey]; ok {
		for _, pk := range fDef.Produces {
			if !hqUnlocked[pk] {
				if u, exists := gd.Units.Units[pk]; exists && isMobileUnitAllowed(pk, u, rules) {
					newTechCount++
				}
			}
		}
	}
	meanFlow := sumFlow / float64(len(roster))
	// Combine sustained build-queue throughput (energy/sec) with tech-tier unlock breadth.
	techBonus := 1.0 + 0.10*float64(newTechCount) + 0.15*math.Sqrt(maxCost/math.Max(100.0, gd.Economy.StartStored))
	return meanFlow * techBonus
}

// facilityMaxPower computes the 100%-intact energy/s of a power_station FacilitySpec, matching sim/facilities.go.
func facilityMaxPower(fc mapfmt.FacilitySpec, gd *data.GameData) float64 {
	if fc.Kind != mapfmt.FacilityPowerStation {
		return 0
	}
	if fc.PowerOutput > 0 {
		return fc.PowerOutput
	}
	if gd == nil {
		return 6.0 * float64(maxInt(1, len(fc.Modules)))
	}
	out := 0.0
	for _, mod := range fc.Modules {
		if uDef, ok := gd.Units.Units[mod.TypeKey]; ok {
			out += uDef.PowerOutput
		}
	}
	return out
}

// facilitySupportEquivFlow computes the GameData-derived equivalent energy/sec value of a
// Radar Station or Repair Facility relative to map dimensions and Engineer repair economy.
func facilitySupportEquivFlow(fc mapfmt.FacilitySpec, gd *data.GameData, mapDiag float64) float64 {
	if gd == nil {
		return 4.0
	}
	hqBase := math.Max(4.0, gd.Economy.EffectiveHQBaseEnergy())
	switch fc.Kind {
	case mapfmt.FacilityRadar:
		rad := 0.0
		for _, mod := range fc.Modules {
			if uDef, ok := gd.Units.Units[mod.TypeKey]; ok {
				rad += uDef.RadarRadius
			}
		}
		if rad <= 0 {
			return 0
		}
		// Area coverage ratio relative to battlefield area (pi*R^2 / diag^2), scaled to HQ base energy.
		cov := math.Min(1.2, (math.Pi*rad*rad)/math.Max(1e4, mapDiag*mapDiag*0.5))
		return hqBase * (0.25 + 1.15*cov)

	case mapfmt.FacilityRepair:
		totalHPPerSec := 0.0
		for _, mod := range fc.Modules {
			if uDef, ok := gd.Units.Units[mod.TypeKey]; ok {
				rate := uDef.RepairBayRate
				if rate <= 0 {
					rate = 135.0
				}
				slots := uDef.RepairBaySlots
				if slots < 1 {
					slots = 1
				}
				totalHPPerSec += rate * float64(slots)
			}
		}
		// Convert free HP/s repair capacity into saved energy/sec using economy.json repairCostFraction
		// and representative unit Cost/HP ratio, discounted by realistic utilization (~15%).
		costPerHP := 1.8
		var cSum, hpSum float64
		for k, u := range gd.Units.Units {
			if !u.Static && u.Cost > 0 && u.HP > 0 && !u.IsEngineer && k != "" {
				cSum += u.Cost
				hpSum += u.HP
			}
		}
		if hpSum > 0 {
			costPerHP = cSum / hpSum
		}
		repFrac := gd.Economy.RepairCostFraction
		if repFrac <= 0 {
			repFrac = 0.4
		}
		const activeDutyFactor = 0.14
		return totalHPPerSec * costPerHP * repFrac * activeDutyFactor
	}
	return 0
}

// EvaluateFairness computes the complete data-driven gameplay fairness report for pkg using
// live unit speeds, surface multipliers, wading/slope limits, obstacle passability, power stations,
// factories, support facilities, starter squads, and claimable vehicles from cfg.ResolvedGameData().
func EvaluateFairness(pkg *mapfmt.MapPackage, cfg RefineConfig) FairnessReport {
	if pkg == nil || len(pkg.Meta.HQs) < 2 {
		return FairnessReport{
			Score:         1.0,
			FactoryParity: 1.0,
			PowerParity:   1.0,
			ReachParity:   1.0,
			FlagParity:    1.0,
			SupportParity: 1.0,
			VehicleParity: 1.0,
			HQSymmetry:    1.0,
		}
	}

	gd := cfg.ResolvedGameData()
	fcfg := cfg.ResolvedFairnessConfig()
	sideRatio := fcfg.SideOwnershipRatio

	var hq0, hq1 vec.Vec2
	hasHQ0, hasHQ1 := false, false
	for _, hq := range pkg.Meta.HQs {
		if hq.Player == 0 {
			hq0 = hq.Pos
			hasHQ0 = true
		} else if hq.Player == 1 {
			hq1 = hq.Pos
			hasHQ1 = true
		}
	}
	if !hasHQ0 || !hasHQ1 {
		return FairnessReport{Score: 0.0, HalfMismatch: 1}
	}

	gf := computeGeodesicFieldForPackage(pkg, hq0, hq1, cfg)

	// 1. Directional HQ0 <-> HQ1 travel time (seconds) and starter-squad army cost symmetry.
	tHQ01, ok01 := gf.SampleDirectedSec(0, hq1, false)
	tHQ10, ok10 := gf.SampleDirectedSec(1, hq0, false)
	if !ok01 || !ok10 {
		return FairnessReport{Score: 0.0, HalfMismatch: 1}
	}
	hqTravelSec := 0.5 * (tHQ01 + tHQ10)
	tCap, tBase, tau := characteristicTimescales(gd, hqTravelSec)

	hqPathSym := vec.Clamp(1.0-math.Abs(tHQ01-tHQ10)/(hqTravelSec+tBase)*2.5, 0, 1)
	starterSym := 1.0
	if gd != nil {
		starters := starterCountsFromRulesOrData(gd, pkg.Meta.Rules, pkg.Meta.Width, pkg.Meta.Height)
		var sc0, sc1 float64
		for k, cnt := range starters[0] {
			sc0 += gd.Units.Units[k].Cost * float64(cnt)
		}
		for k, cnt := range starters[1] {
			sc1 += gd.Units.Units[k].Cost * float64(cnt)
		}
		if sc0+sc1 > 0 {
			starterSym = vec.Clamp(1.0-math.Abs(sc0-sc1)/(sc0+sc1)*2.0, 0, 1)
		}
	}
	hqSymmetry := 0.60*hqPathSym + 0.40*starterSym

	var rep FairnessReport
	rep.HQTravelSec = hqTravelSec
	rep.HorizonSec = tau
	rep.BaseScaleSec = tBase
	rep.HQSymmetry = hqSymmetry

	// Index sector facilities from ResolvedFacilities() so both modern multi-facility maps
	// and legacy single-factory maps are evaluated through one unified data-driven model.
	facilities := pkg.Meta.ResolvedFacilities()
	hasPowerStations := pkg.Meta.HasPowerStations()
	facsBySector := make(map[int][]mapfmt.FacilitySpec, len(pkg.Meta.Sectors))
	for _, fc := range facilities {
		facsBySector[fc.SectorID] = append(facsBySector[fc.SectorID], fc)
	}

	hqBaseEnergy := 10.0
	fallbackSecInc := 3.5
	domSec := 60.0
	if gd != nil {
		hqBaseEnergy = gd.Economy.EffectiveHQBaseEnergy()
		if gd.Economy.SectorIncome > 0 {
			fallbackSecInc = gd.Economy.SectorIncome
		}
		if gd.Economy.DominationSeconds > 0 {
			domSec = gd.Economy.DominationSeconds
		}
	}
	if pkg.Meta.Rules != nil && pkg.Meta.Rules.SectorIncome != nil && *pkg.Meta.Rules.SectorIncome >= 0 {
		fallbackSecInc = *pkg.Meta.Rules.SectorIncome
	}
	if pkg.Meta.Rules != nil && !hasPowerStations && pkg.Meta.Rules.HomeSectorIncome != nil && *pkg.Meta.Rules.HomeSectorIncome > 0 {
		hqBaseEnergy = *pkg.Meta.Rules.HomeSectorIncome
	}

	mapDiag := math.Hypot(float64(pkg.Meta.Width), float64(pkg.Meta.Height))

	// Count capturable flag sectors first to value each flag's domination territory contribution.
	neutralFlags := 0
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			neutralFlags++
		}
	}
	// Territory domination flow equivalent per flag sector.
	flagTerritoryFlow := 0.0
	if neutralFlags > 0 {
		flagTerritoryFlow = (hqBaseEnergy * (domSec / math.Max(30.0, tau))) / float64(maxInt(3, neutralFlags)) * 2.2
	}

	type timedValue struct {
		t0, t1 float64
		val    float64
	}
	var flg0, flg1 []float64
	var vehFac0, vehFac1 []float64
	var robFac0, robFac1 []float64
	var allFac0, allFac1 []float64
	var powerItems []timedValue
	var supportItems []timedValue

	var reach0, reach1 float64
	var totalFacEnergy, totalPowerEnergy, totalFlagEnergy, totalSupportEnergy float64
	blueVeh, redVeh, blueRob, redRob := 0, 0, 0, 0

	for _, sec := range pkg.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		// Flag capture time uses Early expander mobility + FlagCaptureSeconds.
		f0, f1, ok := gf.SamplePairEarlySec(sec.FlagPos)
		if !ok {
			return FairnessReport{Score: 0.0, HalfMismatch: 1}
		}
		cap0 := f0 + tCap
		cap1 := f1 + tCap
		flg0 = append(flg0, cap0)
		flg1 = append(flg1, cap1)

		secFlagEnergy := flagTerritoryFlow * tau
		totalFlagEnergy += secFlagEnergy
		secTotalEnergy0 := secFlagEnergy * math.Exp(-cap0/tau)
		secTotalEnergy1 := secFlagEnergy * math.Exp(-cap1/tau)

		// Sector energy income: Power Stations on power maps, otherwise sector Income.
		secPower := 0.0
		if hasPowerStations {
			for _, fc := range facsBySector[sec.ID] {
				if fc.Kind == mapfmt.FacilityPowerStation {
					secPower += facilityMaxPower(fc, gd)
				}
			}
		} else {
			inc := sec.Income
			if inc <= 0 {
				inc = fallbackSecInc
			}
			secPower = inc
		}
		if secPower > 0 {
			pEnergy := secPower * tau
			totalPowerEnergy += pEnergy
			powerItems = append(powerItems, timedValue{t0: cap0, t1: cap1, val: secPower})
			secTotalEnergy0 += pEnergy * math.Exp(-cap0/tau)
			secTotalEnergy1 += pEnergy * math.Exp(-cap1/tau)
			if cap0 < cap1*sideRatio {
				rep.BluePower += secPower
			} else if cap1 < cap0*sideRatio {
				rep.RedPower += secPower
			} else {
				rep.ContestedPower += secPower
			}
		}

		// Inspect all facilities in this sector (Vehicle/Robot Factories, Radars, Repair Bays).
		for _, fc := range facsBySector[sec.ID] {
			switch fc.Kind {
			case mapfmt.FacilityVehicleFactory, mapfmt.FacilityRobotFactory:
				fPos := sec.FactoryPos
				if len(fc.Modules) > 0 {
					fPos = fc.Modules[0].Pos
				}
				// Effective factory activation blends sector flag capture with combat reinforcement distance to the bay.
				c0, c1, cok := gf.SamplePairCombatSec(fPos)
				if !cok {
					c0, c1 = f0, f1
				}
				eff0 := 0.55*cap0 + 0.45*c0
				eff1 := 0.55*cap1 + 0.45*c1

				allFac0 = append(allFac0, eff0)
				allFac1 = append(allFac1, eff1)
				isRobot := fc.Kind == mapfmt.FacilityRobotFactory
				if isRobot {
					robFac0 = append(robFac0, eff0)
					robFac1 = append(robFac1, eff1)
				} else {
					vehFac0 = append(vehFac0, eff0)
					vehFac1 = append(vehFac1, eff1)
				}

				if eff0 < eff1*sideRatio {
					rep.BlueFactories++
					if isRobot {
						blueRob++
					} else {
						blueVeh++
					}
				} else if eff1 < eff0*sideRatio {
					rep.RedFactories++
					if isRobot {
						redRob++
					} else {
						redVeh++
					}
				} else {
					rep.ContestedFactories++
				}

				facFlow := factoryProductionFlowValue(fc.Kind, gd, pkg.Meta.Rules)
				fEnergy := facFlow * tau
				totalFacEnergy += fEnergy
				secTotalEnergy0 += fEnergy * math.Exp(-eff0/tau)
				secTotalEnergy1 += fEnergy * math.Exp(-eff1/tau)

			case mapfmt.FacilityRadar, mapfmt.FacilityRepair:
				supFlow := facilitySupportEquivFlow(fc, gd, mapDiag)
				if supFlow > 0 {
					sPos := sec.FlagPos
					if len(fc.Modules) > 0 {
						sPos = fc.Modules[0].Pos
					}
					s0, s1, sok := gf.SamplePairCombatSec(sPos)
					if !sok {
						s0, s1 = cap0, cap1
					}
					act0 := 0.65*cap0 + 0.35*s0
					act1 := 0.65*cap1 + 0.35*s1
					sEnergy := supFlow * tau
					totalSupportEnergy += sEnergy
					supportItems = append(supportItems, timedValue{t0: act0, t1: act1, val: supFlow})
					secTotalEnergy0 += sEnergy * math.Exp(-act0/tau)
					secTotalEnergy1 += sEnergy * math.Exp(-act1/tau)
				}
			}
		}

		reach0 += secTotalEnergy0
		reach1 += secTotalEnergy1
	}

	// Zero-factory guard: a playable multi-sector map with >= 2 neutral flags must not score 1.0 by omitting factories.
	if neutralFlags >= 2 && len(allFac0) == 0 {
		return FairnessReport{Score: 0.0, HalfMismatch: 1}
	}

	rep.HalfMismatch = absInt(rep.BlueFactories - rep.RedFactories)
	rep.KindMismatch = absInt(blueVeh-redVeh) + absInt(blueRob-redRob)
	rep.PowerMismatch = math.Abs(rep.BluePower - rep.RedPower)

	// 2. Factory Parity: combine overall sorted factory curve + per-kind (vehicle vs robot) curves + half/kind balance.
	overallFacParity, maxRelAll := sortedCurveParity(allFac0, allFac1, tBase, 2.7, 0.14, 1.5)
	rep.MaxFacRelDiff = maxRelAll
	kindWeightedSum, kindWeight := 0.0, 0.0
	if len(vehFac0) > 0 {
		vp, mr := sortedCurveParity(vehFac0, vehFac1, tBase, 2.7, 0.14, 1.5)
		if mr > rep.MaxFacRelDiff {
			rep.MaxFacRelDiff = mr
		}
		vw := factoryProductionFlowValue(mapfmt.FacilityVehicleFactory, gd, pkg.Meta.Rules) * float64(len(vehFac0))
		kindWeightedSum += vw * vp
		kindWeight += vw
	}
	if len(robFac0) > 0 {
		rp, mr := sortedCurveParity(robFac0, robFac1, tBase, 2.7, 0.14, 1.5)
		if mr > rep.MaxFacRelDiff {
			rep.MaxFacRelDiff = mr
		}
		rw := factoryProductionFlowValue(mapfmt.FacilityRobotFactory, gd, pkg.Meta.Rules) * float64(len(robFac0))
		kindWeightedSum += rw * rp
		kindWeight += rw
	}
	facParity := overallFacParity
	if kindWeight > 0 {
		facParity = 0.50*overallFacParity + 0.50*(kindWeightedSum/kindWeight)
	}
	if totalFacs := len(allFac0); totalFacs > 0 {
		if rep.HalfMismatch > 0 {
			facParity -= 0.28 * float64(rep.HalfMismatch) / float64(totalFacs)
		}
		if rep.KindMismatch > 0 {
			facParity -= 0.16 * float64(rep.KindMismatch) / float64(totalFacs)
		}
	}
	rep.FactoryParity = vec.Clamp(facParity, 0, 1)

	// 3. Power / Economy Parity: time-discounted expected income stream (including HQ base energy anchor) + side power balance.
	rep.PowerParity = 1.0
	if len(powerItems) > 0 {
		inc0 := hqBaseEnergy
		inc1 := hqBaseEnergy
		var pTimes0, pTimes1 []float64
		for _, it := range powerItems {
			inc0 += it.val * math.Exp(-it.t0/tau)
			inc1 += it.val * math.Exp(-it.t1/tau)
			pTimes0 = append(pTimes0, it.t0)
			pTimes1 = append(pTimes1, it.t1)
		}
		streamParity := vec.Clamp(1.0-math.Abs(inc0-inc1)/math.Max(1e-6, inc0+inc1)*3.2, 0, 1)
		timingParity, _ := sortedCurveParity(pTimes0, pTimes1, tBase, 2.4, 0.16, 1.2)
		sideSplitPen := rep.PowerMismatch / math.Max(1.0, 2.0*hqBaseEnergy+rep.BluePower+rep.RedPower+rep.ContestedPower)
		rep.PowerParity = vec.Clamp(0.58*streamParity+0.42*timingParity-0.65*sideSplitPen, 0, 1)
	}

	// 4. Flag / Territory Domination Parity: early expansion ring (first 3 flags) + full sector curve.
	rep.FlagParity = 1.0
	if len(flg0) > 0 {
		s0 := append([]float64(nil), flg0...)
		s1 := append([]float64(nil), flg1...)
		sort.Float64s(s0)
		sort.Float64s(s1)
		kEarly := minInt(3, len(s0))
		earlyP, _ := sortedCurveParity(s0[:kEarly], s1[:kEarly], tBase, 2.4, 0.16, 1.1)
		fullP, _ := sortedCurveParity(s0, s1, tBase, 2.1, 0.18, 0.9)
		rep.FlagParity = vec.Clamp(0.62*earlyP+0.38*fullP, 0, 1)
	}

	// 5. Support Facilities Parity (Radar coverage & Repair Bay capacity).
	rep.SupportParity = 1.0
	if len(supportItems) > 0 {
		var sup0, sup1, supTot float64
		for _, it := range supportItems {
			sup0 += it.val * math.Exp(-it.t0/tau)
			sup1 += it.val * math.Exp(-it.t1/tau)
			supTot += it.val
		}
		// Anchor denominator with baseline HQ sight/engineer self-sufficiency so a minor 2s radar offset isn't hyper-penalized.
		anchor := 0.35 * hqBaseEnergy
		rep.SupportParity = vec.Clamp(1.0-math.Abs(sup0-sup1)/math.Max(1e-6, sup0+sup1+anchor)*2.6, 0, 1)
		_ = supTot
	}

	// 6. Claimable Abandoned Vehicles (weighted by live UnitDef.Cost!) & Artifact/Powerup Spots.
	rep.VehicleParity = 1.0
	var totalClaimEnergy float64
	if len(pkg.Meta.AbandonedVehicles) > 0 || len(pkg.Meta.Spots) > 0 {
		// Contest window in seconds: time to cross boarding claim margin + brief reaction window.
		fastSpd := gf.FastestEarlySpeedUS()
		contestSec := math.Max(2.5, 12.0/math.Max(2.0, fastSpd)+0.12*tBase)

		meanVehicleCost := 400.0
		if gd != nil && len(gd.Units.Units) > 0 {
			var cs float64
			var cn int
			for _, u := range gd.Units.Units {
				if !u.Static && !u.Robot && !u.IsEngineer && u.Cost > 0 {
					cs += u.Cost
					cn++
				}
			}
			if cn > 0 {
				meanVehicleCost = cs / float64(cn)
			}
		}

		var exp0, exp1 float64
		var vTimes0, vTimes1 []float64
		for _, av := range pkg.Meta.AbandonedVehicles {
			cost := meanVehicleCost
			if gd != nil {
				if uDef, ok := gd.Units.Units[av.Type]; ok && uDef.Cost > 0 {
					cost = uDef.Cost
				}
			}
			t0, t1, ok := gf.SamplePairEarlySec(av.Pos)
			if !ok {
				// Unreachable vehicle on one/both sides: check directed reachability!
				d0, ok0 := gf.SampleDirectedSec(0, av.Pos, true)
				d1, ok1 := gf.SampleDirectedSec(1, av.Pos, true)
				switch {
				case ok0 && !ok1:
					t0, t1 = d0, d0+10.0*contestSec
				case !ok0 && ok1:
					t0, t1 = d1+10.0*contestSec, d1
				default:
					continue
				}
			}
			totalClaimEnergy += cost
			vTimes0 = append(vTimes0, t0)
			vTimes1 = append(vTimes1, t1)
			if t0 < t1*sideRatio {
				rep.BlueClaimCost += cost
			} else if t1 < t0*sideRatio {
				rep.RedClaimCost += cost
			} else {
				rep.ContestedClaimCost += cost
			}
			// Smooth logistic claim probability based on arrival time lead (t1 - t0) / contestSec.
			pBlue := 1.0 / (1.0 + math.Exp((t0-t1)/contestSec))
			disc := math.Exp(-math.Min(t0, t1) / tau)
			exp0 += cost * pBlue * disc
			exp1 += cost * (1.0 - pBlue) * disc
			reach0 += cost * pBlue * disc
			reach1 += cost * (1.0 - pBlue) * disc
		}

		// Include artifact_* powerup spots at modest discovery value (~35% of mean vehicle cost).
		artKeys := make([]string, 0, len(pkg.Meta.Spots))
		for k := range pkg.Meta.Spots {
			if len(k) >= 9 && k[:9] == "artifact_" {
				artKeys = append(artKeys, k)
			}
		}
		sort.Strings(artKeys)
		artVal := 0.35 * meanVehicleCost
		for _, k := range artKeys {
			pt := pkg.Meta.Spots[k]
			t0, t1, ok := gf.SamplePairEarlySec(pt)
			if !ok {
				continue
			}
			totalClaimEnergy += artVal
			vTimes0 = append(vTimes0, t0)
			vTimes1 = append(vTimes1, t1)
			pBlue := 1.0 / (1.0 + math.Exp((t0-t1)/contestSec))
			disc := math.Exp(-math.Min(t0, t1) / tau)
			exp0 += artVal * pBlue * disc
			exp1 += artVal * (1.0 - pBlue) * disc
		}

		if totalClaimEnergy > 0 {
			// Anchor against StartStored so a tiny 1-buggy timing jitter doesn't outweigh a 1200-cost Heavy Tank swing!
			startAnchor := 300.0
			if gd != nil && gd.Economy.StartStored > 0 {
				startAnchor = gd.Economy.StartStored
			}
			valParity := vec.Clamp(1.0-math.Abs(exp0-exp1)/math.Max(1.0, exp0+exp1+0.5*startAnchor)*2.4, 0, 1)
			timeParity, _ := sortedCurveParity(vTimes0, vTimes1, tBase, 2.2, 0.18, 1.0)
			rep.VehicleParity = vec.Clamp(0.68*valParity+0.32*timeParity, 0, 1)
		}
	}

	// 7. Global Strategic Reach Parity across all energy-weighted map objectives.
	rep.ReachParity = 1.0
	if reach0+reach1 > 1e-6 {
		rep.ReachParity = vec.Clamp(1.0-math.Abs(reach0-reach1)/(reach0+reach1)*2.4, 0, 1)
	}

	// 8. Composite Fairness Score: weight every active gameplay subsystem by its actual GameData
	// energy pool on this map * FairnessConfig category multiplier, blended with ReachParity & HQSymmetry!
	wFac := totalFacEnergy * fcfg.FactoryWeight
	wPow := totalPowerEnergy * fcfg.PowerWeight
	wFlg := totalFlagEnergy * fcfg.FlagWeight
	wSup := totalSupportEnergy * fcfg.SupportWeight
	wClm := totalClaimEnergy * fcfg.ClaimableWeight
	poolSum := wFac + wPow + wFlg + wSup + wClm

	var subParity float64
	if poolSum > 1e-6 {
		subParity = (wFac*rep.FactoryParity +
			wPow*rep.PowerParity +
			wFlg*rep.FlagParity +
			wSup*rep.SupportParity +
			wClm*rep.VehicleParity) / poolSum
	} else {
		subParity = 0.5*rep.FlagParity + 0.5*rep.HQSymmetry
	}

	subShare := math.Max(0, 1.0-fcfg.ReachShare-fcfg.HQSymmetryShare)
	rep.Score = vec.Clamp(
		subShare*subParity+fcfg.ReachShare*rep.ReachParity+fcfg.HQSymmetryShare*rep.HQSymmetry,
		0, 1,
	)
	return rep
}

func sortedCurveParity(a, b []float64, tBase, slopeWeight, kneeThresh, kneePenalty float64) (parity, maxRel float64) {
	n := minInt(len(a), len(b))
	if n == 0 {
		return 1.0, 0.0
	}
	sa := append([]float64(nil), a[:n]...)
	sb := append([]float64(nil), b[:n]...)
	sort.Float64s(sa)
	sort.Float64s(sb)

	var sumDiff, sumBase float64
	for i := 0; i < n; i++ {
		diff := math.Abs(sa[i] - sb[i])
		base := 0.5*(sa[i]+sb[i]) + tBase
		sumDiff += diff
		sumBase += base
		if r := diff / base; r > maxRel {
			maxRel = r
		}
	}
	p := 1.0 - (sumDiff/math.Max(1e-6, sumBase))*slopeWeight - math.Max(0, maxRel-kneeThresh)*kneePenalty
	return vec.Clamp(p, 0, 1), maxRel
}
