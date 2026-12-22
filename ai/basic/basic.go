package basic

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// Mastery controls how skilfully the AI manages decision cadence, factories, unit mix, and turrets.
type Mastery string

const (
	MasteryNovice   Mastery = "novice"
	MasteryStandard Mastery = "standard"
	MasteryVeteran  Mastery = "veteran"
)

// Aggression controls opening delay, expansion pressure, and attack wave behavior.
type Aggression string

const (
	AggressionCoward     Aggression = "coward"
	AggressionCalm       Aggression = "calm"
	AggressionAggressive Aggression = "aggressive"
)

// Profile bundles orthogonal personality axes for the scripted AI (extensible for future traits).
type Profile struct {
	Mastery    Mastery
	Aggression Aggression
}

// DefaultMatchProfile is the approachable default opponent for human playtesting.
var DefaultMatchProfile = Profile{
	Mastery:    MasteryNovice,
	Aggression: AggressionCalm,
}

// DefaultAIvsAIProfile is the full-strength baseline profile used in headless AI-vs-AI benchmarks.
var DefaultAIvsAIProfile = Profile{
	Mastery:    MasteryVeteran,
	Aggression: AggressionAggressive,
}

// ParseMastery validates a mastery name ("novice", "standard", "veteran").
func ParseMastery(s string) (Mastery, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(MasteryNovice):
		return MasteryNovice, nil
	case string(MasteryStandard):
		return MasteryStandard, nil
	case string(MasteryVeteran):
		return MasteryVeteran, nil
	default:
		return "", fmt.Errorf("unknown mastery %q (expected novice, standard, or veteran)", s)
	}
}

// ParseAggression validates an aggression name ("coward", "calm", "aggressive").
func ParseAggression(s string) (Aggression, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(AggressionCoward):
		return AggressionCoward, nil
	case string(AggressionCalm):
		return AggressionCalm, nil
	case string(AggressionAggressive):
		return AggressionAggressive, nil
	default:
		return "", fmt.Errorf("unknown aggression %q (expected coward, calm, or aggressive)", s)
	}
}

// AI is the Phase 1 scripted baseline opponent driven by orthogonal Mastery × Aggression profiles
// in data/files/ai.json. Strictly deterministic: uses its own SplitMix64 RNG, never iterates Go maps
// in decision logic, reads only sim.View, and acts exclusively via sim.Command.
type AI struct {
	team    int
	seed    int64
	profile Profile
	rng     uint64

	prodCursor       int
	attackWaveActive bool
	waveStartTick    int64
	lastWaveEndTick  int64
	waveFlank        int // 0 = center/direct, 1 = north bias, 2 = south bias
	waveTargetSector int // -1 = direct enemy HQ
	lastTurretTick   int64
	ralliedFactory   map[uint32]bool
	sectorJitter     map[int]float64
	lastOrderTick    map[uint32]int64
}

// New creates a deterministic Basic AI using DefaultAIvsAIProfile (veteran / aggressive).
func New(team int, seed int64) *AI {
	return NewWithProfile(team, seed, DefaultAIvsAIProfile)
}

// NewWithProfile creates a deterministic Basic AI with an explicit Mastery × Aggression profile.
func NewWithProfile(team int, seed int64, profile Profile) *AI {
	if profile.Mastery == "" {
		profile.Mastery = MasteryVeteran
	}
	if profile.Aggression == "" {
		profile.Aggression = AggressionAggressive
	}
	a := &AI{team: team, profile: profile}
	a.Reset(seed)
	return a
}

func (a *AI) Name() string     { return fmt.Sprintf("basic:%s/%s", a.profile.Mastery, a.profile.Aggression) }
func (a *AI) Team() int        { return a.team }
func (a *AI) Profile() Profile { return a.profile }

func (a *AI) Reset(seed int64) {
	a.seed = seed
	mix := uint64(seed) ^ (uint64(a.team+1) * 0x9e3779b97f4a7c15)
	if mix == 0 {
		mix = 0x243f6a8885a308d3
	}
	a.rng = mix
	a.prodCursor = 0
	a.attackWaveActive = false
	a.waveStartTick = 0
	a.lastWaveEndTick = -100000
	a.waveFlank = int(a.randUint64() % 3)
	a.waveTargetSector = -1
	a.lastTurretTick = -1000
	a.ralliedFactory = make(map[uint32]bool)
	a.sectorJitter = make(map[int]float64)
	a.lastOrderTick = make(map[uint32]int64)
}

func (a *AI) randUint64() uint64 {
	a.rng += 0x9e3779b97f4a7c15
	z := a.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (a *AI) randFloat64() float64 {
	return float64(a.randUint64()>>11) * (1.0 / (1 << 53))
}

func (a *AI) resolveConfigs(gd *data.GameData) (data.BasicAIMasteryConfig, data.BasicAIAggressionConfig) {
	mCfg, ok := gd.AI.Basic.Mastery[string(a.profile.Mastery)]
	if !ok {
		mCfg = gd.AI.Basic.Mastery[string(MasteryVeteran)]
	}
	if mCfg.DecisionIntervalSec <= 0 {
		mCfg.DecisionIntervalSec = 1.0
	}
	if mCfg.QueueDepth <= 0 {
		mCfg.QueueDepth = 2
	}
	if mCfg.HomeDefenseRadius <= 0 {
		mCfg.HomeDefenseRadius = 185.0
	}

	aCfg, ok := gd.AI.Basic.Aggression[string(a.profile.Aggression)]
	if !ok {
		aCfg = gd.AI.Basic.Aggression[string(AggressionAggressive)]
	}
	if aCfg.MaxSectorShare <= 0 {
		aCfg.MaxSectorShare = 1.0
	}
	if aCfg.AttackMode == "" {
		aCfg.AttackMode = "relentless"
	}
	return mCfg, aCfg
}

type worldSurvey struct {
	myHQ               *sim.UnitSnapshot
	enemyHQ            *sim.UnitSnapshot
	myFactories        []*sim.UnitSnapshot
	myUnits            []*sim.UnitSnapshot
	myEngineers        []*sim.UnitSnapshot
	myTurrets          []*sim.UnitSnapshot
	damagedFacilities  []*sim.UnitSnapshot
	enemyUnits         []*sim.UnitSnapshot
	enemyStructs       []*sim.UnitSnapshot

	armyValue             float64
	scoutCount            int
	lightCount            int
	engineerCount         int
	turretsUnderConstruct int
	turretsPerSector      map[int]int
	factorySectorIDs      map[int]bool
	powerSectorIDs        map[int]bool
	radarSectorIDs        map[int]bool
	repairSectorIDs       map[int]bool
}

// Step inspects the read-only sim.View and returns deterministic Commands for this tick.
func (a *AI) Step(view sim.View) []sim.Command {
	if view == nil || view.Winner() >= 0 {
		return nil
	}
	gd := view.GameData()
	ter := view.Terrain()
	if gd == nil || ter == nil {
		return nil
	}

	mCfg, aCfg := a.resolveConfigs(gd)

	tickRate := gd.Physics.TickRate
	if tickRate <= 0 {
		tickRate = 30
	}
	intervalTicks := int64(math.Round(mCfg.DecisionIntervalSec * float64(tickRate)))
	if intervalTicks < 1 {
		intervalTicks = 1
	}

	tick := view.Tick()
	startDelayTicks := int64(math.Round(aCfg.StartDelaySec * float64(tickRate)))
	if tick < startDelayTicks {
		return nil
	}
	if (tick-startDelayTicks)%intervalTicks != 0 {
		return nil
	}

	snaps := view.Units()
	sectors := view.SectorStates()
	econ := view.PlayerEconomy(a.team)

	survey := a.buildSurvey(snaps, ter, gd)
	if survey.myHQ == nil && len(survey.myFactories) == 0 && len(survey.myUnits) == 0 {
		return nil
	}

	// Initialize per-sector tie-break jitter in deterministic ascending SectorID order.
	for _, s := range sectors {
		if _, ok := a.sectorJitter[s.ID]; !ok {
			a.sectorJitter[s.ID] = (a.randFloat64()*2.0 - 1.0) * 45.0
		}
	}

	var cmds []sim.Command
	cmds = append(cmds, a.planProduction(tick, &survey, sectors, view, ter, gd, econ, mCfg)...)
	cmds = append(cmds, a.planTurrets(tick, &survey, sectors, view, ter, mCfg, econ)...)
	cmds = append(cmds, a.planArmyOrders(tick, &survey, sectors, ter, gd, tickRate, mCfg, aCfg)...)
	return cmds
}

func (a *AI) buildSurvey(snaps []sim.UnitSnapshot, ter *terrain.Terrain, gd *data.GameData) worldSurvey {
	s := worldSurvey{
		turretsPerSector: make(map[int]int),
		factorySectorIDs: make(map[int]bool),
		powerSectorIDs:   make(map[int]bool),
		radarSectorIDs:   make(map[int]bool),
		repairSectorIDs:  make(map[int]bool),
	}
	for _, f := range ter.Meta.Factories {
		s.factorySectorIDs[f.SectorID] = true
	}
	for _, fc := range ter.Meta.ResolvedFacilities() {
		switch fc.Kind {
		case "vehicle_factory", "robot_factory":
			s.factorySectorIDs[fc.SectorID] = true
		case "power_station":
			s.powerSectorIDs[fc.SectorID] = true
		case "radar":
			s.radarSectorIDs[fc.SectorID] = true
		case "repair_facility":
			s.repairSectorIDs[fc.SectorID] = true
		}
	}

	seenFacComplex := make(map[int]bool, 8)
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() {
			continue
		}
		uDef := gd.Units.Units[u.TypeKey]
		if u.Team == a.team {
			switch u.Kind {
			case sim.EntityStructure:
				if u.IsHQ {
					s.myHQ = u
				}
				if u.FacilityID > 0 && (u.Collapsed || (u.MaxHP > 0 && u.HP < u.MaxHP*0.85)) {
					s.damagedFacilities = append(s.damagedFacilities, u)
				}
				if u.IsFactory {
					// Deduplicate sibling modules of the same multi-building Factory complex so AI queues once per complex!
					if u.FacilityID > 0 {
						if seenFacComplex[u.FacilityID] || (u.FacilityAlive == 0 && u.FacilityTotal > 0) {
							continue
						}
						seenFacComplex[u.FacilityID] = true
					}
					s.myFactories = append(s.myFactories, u)
					for _, qk := range u.BuildQueue {
						if qk == "scout_buggy" {
							s.scoutCount++
						} else if qk == "light_tank" {
							s.lightCount++
						} else if qk == "engineer" {
							s.engineerCount++
						}
					}
				}
				if uDef.IsDefence {
					s.myTurrets = append(s.myTurrets, u)
					if u.UnderConstruction {
						s.turretsUnderConstruct++
					}
					secID := ter.SectorAt(u.Pos.X, u.Pos.Y)
					s.turretsPerSector[secID]++
				}
			case sim.EntityVehicle:
				if uDef.IsEngineer {
					s.myEngineers = append(s.myEngineers, u)
					s.engineerCount++
					continue
				}
				s.myUnits = append(s.myUnits, u)
				s.armyValue += uDef.Cost
				switch u.TypeKey {
				case "scout_buggy":
					s.scoutCount++
				case "light_tank":
					s.lightCount++
				}
			}
		} else if u.Team >= 0 {
			switch u.Kind {
			case sim.EntityStructure:
				if u.Collapsed && u.HP <= 0 {
					continue
				}
				if u.IsHQ {
					s.enemyHQ = u
				}
				s.enemyStructs = append(s.enemyStructs, u)
			case sim.EntityVehicle:
				s.enemyUnits = append(s.enemyUnits, u)
			}
		}
	}

	sort.Slice(s.myFactories, func(i, j int) bool { return s.myFactories[i].ID < s.myFactories[j].ID })
	sort.Slice(s.myUnits, func(i, j int) bool { return s.myUnits[i].ID < s.myUnits[j].ID })
	sort.Slice(s.myEngineers, func(i, j int) bool { return s.myEngineers[i].ID < s.myEngineers[j].ID })
	sort.Slice(s.damagedFacilities, func(i, j int) bool { return s.damagedFacilities[i].ID < s.damagedFacilities[j].ID })
	sort.Slice(s.enemyUnits, func(i, j int) bool { return s.enemyUnits[i].ID < s.enemyUnits[j].ID })
	return s
}

func (a *AI) planProduction(
	tick int64,
	s *worldSurvey,
	sectors []sim.SectorSnapshot,
	view sim.View,
	ter *terrain.Terrain,
	gd *data.GameData,
	econ sim.EconomySnapshot,
	mCfg data.BasicAIMasteryConfig,
) []sim.Command {
	if len(s.myFactories) == 0 {
		return nil
	}

	buildable := view.BuildableUnits()
	if len(buildable) == 0 {
		return nil
	}
	allowedSet := make(map[string]bool, len(buildable))
	for _, k := range buildable {
		allowedSet[k] = true
	}
	canQueue := func(key string) bool {
		if !allowedSet[key] {
			return false
		}
		if _, ok := gd.Units.Units[key]; !ok {
			return false
		}
		ok, _, _ := view.CanBuildUnit(a.team, key)
		return ok
	}
	unitDraw := func(key string) float64 {
		uDef := gd.Units.Units[key]
		sec := uDef.BuildSec
		if sec <= 0 {
			sec = 1.0
		}
		return uDef.Cost / sec
	}

	var cycle []string
	for _, k := range mCfg.ProductionCycle {
		if allowedSet[k] {
			cycle = append(cycle, k)
		}
	}
	if len(cycle) == 0 {
		cycle = buildable
	}

	neutralFlags := 0
	for _, sec := range sectors {
		if sec.HasFlag && sec.Owner < 0 {
			neutralFlags++
		}
	}

	activeFactories := 0
	for _, fac := range s.myFactories {
		if len(fac.BuildQueue) > 0 {
			activeFactories++
		}
	}
	projectedDemand := econ.DemandRate

	var cmds []sim.Command
	targetDirPoint := vec.V2(float64(ter.Width)*0.5, float64(ter.Height)*0.5)
	if s.enemyHQ != nil {
		targetDirPoint = s.enemyHQ.Pos
	}

	queuedThisTick := 0
	for _, fac := range s.myFactories {
		// Configure a clean forward rally point once per factory we control.
		if !a.ralliedFactory[fac.ID] {
			a.ralliedFactory[fac.ID] = true
			dir := targetDirPoint.Sub(fac.Pos)
			if dir.LenSq() < 1e-4 {
				dir = vec.V2(1, 0)
			} else {
				dir = dir.Norm()
			}
			rally := fac.Pos.Add(dir.Scale(fac.Radius + 22.0))
			rally.X = vec.Clamp(rally.X, 16, float64(ter.Width-17))
			rally.Y = vec.Clamp(rally.Y, 16, float64(ter.Height-17))
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdSetRally,
				UnitIDs: []uint32{fac.ID},
				Target:  rally,
			})
		}

		if mCfg.MaxFactoriesPerTick > 0 && queuedThisTick >= mCfg.MaxFactoriesPerTick {
			continue
		}

		desiredDepth := 1
		if mCfg.QueueDepth >= 2 && (econ.Efficiency >= 0.85 || econ.Stored >= 200) {
			desiredDepth = mCfg.QueueDepth
		}
		if len(fac.BuildQueue) >= desiredDepth {
			continue
		}

		// Under tight flow economies, do not spin up additional idle factories if existing
		// production already saturates income (avoids choking every factory down to low efficiency).
		if len(fac.BuildQueue) == 0 && activeFactories >= 1 {
			canSupportExtra := projectedDemand < econ.IncomeRate*1.15 || (econ.Stored >= 250 && econ.Efficiency >= 0.80)
			if !canSupportExtra {
				continue
			}
		}

		facBuildable := view.BuildableUnitsForFactory(fac.TypeKey)
		if len(facBuildable) == 0 {
			continue
		}
		facAllowed := make(map[string]bool, len(facBuildable))
		for _, k := range facBuildable {
			facAllowed[k] = true
		}
		canQueueAtFac := func(key string) bool {
			return facAllowed[key] && canQueue(key)
		}

		// Pick unit: build an Engineer if friendly facility modules are damaged/collapsed, prioritize a fast
		// scout_buggy while neutral flags exist, early light_tanks, then follow the mastery production cycle.
		var unitKey string
		if len(s.damagedFacilities) > 0 && s.engineerCount == 0 && canQueueAtFac("engineer") {
			unitKey = "engineer"
			s.engineerCount++
		} else if s.scoutCount == 0 && (neutralFlags > 0 || tick < 1200) && canQueueAtFac("scout_buggy") {
			unitKey = "scout_buggy"
			s.scoutCount++
		} else if tick < 900 && s.lightCount < 2 && canQueueAtFac("light_tank") {
			unitKey = "light_tank"
			s.lightCount++
		} else {
			for tries := 0; tries < len(cycle); tries++ {
				cand := cycle[a.prodCursor%len(cycle)]
				a.prodCursor++
				if canQueueAtFac(cand) {
					unitKey = cand
					break
				}
			}
		}
		if unitKey == "" {
			// Fallback to factory's own roster (e.g. Robot Factory when cycle has no robots)
			start := a.prodCursor % len(facBuildable)
			for i := 0; i < len(facBuildable); i++ {
				k := facBuildable[(start+i)%len(facBuildable)]
				if canQueueAtFac(k) {
					unitKey = k
					a.prodCursor++
					break
				}
			}
		}
		if unitKey == "" {
			continue
		}

		// Tight-economy affordability check: avoid stalling on high-draw heavy/artillery units
		// when income is low (e.g. holding only 1 sector with low stored reserve).
		uDef := gd.Units.Units[unitKey]
		draw := unitDraw(unitKey)
		tooHeavyForEcon := (draw > econ.IncomeRate*1.18 && econ.Stored < uDef.Cost*0.45) ||
			(econ.Efficiency < 0.72 && econ.Stored < uDef.Cost*0.35 && uDef.Cost >= 300)
		if tooHeavyForEcon {
			fallbacks := []string{"medium_tank", "light_tank", "rocket_robot", "scout_buggy", "grunt_robot"}
			bestFallback := ""
			for _, fb := range fallbacks {
				if !canQueueAtFac(fb) {
					continue
				}
				fbDef := gd.Units.Units[fb]
				if fbDef.Cost >= uDef.Cost {
					continue
				}
				bestFallback = fb
				fbDraw := unitDraw(fb)
				if econ.IncomeRate >= fbDraw*0.80 || econ.Stored >= fbDef.Cost*0.35 {
					break
				}
			}
			if bestFallback != "" {
				unitKey = bestFallback
				if unitKey == "scout_buggy" {
					s.scoutCount++
				} else if unitKey == "light_tank" {
					s.lightCount++
				}
			}
		}

		cmds = append(cmds, sim.Command{
			Tick:    tick,
			Player:  a.team,
			Kind:    sim.CmdQueueUnit,
			UnitIDs: []uint32{fac.ID},
			Arg:     unitKey,
		})
		if len(fac.BuildQueue) == 0 {
			activeFactories++
			projectedDemand += unitDraw(unitKey)
		}
		queuedThisTick++
	}
	return cmds
}

func (a *AI) planTurrets(
	tick int64,
	s *worldSurvey,
	sectors []sim.SectorSnapshot,
	view sim.View,
	ter *terrain.Terrain,
	mCfg data.BasicAIMasteryConfig,
	econ sim.EconomySnapshot,
) []sim.Command {
	maxTotal := mCfg.MaxTurretsTotal
	if maxTotal <= 0 {
		return nil
	}
	maxPerSec := mCfg.MaxTurretsPerSector
	if maxPerSec <= 0 {
		maxPerSec = 1
	}
	minStored := mCfg.TurretMinStored
	if minStored <= 0 {
		minStored = 300
	}
	minEff := mCfg.TurretMinEfficiency
	if minEff <= 0 {
		minEff = 0.90
	}

	if tick-a.lastTurretTick < 150 {
		return nil
	}
	if len(s.myTurrets) >= maxTotal || s.turretsUnderConstruct > 0 {
		return nil
	}
	surplusReady := (econ.IncomeRate > econ.DemandRate+2.0 || len(s.myFactories) >= 2) && econ.Stored >= minStored*0.60
	if econ.Efficiency < minEff || (econ.Stored < minStored && !surplusReady) {
		return nil
	}

	// Do not build vulnerable 10%-HP turrets if HQ is under immediate close siege.
	if s.myHQ != nil {
		for _, e := range s.enemyUnits {
			if e.Pos.Dist(s.myHQ.Pos) < 130.0 {
				return nil
			}
		}
	}

	enemyRef := vec.V2(float64(ter.Width)*0.5, float64(ter.Height)*0.5)
	if s.enemyHQ != nil {
		enemyRef = s.enemyHQ.Pos
	}

	type anchor struct {
		sectorID int
		pos      vec.Vec2
		priority float64
	}
	var anchors []anchor
	if s.myHQ != nil && s.turretsPerSector[s.myHQ.SectorID] < maxPerSec {
		anchors = append(anchors, anchor{
			sectorID: s.myHQ.SectorID,
			pos:      s.myHQ.Pos,
			priority: -10000.0,
		})
	}
	for _, fac := range s.myFactories {
		if fac.IsHQ || s.turretsPerSector[fac.SectorID] >= maxPerSec {
			continue
		}
		anchors = append(anchors, anchor{
			sectorID: fac.SectorID,
			pos:      fac.Pos,
			priority: fac.Pos.Dist(enemyRef),
		})
	}
	for _, sec := range sectors {
		if sec.Owner != a.team || !sec.HasFlag || s.factorySectorIDs[sec.ID] {
			continue
		}
		if s.turretsPerSector[sec.ID] >= maxPerSec {
			continue
		}
		anchors = append(anchors, anchor{
			sectorID: sec.ID,
			pos:      sec.FlagPos,
			priority: 2000.0 + sec.FlagPos.Dist(enemyRef),
		})
	}

	sort.Slice(anchors, func(i, j int) bool {
		if math.Abs(anchors[i].priority-anchors[j].priority) > 1e-6 {
			return anchors[i].priority < anchors[j].priority
		}
		return anchors[i].sectorID < anchors[j].sectorID
	})

	angles := []float64{0, 0.45, -0.45, 0.90, -0.90, 1.35, -1.35}
	dists := []float64{20.0, 28.0, 36.0, 14.0}
	for _, anc := range anchors {
		fwd := enemyRef.Sub(anc.pos)
		if fwd.LenSq() < 1e-4 {
			fwd = vec.V2(1, 0)
		} else {
			fwd = fwd.Norm()
		}
		baseAng := math.Atan2(fwd.Y, fwd.X)
		for _, dist := range dists {
			for _, dAng := range angles {
				ang := baseAng + dAng
				cand := vec.V2(anc.pos.X+math.Cos(ang)*dist, anc.pos.Y+math.Sin(ang)*dist)
				if ter.SectorAt(cand.X, cand.Y) != anc.sectorID {
					continue
				}
				defKey := "gun_turret"
				if a.profile.Mastery == MasteryVeteran && len(s.myTurrets) >= 1 && econ.Stored >= 540 {
					if _, hasHow := view.GameData().Units.Units["howitzer_turret"]; hasHow {
						defKey = "howitzer_turret"
					}
				}
				if ok, _ := view.CanPlaceDefence(a.team, defKey, cand); ok {
					a.lastTurretTick = tick
					return []sim.Command{{
						Tick:   tick,
						Player: a.team,
						Kind:   sim.CmdBuildDefence,
						Arg:    defKey,
						Target: cand,
					}}
				}
			}
		}
	}
	return nil
}

func (a *AI) planArmyOrders(
	tick int64,
	s *worldSurvey,
	sectors []sim.SectorSnapshot,
	ter *terrain.Terrain,
	gd *data.GameData,
	tickRate int,
	mCfg data.BasicAIMasteryConfig,
	aCfg data.BasicAIAggressionConfig,
) []sim.Command {
	if len(s.myUnits) == 0 && len(s.myEngineers) == 0 {
		return nil
	}

	// 0. Dispatch Engineers to repair/rebuild damaged or collapsed friendly facility modules!
	var engCmds []sim.Command
	if len(s.myEngineers) > 0 && len(s.damagedFacilities) > 0 {
		for i, eng := range s.myEngineers {
			tgt := s.damagedFacilities[i%len(s.damagedFacilities)]
			if eng.Order.Kind != sim.OrderRepair || eng.Order.TargetUnitID != tgt.ID {
				engCmds = append(engCmds, sim.Command{
					Tick:         tick,
					Player:       a.team,
					Kind:         sim.CmdRepair,
					UnitIDs:      []uint32{eng.ID},
					Target:       tgt.Pos,
					TargetUnitID: tgt.ID,
				})
			}
		}
	}
	if len(s.myUnits) == 0 {
		return engCmds
	}

	homeDefR := mCfg.HomeDefenseRadius
	maxCapSquads := aCfg.CaptureMaxSquads
	if maxCapSquads < 0 {
		maxCapSquads = 0
	}

	assigned := make(map[uint32]bool, len(s.myUnits))
	var cmds []sim.Command
	cmds = append(cmds, engCmds...)

	homePos := vec.V2(float64(ter.Width)*0.5, float64(ter.Height)*0.5)
	if s.myHQ != nil {
		homePos = s.myHQ.Pos
	}
	enemyHQPos := vec.V2(float64(ter.Width)*0.5, float64(ter.Height)*0.5)
	if s.enemyHQ != nil {
		enemyHQPos = s.enemyHQ.Pos
		// Never let homeDefenseRadius reach across the midline into the enemy's half on small maps.
		if halfMap := homePos.Dist(enemyHQPos) * 0.42; halfMap > 48.0 && homeDefR > halfMap {
			homeDefR = halfMap
		}
	}

	// 1. Proportional HQ & owned-factory defense
	var hqThreats []*sim.UnitSnapshot
	if s.myHQ != nil {
		for _, e := range s.enemyUnits {
			if e.Pos.Dist(s.myHQ.Pos) < homeDefR {
				hqThreats = append(hqThreats, e)
			}
		}
	}
	if len(hqThreats) > 0 && s.myHQ != nil {
		sort.Slice(hqThreats, func(i, j int) bool {
			di := hqThreats[i].Pos.DistSq(s.myHQ.Pos)
			dj := hqThreats[j].Pos.DistSq(s.myHQ.Pos)
			if math.Abs(di-dj) > 1e-6 {
				return di < dj
			}
			return hqThreats[i].ID < hqThreats[j].ID
		})
		primaryThreat := hqThreats[0]
		hqUrgent := s.myHQ.HP < s.myHQ.MaxHP*0.80 || len(hqThreats) >= 3 || primaryThreat.Pos.Dist(s.myHQ.Pos) < 95.0
		needDefenders := len(hqThreats)*2 + 1
		if hqUrgent {
			needDefenders = len(s.myUnits)
		}
		recallR := 320.0
		if hqUrgent {
			recallR = 540.0
		}

		nearUnits := make([]*sim.UnitSnapshot, len(s.myUnits))
		copy(nearUnits, s.myUnits)
		sort.Slice(nearUnits, func(i, j int) bool {
			di := nearUnits[i].Pos.DistSq(s.myHQ.Pos)
			dj := nearUnits[j].Pos.DistSq(s.myHQ.Pos)
			if math.Abs(di-dj) > 1e-6 {
				return di < dj
			}
			return nearUnits[i].ID < nearUnits[j].ID
		})

		var defenders []uint32
		taken := 0
		for _, u := range nearUnits {
			if taken >= needDefenders {
				break
			}
			if u.Pos.Dist(s.myHQ.Pos) <= recallR || (hqUrgent && u.Order.Kind == sim.OrderNone) {
				assigned[u.ID] = true
				taken++
				if a.needsOrder(u, sim.OrderAttackMove, primaryThreat.Pos, 24.0, tick) {
					defenders = append(defenders, u.ID)
					a.lastOrderTick[u.ID] = tick
				}
			}
		}
		if len(defenders) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdAttackMove,
				UnitIDs: defenders,
				Target:  primaryThreat.Pos,
			})
		}
	}

	// Secondary defense of owned forward factories
	for _, fac := range s.myFactories {
		if fac.IsHQ {
			continue
		}
		var facThreat *sim.UnitSnapshot
		bestD := 115.0
		for _, e := range s.enemyUnits {
			if d := e.Pos.Dist(fac.Pos); d < bestD {
				bestD = d
				facThreat = e
			}
		}
		if facThreat == nil {
			continue
		}
		var localDef []uint32
		for _, u := range s.myUnits {
			if assigned[u.ID] {
				continue
			}
			if u.Pos.Dist(fac.Pos) <= 200.0 {
				assigned[u.ID] = true
				if a.needsOrder(u, sim.OrderAttackMove, facThreat.Pos, 24.0, tick) {
					localDef = append(localDef, u.ID)
					a.lastOrderTick[u.ID] = tick
				}
			}
		}
		if len(localDef) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdAttackMove,
				UnitIDs: localDef,
				Target:  facThreat.Pos,
			})
		}
	}

	// 2. Count sector control & update attack-wave state machine according to Aggression profile
	totalSectors := len(sectors)
	ownedTotal := 0
	totalCapturable := 0
	ownedCapturable := 0
	for _, sec := range sectors {
		if sec.Owner == a.team {
			ownedTotal++
		}
		if !sec.HasFlag {
			continue
		}
		totalCapturable++
		if sec.Owner == a.team {
			ownedCapturable++
		}
	}

	enemyHQDamaged := s.enemyHQ != nil && s.enemyHQ.MaxHP > 0 && s.enemyHQ.HP < s.enemyHQ.MaxHP*0.85
	enemyHQCritical := s.enemyHQ != nil && s.enemyHQ.MaxHP > 0 && s.enemyHQ.HP < s.enemyHQ.MaxHP*0.40
	dominant := totalCapturable > 0 && float64(ownedCapturable)/float64(totalCapturable) >= 0.65

	costScale := 1.0
	if medDef, ok := gd.Units.Units["medium_tank"]; ok && medDef.Cost > 150 {
		costScale = 1.0 + 0.48*((medDef.Cost/150.0)-1.0)
	}

	waveCooldownTicks := int64(math.Round(aCfg.WaveCooldownSec * float64(tickRate)))
	attackVal := aCfg.AttackArmyValue * costScale
	regroupVal := aCfg.RegroupArmyValue * costScale

	switch aCfg.AttackMode {
	case "never":
		// Coward: never initiates offensive waves; only defends owned territory.
		a.attackWaveActive = false
		a.waveTargetSector = -1

	case "sector_by_sector":
		// Calm: structured zone-by-zone waves with recovery cooldowns between pushes.
		if attackVal <= 0 {
			attackVal = 2000
		}
		if regroupVal <= 0 {
			regroupVal = attackVal * 0.45
		}
		if !a.attackWaveActive {
			if s.armyValue >= attackVal && tick-a.lastWaveEndTick >= waveCooldownTicks {
				a.attackWaveActive = true
				a.waveStartTick = tick
				a.waveTargetSector = a.pickNearestUnownedSector(sectors, s, homePos)
			}
		} else {
			// If our zone target flipped to us, conclude this wave and consolidate!
			targetCaptured := false
			if a.waveTargetSector >= 0 {
				for _, sec := range sectors {
					if sec.ID == a.waveTargetSector && sec.Owner == a.team {
						targetCaptured = true
						break
					}
				}
			}
			waveExpired := tick-a.waveStartTick >= 2700 && !enemyHQDamaged
			if targetCaptured || (s.armyValue < regroupVal && !enemyHQCritical) || waveExpired {
				a.attackWaveActive = false
				a.waveTargetSector = -1
				a.lastWaveEndTick = tick
			}
		}

	default: // "relentless"
		if attackVal <= 0 {
			attackVal = 2000
		}
		if regroupVal <= 0 {
			regroupVal = attackVal * 0.45
		}
		if !a.attackWaveActive {
			trigger := attackVal
			if dominant {
				trigger = attackVal * 0.65
			} else if enemyHQDamaged {
				trigger = attackVal * 0.60
			}
			if s.armyValue >= trigger && tick-a.lastWaveEndTick >= waveCooldownTicks {
				a.attackWaveActive = true
				a.waveStartTick = tick
				a.waveFlank = int(a.randUint64() % 3)
				if tick >= 14400 || dominant || enemyHQDamaged {
					a.waveTargetSector = -1
				} else {
					a.waveTargetSector = a.pickWaveStagingSector(sectors, s, homePos, enemyHQPos, ter, costScale)
				}
			}
		} else {
			waveExpired := tick-a.waveStartTick >= 2700 && !enemyHQDamaged && !dominant
			if (s.armyValue < regroupVal || waveExpired) && !enemyHQCritical {
				a.attackWaveActive = false
				a.waveTargetSector = -1
				a.lastWaveEndTick = tick
			}
		}
	}

	// 3. Flag capture squads (respecting maxSectorShare & captureEnemySectors from Aggression)
	maxAllowedSectors := totalSectors
	if aCfg.MaxSectorShare < 0.999 && totalSectors > 0 {
		maxAllowedSectors = int(math.Floor(float64(totalSectors)*aCfg.MaxSectorShare + 1e-6))
		if maxAllowedSectors < 1 {
			maxAllowedSectors = 1
		}
	}

	type capTarget struct {
		sec   sim.SectorSnapshot
		score float64
		need  int
	}
	var targets []capTarget
	if ownedTotal < maxAllowedSectors && maxCapSquads > 0 {
		for _, sec := range sectors {
			if !sec.HasFlag || sec.Owner == a.team {
				continue
			}
			if !aCfg.CaptureEnemySectors && sec.Owner >= 0 {
				continue
			}
			// Coward / limited-share AI restricts expansion to sectors on its own half (closest to its HQ).
			if aCfg.MaxSectorShare <= 0.501 && s.enemyHQ != nil {
				if sec.FlagPos.Dist(homePos) > sec.FlagPos.Dist(enemyHQPos)+1.0 {
					continue
				}
			}
			score := sec.FlagPos.Dist(homePos) + a.sectorJitter[sec.ID]
			if s.powerSectorIDs[sec.ID] {
				score -= 310.0 // Power Stations are the lifeblood of energy flow!
			}
			if s.factorySectorIDs[sec.ID] {
				score -= 240.0
			}
			if s.repairSectorIDs[sec.ID] {
				score -= 130.0
			}
			if s.radarSectorIDs[sec.ID] {
				score -= 110.0
			}
			if sec.Owner < 0 {
				score -= 95.0
			}
			need := 1
			if sec.Owner >= 0 || sec.Contested {
				need = 2
			}
			targets = append(targets, capTarget{sec: sec, score: score, need: need})
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		if math.Abs(targets[i].score-targets[j].score) > 1e-6 {
			return targets[i].score < targets[j].score
		}
		return targets[i].sec.ID < targets[j].sec.ID
	})

	capLimit := maxCapSquads
	if a.attackWaveActive && capLimit > 1 {
		capLimit = 1
	}
	if capLimit > len(targets) {
		capLimit = len(targets)
	}

	for ti := 0; ti < capLimit; ti++ {
		ct := targets[ti]
		flagPos := ct.sec.FlagPos

		var cands []*sim.UnitSnapshot
		for _, u := range s.myUnits {
			if assigned[u.ID] {
				continue
			}
			if u.TypeKey == "artillery" && len(s.myUnits) > 3 {
				continue
			}
			cands = append(cands, u)
		}
		isNeutralUncontested := ct.sec.Owner < 0 && !ct.sec.Contested
		capBonus := func(typeKey string) float64 {
			switch typeKey {
			case "scout_buggy":
				if isNeutralUncontested {
					return 220.0
				}
				return 60.0
			case "light_tank":
				return 120.0
			default:
				return 0.0
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			di := cands[i].Pos.Dist(flagPos) - capBonus(cands[i].TypeKey)
			dj := cands[j].Pos.Dist(flagPos) - capBonus(cands[j].TypeKey)
			if math.Abs(di-dj) > 1e-6 {
				return di < dj
			}
			return cands[i].ID < cands[j].ID
		})

		picked := 0
		var batch []uint32
		for _, u := range cands {
			if picked >= ct.need {
				break
			}
			assigned[u.ID] = true
			picked++
			if a.needsOrder(u, sim.OrderAttackMove, flagPos, 10.0, tick) {
				batch = append(batch, u.ID)
				a.lastOrderTick[u.ID] = tick
			}
		}
		if len(batch) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdAttackMove,
				UnitIDs: batch,
				Target:  flagPos,
			})
		}
	}

	// 4. Main army: push active wave OR gather defensively at staging point
	var remaining []*sim.UnitSnapshot
	for _, u := range s.myUnits {
		if !assigned[u.ID] {
			remaining = append(remaining, u)
		}
	}
	if len(remaining) == 0 {
		return cmds
	}

	if a.attackWaveActive && s.enemyHQ != nil {
		waveGoal := a.resolveWaveGoal(sectors, remaining, enemyHQPos, aCfg.AttackMode == "sector_by_sector")
		var pushAttackMove []uint32
		var directHQ []uint32
		for _, u := range remaining {
			if a.waveTargetSector < 0 && u.Pos.Dist(enemyHQPos) <= 175.0 {
				if u.Order.Kind != sim.OrderAttackUnit || u.Order.TargetUnitID != s.enemyHQ.ID {
					directHQ = append(directHQ, u.ID)
					a.lastOrderTick[u.ID] = tick
				}
				continue
			}
			if a.needsOrder(u, sim.OrderAttackMove, waveGoal, 30.0, tick) {
				pushAttackMove = append(pushAttackMove, u.ID)
				a.lastOrderTick[u.ID] = tick
			}
		}
		if len(directHQ) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:         tick,
				Player:       a.team,
				Kind:         sim.CmdAttack,
				UnitIDs:      directHQ,
				Target:       enemyHQPos,
				TargetUnitID: s.enemyHQ.ID,
			})
		}
		if len(pushAttackMove) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdAttackMove,
				UnitIDs: pushAttackMove,
				Target:  waveGoal,
			})
		}
	} else {
		stagePos := a.stagingPoint(s, homePos, enemyHQPos, ter, aCfg.MaxSectorShare <= 0.501)
		var stageBatch []uint32
		for _, u := range remaining {
			if u.Pos.Dist(stagePos) <= 44.0 && u.Order.Kind == sim.OrderNone {
				continue
			}
			if a.needsOrder(u, sim.OrderAttackMove, stagePos, 32.0, tick) {
				stageBatch = append(stageBatch, u.ID)
				a.lastOrderTick[u.ID] = tick
			}
		}
		if len(stageBatch) > 0 {
			cmds = append(cmds, sim.Command{
				Tick:    tick,
				Player:  a.team,
				Kind:    sim.CmdAttackMove,
				UnitIDs: stageBatch,
				Target:  stagePos,
			})
		}
	}

	return cmds
}

// pickNearestUnownedSector selects the closest unowned capturable zone to homePos for calm
// zone-by-zone pushes (returning -1 when all capturable zones are already owned -> push enemy HQ).
func (a *AI) pickNearestUnownedSector(sectors []sim.SectorSnapshot, s *worldSurvey, homePos vec.Vec2) int {
	bestID := -1
	bestScore := math.Inf(1)
	for _, sec := range sectors {
		if !sec.HasFlag || sec.Owner == a.team {
			continue
		}
		score := sec.FlagPos.Dist(homePos)
		if s.factorySectorIDs[sec.ID] {
			score -= 140.0
		}
		if score < bestScore {
			bestScore = score
			bestID = sec.ID
		}
	}
	return bestID
}

func (a *AI) pickWaveStagingSector(
	sectors []sim.SectorSnapshot,
	s *worldSurvey,
	homePos, enemyHQPos vec.Vec2,
	ter *terrain.Terrain,
	costScale float64,
) int {
	if a.waveFlank == 0 || s.armyValue >= 2700*costScale {
		return -1
	}
	midY := float64(ter.Height) * 0.5
	bestID := -1
	bestScore := math.Inf(1)
	for _, sec := range sectors {
		if !sec.HasFlag || sec.Owner == a.team || !s.factorySectorIDs[sec.ID] {
			continue
		}
		if a.waveFlank == 1 && sec.FlagPos.Y > midY+40 {
			continue
		}
		if a.waveFlank == 2 && sec.FlagPos.Y < midY-40 {
			continue
		}
		score := sec.FlagPos.Dist(enemyHQPos) + sec.FlagPos.Dist(homePos)*0.25
		if score < bestScore {
			bestScore = score
			bestID = sec.ID
		}
	}
	return bestID
}

func (a *AI) resolveWaveGoal(sectors []sim.SectorSnapshot, wave []*sim.UnitSnapshot, enemyHQPos vec.Vec2, stickToSector bool) vec.Vec2 {
	if a.waveTargetSector >= 0 {
		var sec *sim.SectorSnapshot
		for i := range sectors {
			if sectors[i].ID == a.waveTargetSector {
				sec = &sectors[i]
				break
			}
		}
		if sec == nil || sec.Owner == a.team {
			a.waveTargetSector = -1
		} else {
			if stickToSector {
				return sec.FlagPos
			}
			nearCount := 0
			for _, u := range wave {
				if u.Pos.Dist(sec.FlagPos) < 110.0 {
					nearCount++
				}
			}
			if nearCount < 3 {
				return sec.FlagPos
			}
			a.waveTargetSector = -1
		}
	}
	return enemyHQPos
}

func (a *AI) stagingPoint(s *worldSurvey, homePos, enemyHQPos vec.Vec2, ter *terrain.Terrain, stayOwnHalf bool) vec.Vec2 {
	anchor := homePos
	bestDist := homePos.Dist(enemyHQPos)
	for _, fac := range s.myFactories {
		if d := fac.Pos.Dist(enemyHQPos); d < bestDist {
			bestDist = d
			anchor = fac.Pos
		}
	}
	dir := enemyHQPos.Sub(anchor)
	distToEnemy := dir.Len()
	if distToEnemy < 1e-4 {
		dir = vec.V2(1, 0)
	} else {
		dir = dir.Norm()
	}
	fwd := math.Min(85.0, distToEnemy*0.22)
	if stayOwnHalf {
		fwd = math.Min(30.0, distToEnemy*0.12)
	}
	cand := anchor.Add(dir.Scale(fwd))
	// Coward / own-half posture must never stage closer to enemy HQ than to its own HQ.
	if stayOwnHalf && cand.Dist(homePos) > cand.Dist(enemyHQPos)-16.0 {
		cand = homePos.Add(enemyHQPos.Sub(homePos).Norm().Scale(math.Min(36.0, homePos.Dist(enemyHQPos)*0.20)))
	}
	cand.X = vec.Clamp(cand.X, 32, float64(ter.Width-33))
	cand.Y = vec.Clamp(cand.Y, 32, float64(ter.Height-33))
	if ter.SlopeClassAt(cand.X, cand.Y) == terrain.SlopeCliff || ter.HeightAt(cand.X, cand.Y) < ter.WaterLevel {
		cand = anchor.Add(dir.Scale(math.Min(28.0, fwd)))
		cand.X = vec.Clamp(cand.X, 24, float64(ter.Width-25))
		cand.Y = vec.Clamp(cand.Y, 24, float64(ter.Height-25))
	}
	return cand
}

func (a *AI) needsOrder(u *sim.UnitSnapshot, wantKind sim.OrderKind, wantTarget vec.Vec2, tol float64, tick int64) bool {
	if u.Order.Kind == sim.OrderNone {
		return true
	}
	if u.Order.Kind != wantKind {
		return true
	}
	if u.Order.Target.Dist(wantTarget) > tol {
		return true
	}
	if tick-a.lastOrderTick[u.ID] >= 450 && u.Pos.Dist(wantTarget) > tol*2.5 {
		return true
	}
	return false
}
