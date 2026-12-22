package sim

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/capture"
	"github.com/whisk/project-aa/sim/combat"
	"github.com/whisk/project-aa/sim/econ"
	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/path"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// WorldConfig holds deterministic creation parameters for a simulation World.
type WorldConfig struct {
	Seed          int64
	PhysFactory   phys.Factory // nil defaults to box2d.New
	DisableCombat bool         // true in pure Milestone 2 physics proving grounds (push/blast/cliff/water)
}

// Unit represents an entity inside sim.World: a living vehicle/structure, a persistent
// Tier-1/Tier-2 wreck or detached part, a map rock/boulder obstacle, or a fading Tier-3 shard.
// See Kind (EntityKind) for explicit classification.
type Unit struct {
	ID              uint32
	BodyID          phys.BodyID
	Kind            EntityKind
	TypeKey         string
	Team            int // 0 = blue, 1 = red, -1 = neutral/wreck
	Wreck           bool
	Rusty           bool // ancient weathered pre-placed map wreck (deep rust palette vs fresh dark scorch)
	Static          bool
	Indestructible    bool
	UnderConstruction bool
	SectorID          int // associated sector ID for HQ / sector factory (-1 otherwise)
	PartKind          PartKind
	Parts           PartMask // attached modular sub-parts (Hull, TrackLeft, TrackRight, Turret, Gun)
	BreakTier       uint8    // 0 = living vehicle/outcrop, 1 = major wreck/boulder, 2 = medium chunk, 3 = small fading scrap
	ShapeVariant    uint8    // 0..2 for irregular fractured rock shapes / building palettes
	Height          float64  // visual height (used by rocks/boulders/buildings)
	HalfExtents     vec.Vec2 // half-width / half-length for rectangular PartBuilding obstacles
	Polygon         []vec.Vec2 // world-space polygon footprint for static obstacles (exact NavGrid stamping)
	FadeTimer       float64  // > 0 only for Tier-3 small scrap/stone shards; Tier-1 & Tier-2 persist until blasted
	HP              float64
	MaxHP           float64
	Mass            float64
	Radius          float64
	Pos             vec.Vec2
	PrevPos         vec.Vec2
	Z               float64
	PrevZ           float64
	Angle           float64
	PrevAngle       float64
	TurretAngle     float64
	PrevTurretAngle float64
	Pitch           float64
	PrevPitch       float64
	Roll            float64
	PrevRoll        float64
	PitchVel        float64
	RollVel         float64
	SuspZ           float64 // damped spring vertical displacement of sprung hull+turret over tracks
	PrevSuspZ       float64
	SuspVZ          float64
	SuspPitch       float64 // damped spring pitch rock of sprung hull+turret
	PrevSuspPitch   float64
	SuspPitchVel    float64
	SuspRoll        float64 // damped spring roll rock of sprung hull+turret
	PrevSuspRoll    float64
	SuspRollVel     float64
	Scale           float64
	PrevScale       float64
	Recoil          float64
	PrevRecoil      float64
	Recoil2         float64
	PrevRecoil2     float64
	WalkPhase       float64 // continuous deterministic gait phase (radians) for bipedal walkers
	PrevWalkPhase   float64
	WalkBlend       float64 // 0..1 smooth leg-swing amplitude blend
	PrevWalkBlend   float64
	lastFiredTick   int64 // tick of last weapon discharge (breaks forest canopy concealment briefly)
	inCover         bool  // cached per-tick: robot is hugging a nearby cover obstacle
	concealed       bool  // cached per-tick: robot is concealed under tree canopy
	Vel             vec.Vec2
	VZ              float64
	Airborne        bool
	Sinking         bool
	SinkTimer       float64
	WaterDepth      float64

	// Last blast epicenter & cause (used for distance-dependent directional splash on breakup,
	// and ready for Milestone 4 internal ammo cook-off hook)
	lastBlastPos    vec.Vec2
	hasBlastPos     bool
	lastHitDir      vec.Vec2
	lastHitStrength float64
	lastBreakCause  BreakCause
	blastKickTick   int64 // tick of last explosion hit (prevents double-counting dv in inertial bump)

	// Previous grounded slope & velocity for inertial braking/bump and hill-crest suspension cues
	prevGroundPitch float64
	prevGroundRoll  float64
	hasPrevGround   bool

	// Active order, Shift-queued follow-up orders, HPA* path waypoints, and stuck/repath tracking
	order          Order
	orderQueue     []Order
	waypoints      []vec.Vec2
	segStart       vec.Vec2
	pathGoal       vec.Vec2
	hasPathGoal    bool
	pathPending    bool
	repathForced   bool
	inFormation        bool
	cohortSpeedCap     float64 // group speed matching cap (0 = uncapped / solo / Alt+right-click FullSpeed)
	stuckTicks         int
	waitTicks          int
	repathCooldown     int
	unwedgeTicks       int
	unwedgeHeading     float64
	unwedgeBypass      vec.Vec2
	hasUnwedgeBypass   bool
	progressPos        vec.Vec2
	progressWP         vec.Vec2
	progressBestDist   float64
	lastPathTick       int64
	rockPushTicks      int
	rockPushedThisTick bool

	// Combat weapon cooldown, staggered-salvo, targeting, stances, tactical FSM, and zeroing-in state
	fireStance       FireStance
	moveStance       MoveStance
	behavior         UnitBehavior
	guardPos         vec.Vec2
	hasGuardPos      bool
	tacticalGoal     vec.Vec2
	hasTacticalGoal  bool
	tacticalGoalKind UnitBehavior // which tactical state owns tacticalGoal (LOF, Kite, Capture, Yield, Pursue, Return)
	excursionActive  bool         // true after an autonomous idle excursion (so unit returns to guardPos once clear)
	patrolRoute      []vec.Vec2   // looping waypoints for OrderPatrol
	patrolIdx        int          // active leg index inside patrolRoute
	lofProbeCD          int
	kiteProbeCD         int
	yieldTimer          int   // ticks remaining holding yielded position while friendly passes
	combatManeuverPhase uint8    // deterministic offset seed for periodic combat repositioning
	combatManeuverTimer int      // ticks until next periodic combat position evaluation
	combatMoveTarget    vec.Vec2 // active short tactical reposition spot during BehaviorEngaging
	hasCombatMove       bool
	combatMoveSpeedFrac float64 // 0.25..1.00 fraction of max speed scaled by position quality gain
	idleDriveActive     bool  // true while autonomous behavior owns phys drive (preserves manual SetUnitDrive)
	reloadTimer      float64
	deployTimer      float64 // accumulated stopped deploy/setup time (0..WeaponDef.SetupSec)
	salvoLeft        int     // remaining staggered barrels/rockets queued in current burst
	salvoTimer       float64 // seconds until next staggered barrel/rocket fires
	salvoBarrel      int     // next barrel/tube index (0..Salvo-1)
	fallProgress     float64 // 0..1 tipping progress for PartTreeFallen
	prevFallProgress float64
	targetID         uint32
	targetScanCD     int
	inFlightDmg      float64 // transient per-tick expected incoming friendly damage for overkill avoidance
	lastAttackerID   uint32
	lastAttackerTeam int
	lastAttackerPos  vec.Vec2
	lastAttackedTick int64
	turretHoldTimer  float64 // seconds to hold last aim bearing after losing target before lazily recentering
	zeroTargetID    uint32
	zeroShooterPos  vec.Vec2
	zeroTargetPos   vec.Vec2
	zeroShots       int

	// Factory production, facility complex membership, bay door rollout & defence construction state
	FacilityID          int    // owning FacilityComplex ID (0 for HQ, turrets, mobile units)
	FacilityKind        string // cached FacilityComplex.Kind
	Collapsed           bool   // true while destructible facility module is collapsed rubble shell (offline until 100% HP)
	repairTargetID      uint32 // active Engineer repair/rebuild target UnitID for current tick
	buildQueue          []string
	buildSpent          float64
	buildCost           float64
	buildDrawRate       float64
	buildStallTimer     float64 // pauses construction & flow draw while an under-construction defence takes fire
	repeatQueue         bool
	rallyPos            vec.Vec2
	hasRally            bool
	doorOpen            float64
	prevDoorOpen        float64
	doorHoldTimer       float64
	rolloutProgress     float64
	prevRolloutProgress float64
	rolloutOrigin       vec.Vec2

	// Observational anomaly tracking (never affects sim logic or StateHash)
	consecutiveStucks int
	lastAnomalyTick   int64
}

// World owns the authoritative headless simulation state, running deterministically at TickRate (30 Hz).
type World struct {
	tick   int64
	rng    uint64
	ter        *terrain.Terrain
	gd         *data.GameData
	phys       *phys.World
	nav        *terrain.NavGrid
	pathfinder path.Pathfinder
	capture    *capture.Manager
	econ       *econ.Manager

	units          map[uint32]*Unit
	bodyToUnit     map[phys.BodyID]uint32
	order          []uint32 // strictly ascending UnitID order; never iterate Go maps in sim logic
	nextUnitID     uint32
	facilities     []*FacilityComplex       // strictly ascending FacilityComplex.ID order
	facilityByID   map[int]*FacilityComplex // fast lookup by FacilityID
	nextFacilityID int
	hasPowerStations bool
	radarZones     []RadarZoneSnapshot  // refreshed per tick from owned intact Radar complexes
	repairLinks    []RepairLinkSnapshot // refreshed per tick from active Repair Bays & Engineers

	// Per-tick deterministic pointer caches (ascending UnitID order, rebuilt from w.order)
	// eliminating O(N^2) map lookups across static rocks/scrap in steering, LOF, and projectiles.
	trafficActors  []nav.TrafficActor // living vehicles + dynamic pushable boulders
	lofBlockers    []*Unit            // non-scrap, non-alive entities (rocks, buildings, Tier-1/2 wrecks)
	coverObstacles []*Unit            // living static cover obstacles (trees, walls, ruins, buildings)
	hittableUnits  []*Unit            // all non-scrap entities (living + wrecks + obstacles)
	aliveTeam      [2][]*Unit

	pendingGroups  map[uint32]*pendingGroupPath
	nextGroupReqID uint32

	pendingCmds   []Command
	projectiles   []*combat.Projectile
	nextProjID    uint32
	blasts        []BlastEvent
	shots         []ShotEvent
	disableCombat bool
	hasHQs        bool
	hqAlive       [2]bool
	ruleHoldSec   [][2]float64   // per-win-condition continuous hold timers for players 0/1
	winner        int            // -1 ongoing, 0 blue wins, 1 red wins, 2 draw
	onTickHook    func(w *World) // optional deterministic scene script hook (used by sandbox scenes)

	// Observational telemetry/debug state (strictly excluded from sim decisions and StateHash)
	lastProfile      TickProfile
	events           []SimEvent
	alertEvents      []SimEvent
	appliedCmds      []Command
	stats            matchStatsTracker
	tickNavUpdates   int
	tickRepaths      int
	tickHPAFallbacks int
}

// NewWorld creates a deterministic simulation World over ter using cfg.
func NewWorld(ter *terrain.Terrain, gd *data.GameData, cfg WorldConfig) *World {
	factory := cfg.PhysFactory
	if factory == nil {
		factory = box2d.New
	}
	capMgr := capture.NewManager(ter.Meta.Sectors, capture.Config{
		CaptureRadius:  gd.Economy.FlagCaptureRadius,
		CaptureSeconds: gd.Economy.FlagCaptureSeconds,
	})
	startStored, storageCap, _, _ := effectiveEconomyValues(gd, ter)
	econMgr := econ.NewManager(econ.Config{
		NumPlayers:  2,
		StartStored: startStored,
		StorageCap:  storageCap,
	})
	seed := uint64(cfg.Seed)
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	w := &World{
		rng:           seed,
		ter:           ter,
		gd:            gd,
		phys:          phys.NewWorldWithOptions(factory(), ter, gd, false),
		capture:       capMgr,
		econ:          econMgr,
		units:          make(map[uint32]*Unit, 128),
		bodyToUnit:     make(map[phys.BodyID]uint32, 128),
		facilityByID:   make(map[int]*FacilityComplex, 16),
		nextUnitID:     1,
		nextFacilityID: 1,
		nextProjID:     1,
		disableCombat: cfg.DisableCombat,
		winner:        -1,
		stats:         newMatchStatsTracker(),
	}
	w.initBridges()
	w.spawnMapObstacles()
	w.spawnMapStructures()
	w.initNavigation()
	w.refreshDynamicNavCosts()
	// Refine default factory rally points now that NavGrid is initialized
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind == EntityStructure && u.hasRally {
			u.rallyPos = w.defaultRallyPos(u.Pos, u.Radius)
		}
	}
	for _, fc := range w.facilities {
		if fc.IsFactory() && fc.HasRally {
			fc.RallyPos = w.defaultRallyPos(fc.Center(w), 9.0)
		}
	}
	w.rebuildCombatCaches()
	w.rebuildRadarZones()
	return w
}

// Destroy releases underlying physics backend resources.
func (w *World) Destroy() {
	if w != nil && w.phys != nil {
		w.phys.Destroy()
		w.phys = nil
	}
}

// View interface implementation
func (w *World) Tick() int64               { return w.tick }
func (w *World) Terrain() *terrain.Terrain { return w.ter }
func (w *World) GameData() *data.GameData  { return w.gd }
func (w *World) BackendName() string {
	if w.phys == nil {
		return "none"
	}
	return w.phys.BackendName()
}

func (w *World) SectorOwner(sectorID int) int {
	if w.capture == nil {
		return -1
	}
	return w.capture.Owner(sectorID)
}

// HQAlive reports whether player's HQ is currently standing (O(1), zero allocations).
func (w *World) HQAlive(player int) bool {
	if !w.hasHQs || player < 0 || player >= 2 {
		return true
	}
	return w.hqAlive[player]
}

// Winner returns -1 while the match is ongoing, 0 if player 0 (Blue) won, 1 if player 1 (Red) won,
// or 2 on a simultaneous draw.
func (w *World) Winner() int {
	return w.winner
}

// Units returns deterministic read-only snapshots of all living units, wrecks, obstacles, and scrap.
func (w *World) Units() []UnitSnapshot {
	return w.FillUnits(nil)
}

// FillUnits appends deterministic read-only snapshots of all entities into dst (reusing its
// backing capacity to avoid per-frame allocations in the client render loop).
func (w *World) FillUnits(dst []UnitSnapshot) []UnitSnapshot {
	sinkMax := w.gd.Physics.WaterSinkSeconds
	if sinkMax <= 0 {
		sinkMax = 3.0
	}
	if cap(dst) < len(w.order) {
		dst = make([]UnitSnapshot, 0, len(w.order))
	} else {
		dst = dst[:0]
	}
	out := dst
	for _, id := range w.order {
		u := w.units[id]
		var wps []vec.Vec2
		if len(u.waypoints) > 0 {
			wps = append([]vec.Vec2(nil), u.waypoints...)
		}
		var pr []vec.Vec2
		if u.order.Kind == OrderPatrol && len(u.patrolRoute) > 0 {
			pr = append([]vec.Vec2(nil), u.patrolRoute...)
		}
		var oq []Order
		if len(u.orderQueue) > 0 {
			oq = append([]Order(nil), u.orderQueue...)
		}
		var bq []string
		buildProg := 0.0
		buildTimeLeft := 0.0
		repeatQ := u.repeatQueue
		drawRate := u.buildDrawRate
		rallyPos := u.rallyPos
		hasRally := u.hasRally
		facEff := 1.0
		facAlive, facTotal := 0, 0
		uDef := w.gd.Units.Units[u.TypeKey]

		if u.FacilityID > 0 {
			if fc := w.facilityByID[u.FacilityID]; fc != nil {
				facAlive, facTotal, facEff = fc.ModuleCounts(w)
				if fc.IsFactory() {
					if len(fc.BuildQueue) > 0 {
						bq = append([]string(nil), fc.BuildQueue...)
						if itemDef, ok := w.gd.Units.Units[fc.BuildQueue[0]]; ok && itemDef.Cost > 0 {
							buildProg = vec.Clamp(fc.BuildSpent/itemDef.Cost, 0, 1)
							remCost := math.Max(0, itemDef.Cost-fc.BuildSpent)
							rate := fc.BuildDrawRate
							if rate <= 0.05 && facEff > 0 {
								rate = (itemDef.Cost / math.Max(0.5, itemDef.BuildSec)) * facEff
							}
							if rate > 0.05 {
								buildTimeLeft = math.Min(999.0, remCost/rate)
							}
						}
					}
					repeatQ = fc.RepeatQueue
					drawRate = fc.BuildDrawRate
					rallyPos = fc.RallyPos
					hasRally = fc.HasRally
				}
			}
		} else {
			if len(u.buildQueue) > 0 {
				bq = append([]string(nil), u.buildQueue...)
			}
			if u.UnderConstruction && u.buildCost > 0 {
				buildProg = vec.Clamp(u.buildSpent/u.buildCost, 0, 1)
				remCost := math.Max(0, u.buildCost-u.buildSpent)
				rate := u.buildDrawRate
				if rate <= 0.05 {
					rate = u.buildCost / math.Max(0.5, uDef.BuildSec)
				}
				buildTimeLeft = math.Min(999.0, remCost/math.Max(0.05, rate))
			} else if len(u.buildQueue) > 0 {
				if itemDef, ok := w.gd.Units.Units[u.buildQueue[0]]; ok && itemDef.Cost > 0 {
					buildProg = vec.Clamp(u.buildSpent/itemDef.Cost, 0, 1)
					remCost := math.Max(0, itemDef.Cost-u.buildSpent)
					rate := u.buildDrawRate
					if rate <= 0.05 {
						rate = itemDef.Cost / math.Max(0.5, itemDef.BuildSec)
					}
					buildTimeLeft = math.Min(999.0, remCost/math.Max(0.05, rate))
				}
			}
		}
		reloadRem := 0.0
		reloadTot := 0.0
		deployProg := 1.0
		deployTot := 0.0
		if uDef.Weapon != "" {
			if wDef, ok := w.gd.Weapons.Weapons[uDef.Weapon]; ok {
				if wDef.ReloadSec > 0 {
					reloadTot = wDef.ReloadSec
					reloadRem = vec.Clamp(u.reloadTimer, 0, wDef.ReloadSec)
				}
				if wDef.SetupSec > 0 {
					deployTot = wDef.SetupSec
					deployProg = vec.Clamp(u.deployTimer/wDef.SetupSec, 0, 1)
				}
			}
		}
		out = append(out, UnitSnapshot{
			ID:                u.ID,
			Kind:              u.Kind,
			TypeKey:           u.TypeKey,
			Team:              u.Team,
			Wreck:             u.Wreck,
			Rusty:             u.Rusty,
			PartKind:          u.PartKind,
			Parts:             u.Parts,
			BreakTier:         u.BreakTier,
			ShapeVariant:      u.ShapeVariant,
			Height:            u.Height,
			HalfExtents:       u.HalfExtents,
			HP:                u.HP,
			MaxHP:             u.MaxHP,
			Radius:            u.Radius,
			Pos:               u.Pos,
			PrevPos:           u.PrevPos,
			Z:                 u.Z,
			PrevZ:             u.PrevZ,
			Angle:             u.Angle,
			PrevAngle:         u.PrevAngle,
			TurretAngle:       u.TurretAngle,
			PrevTurretAngle:   u.PrevTurretAngle,
			Pitch:             u.Pitch,
			PrevPitch:         u.PrevPitch,
			Roll:              u.Roll,
			PrevRoll:          u.PrevRoll,
			SuspZ:             u.SuspZ,
			PrevSuspZ:         u.PrevSuspZ,
			SuspPitch:         u.SuspPitch,
			PrevSuspPitch:     u.PrevSuspPitch,
			SuspRoll:          u.SuspRoll,
			PrevSuspRoll:      u.PrevSuspRoll,
			Scale:             u.Scale,
			PrevScale:         u.PrevScale,
			Recoil:            u.Recoil,
			PrevRecoil:        u.PrevRecoil,
			Recoil2:           u.Recoil2,
			PrevRecoil2:       u.PrevRecoil2,
			WalkPhase:         u.WalkPhase,
			PrevWalkPhase:     u.PrevWalkPhase,
			WalkBlend:         u.WalkBlend,
			PrevWalkBlend:     u.PrevWalkBlend,
			InCover:           u.inCover,
			Concealed:         u.concealed,
			VZ:                u.VZ,
			Airborne:          u.Airborne,
			Sinking:           u.Sinking,
			SinkProgress:      vec.Clamp(u.SinkTimer/sinkMax, 0, 1),
			WaterDepth:        u.WaterDepth,
			Order:             u.order,
			Behavior:          u.behavior,
			Waypoints:         wps,
			PatrolRoute:       pr,
			OrderQueue:        oq,
			FireStance:        u.fireStance,
			MoveStance:        u.moveStance,
			UnderConstruction: u.UnderConstruction,
			BuildProgress:     buildProg,
			BuildTimeLeftSec:  buildTimeLeft,
			ReloadRemaining:   reloadRem,
			ReloadTotal:       reloadTot,
			DeployProgress:    deployProg,
			DeployTotal:       deployTot,
			FallProgress:      u.fallProgress,
			PrevFallProgress:  u.prevFallProgress,
			IsFactory:           uDef.IsFactory,
			IsHQ:                uDef.IsHQ,
			Indestructible:      u.Indestructible,
			Collapsed:           u.Collapsed,
			FacilityID:          u.FacilityID,
			FacilityKind:        u.FacilityKind,
			FacilityEfficiency:  facEff,
			FacilityAlive:       facAlive,
			FacilityTotal:       facTotal,
			SectorID:            u.SectorID,
			BuildQueue:          bq,
			RepeatQueue:         repeatQ,
			BuildDrawRate:       drawRate,
			RallyPos:            rallyPos,
			HasRally:            hasRally,
			DoorOpen:            u.doorOpen,
			PrevDoorOpen:        u.prevDoorOpen,
			RolloutProgress:     u.rolloutProgress,
			PrevRolloutProgress: u.prevRolloutProgress,
			RolloutOrigin:       u.rolloutOrigin,
		})
	}
	return out
}

// Projectiles returns deterministic read-only snapshots of all in-flight ballistic shells.
func (w *World) Projectiles() []ProjectileSnapshot {
	if len(w.projectiles) == 0 {
		return nil
	}
	out := make([]ProjectileSnapshot, len(w.projectiles))
	for i, p := range w.projectiles {
		out[i] = ProjectileSnapshot{
			ID:          p.ID,
			Kind:        p.Kind,
			WeaponKey:   p.WeaponKey,
			Team:        p.Team,
			StartPos:    p.StartPos,
			Pos:         p.Pos,
			PrevPos:     p.PrevPos,
			Z:           p.Z,
			PrevZ:       p.PrevZ,
			Vel:         p.Vel,
			VZ:          p.VZ,
			BlastRadius: p.BlastRadius,
		}
	}
	return out
}

// RecentBlasts returns recent blast events (kept for ~0.55 s for visual shockwave rings).
func (w *World) RecentBlasts() []BlastEvent {
	out := make([]BlastEvent, len(w.blasts))
	copy(out, w.blasts)
	return out
}

// RecentShots returns recent weapon firing events (kept for ~0.25 s for muzzle flashes & smoke).
func (w *World) RecentShots() []ShotEvent {
	out := make([]ShotEvent, len(w.shots))
	copy(out, w.shots)
	return out
}

// UnitCount returns the number of living vehicles/structures and vehicle wreck/debris pieces
// (excluding map rocks, boulders, and stone gravel).
func (w *World) UnitCount() (living, wrecks int) {
	for _, id := range w.order {
		u := w.units[id]
		switch u.Kind {
		case EntityVehicle, EntityStructure:
			living++
		case EntityWreck:
			wrecks++
		case EntityScrap:
			if !u.PartKind.IsRockPart() {
				wrecks++
			}
		}
	}
	return living, wrecks
}

// Enqueue schedules a Command to be applied deterministically at the start of the next Step.
func (w *World) Enqueue(cmd Command) {
	w.pendingCmds = append(w.pendingCmds, cmd)
}

// SpawnUnit adds an intact multi-part vehicle (or pre-placed Tier-1 wreck hull) to the world.
func (w *World) SpawnUnit(typeKey string, team int, pos vec.Vec2, angle float64, wreck bool) uint32 {
	uDef, ok := w.gd.Units.Units[typeKey]
	if !ok {
		typeKey = "light_tank"
		uDef = w.gd.Units.Units[typeKey]
	}

	margin := uDef.Radius + 2.0
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	mass := uDef.Mass
	fric := 0.55
	hp := uDef.HP
	maxHP := uDef.HP
	entKind := EntityVehicle
	if uDef.Static {
		entKind = EntityStructure
	}
	partKind := PartAssembled
	parts := MaskAllTankParts
	tier := uint8(0)
	if wreck {
		team = -1
		entKind = EntityWreck
		mass *= w.gd.Physics.WreckMassFactor
		fric = 1.05
		maxHP = uDef.HP * 0.65
		hp = maxHP
		partKind = PartWreckHull
		parts = MaskHull | MaskTrackLeft | MaskTrackRight
		tier = 1
	}

	wadeDepth := uDef.WadeDepth
	if wreck {
		wadeDepth = 0
	}
	maxAccel := uDef.Accel
	if maxAccel <= 0 {
		maxAccel = math.Max(2.5, uDef.Speed*1.1)
	}
	maxBrake := uDef.Brake
	if maxBrake <= 0 {
		maxBrake = math.Max(9.0, maxAccel*1.8)
	}
	turnRate := uDef.TurnRate
	if turnRate <= 0 {
		turnRate = 2.6
	}
	bodyShape := phys.ShapeBox
	bodyHeight := 0.0
	bodyMaxSlope := w.gd.Physics.MaxSlopeFor(uDef.EffectiveLocomotion())
	if uDef.IsFoot() || uDef.Robot {
		bodyShape = phys.ShapeCircle
		bodyHeight = 1.95
		if typeKey == "rocket_robot" {
			bodyHeight = 2.15
		}
	}
	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:          uDef.Static && !wreck,
		Shape:           bodyShape,
		Radius:          uDef.Radius,
		BodyHeight:      bodyHeight,
		Mass:            mass,
		Friction:        fric,
		Restitution:     0.06,
		SizeClass:       uDef.Class,
		Pos:             pos,
		Angle:           angle,
		MaxSpeed:        uDef.Speed,
		MaxReverseSpeed: uDef.EffectiveReverseSpeed(),
		MaxAccel:        maxAccel,
		MaxBrake:        maxBrake,
		TurnRate:        turnRate,
		Wheeled:         uDef.IsWheeled(),
		Foot:            (uDef.IsFoot() || uDef.Robot) && !wreck,
		MaxSlope:        bodyMaxSlope,
		WadeDepth:       wadeDepth,
		GroundContact:   uDef.EffectiveGroundContact(w.gd.Physics),
		BumpHandling:    uDef.EffectiveBumpHandling(w.gd.Physics),
	})
	st, _ := w.phys.Body(bodyID)

	initFireStance := FireAtWill
	if uDef.ManualFireOnly {
		initFireStance = HoldFire
	}
	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:                  id,
		BodyID:              bodyID,
		Kind:                entKind,
		TypeKey:             typeKey,
		Team:                team,
		Wreck:               wreck,
		Static:              uDef.Static && !wreck,
		PartKind:            partKind,
		Parts:               parts,
		BreakTier:           tier,
		HP:                  hp,
		MaxHP:               maxHP,
		Mass:                mass,
		Radius:              uDef.Radius,
		Pos:                 st.Pos,
		PrevPos:             st.Pos,
		Z:                   st.Z,
		PrevZ:               st.Z,
		Angle:               st.Angle,
		PrevAngle:           st.Angle,
		TurretAngle:         st.Angle,
		PrevTurretAngle:     st.Angle,
		Scale:               1.0,
		PrevScale:           1.0,
		fireStance:          initFireStance,
		moveStance:          MoveManeuver,
		behavior:            BehaviorIdle,
		guardPos:            st.Pos,
		hasGuardPos:         true,
		combatManeuverPhase: uint8(id % 4),
		combatManeuverTimer: 24 + int((id*17)%30),
		lastAttackedTick:    -10000,
		lastFiredTick:       -10000,
		rolloutProgress:     1.0,
		prevRolloutProgress: 1.0,
	}
	w.registerUnit(u)
	return id
}

// SetUnitDrive applies forward drive speed and desired heading to a living mobile unit.
func (w *World) SetUnitDrive(unitID uint32, speed, heading float64) {
	u, ok := w.units[unitID]
	if !ok || !u.Kind.IsVehicle() {
		return
	}
	w.phys.SetDrive(u.BodyID, speed, heading)
}

// ClearUnitDrive stops active drive forces on a unit.
func (w *World) ClearUnitDrive(unitID uint32) {
	if u, ok := w.units[unitID]; ok {
		w.phys.ClearDrive(u.BodyID)
	}
}

// Explode triggers a physical blast with distance falloff, terrain occlusion, airborne lift, and damage.
// Blasts on/in water have damped horizontal impulse & damage and emit a water plume/splash event.
func (w *World) Explode(pos vec.Vec2, radius, maxImpulse, upwardRatio, maxDamage float64) {
	bedZ := w.ter.HeightAt(pos.X, pos.Y)
	inWater := bedZ < w.ter.WaterLevel-0.05
	blastZ := bedZ + 0.8
	if inWater {
		blastZ = w.ter.WaterLevel + 0.15
		maxImpulse *= 0.65
		maxDamage *= 0.72
		upwardRatio *= 1.15
	}
	seed := w.nextRand()
	hits := w.phys.Explode(pos, blastZ, radius, maxImpulse, upwardRatio, maxDamage, seed)
	w.blasts = append(w.blasts, BlastEvent{
		Tick:    w.tick,
		Pos:     pos,
		Z:       blastZ,
		Radius:  radius,
		InWater: inWater,
	})
	for _, h := range hits {
		if uid, ok := w.bodyToUnit[h.ID]; ok {
			if u, exists := w.units[uid]; exists && !u.Indestructible {
				w.applyStructureOrUnitDamage(u, h.Damage)
				u.lastBlastPos = pos
				u.hasBlastPos = true
				u.lastBreakCause = BreakExternalBlast
				dir := u.Pos.Sub(pos)
				if dir.LenSq() > 1e-6 {
					u.lastHitDir = dir.Norm()
				} else {
					u.lastHitDir = vec.FromAngle(w.randUnit() * 2 * math.Pi)
				}
				strength := vec.Clamp(1.0-h.Distance/math.Max(1, radius), 0.15, 1.0)
				u.lastHitStrength = strength
				u.blastKickTick = w.tick
				w.kickBlastSuspension(u, strength)
			}
		}
	}
	// Also apply blast damage to non-rigid static foliage (PartBush/PartReeds have BodyID == 0 so vehicles drive through smoothly).
	for _, id := range w.order {
		u := w.units[id]
		if u == nil || (u.PartKind != PartBush && u.PartKind != PartReeds) || u.HP <= 0 || u.Indestructible {
			continue
		}
		d := u.Pos.Dist(pos)
		if d <= radius+u.Radius {
			falloff := vec.Clamp(1.0-d/math.Max(1, radius+u.Radius), 0.15, 1.0)
			u.HP -= maxDamage * falloff
			u.lastBlastPos = pos
			u.hasBlastPos = true
			u.lastBreakCause = BreakExternalBlast
		}
	}
	// Also damage any intact 3D bridge segments inside the blast radius.
	w.DamageBridgeAt(pos, radius, maxDamage)
}

// ClearUnits removes all dynamic units, wrecks, detached parts, loose boulders, and scrap shards,
// while preserving anchored static map rock outcrops.
func (w *World) ClearUnits() {
	var toDel []uint32
	for _, id := range w.order {
		if !w.units[id].Static {
			toDel = append(toDel, id)
		}
	}
	for _, id := range toDel {
		w.removeUnit(id)
	}
	w.blasts = w.blasts[:0]
	w.shots = w.shots[:0]
	w.projectiles = w.projectiles[:0]
}

// Step advances the simulation by exactly one fixed tick (1 / TickRate seconds).
func (w *World) Step() {
	tStepStart := time.Now()
	w.tickNavUpdates = 0
	w.tickRepaths = 0
	w.tickHPAFallbacks = 0
	dt := 1.0 / float64(w.gd.Physics.TickRate)

	// 1. Snapshot previous-tick poses for smooth 60+ fps render interpolation
	for _, id := range w.order {
		u := w.units[id]
		u.PrevPos = u.Pos
		u.PrevZ = u.Z
		u.PrevAngle = u.Angle
		u.PrevTurretAngle = u.TurretAngle
		u.PrevPitch = u.Pitch
		u.PrevRoll = u.Roll
		u.PrevSuspZ = u.SuspZ
		u.PrevSuspPitch = u.SuspPitch
		u.PrevSuspRoll = u.SuspRoll
		u.PrevScale = u.Scale
		u.PrevRecoil = u.Recoil
		u.PrevRecoil2 = u.Recoil2
		u.PrevWalkPhase = u.WalkPhase
		u.PrevWalkBlend = u.WalkBlend
		u.prevDoorOpen = u.doorOpen
		u.prevRolloutProgress = u.rolloutProgress
		u.prevFallProgress = u.fallProgress
		if u.rolloutProgress < 1.0 {
			u.rolloutProgress = math.Min(1.0, u.rolloutProgress+dt/0.65)
		}
	}
	for _, p := range w.projectiles {
		p.PrevPos = p.Pos
		p.PrevZ = p.Z
	}

	// 2. Apply queued commands deterministically at tick start
	w.applyCommands()

	// 3. Optional deterministic scene hook (used by sandbox scenarios)
	if w.onTickHook != nil {
		w.onTickHook(w)
	}

	// 3b. Budgeted HPA* pathfinding, tactical behavior FSM, and unified locomotion for vehicles
	tPath := time.Now()
	w.rebuildTrafficCache()
	w.rebuildCombatCaches()
	w.rebuildRadarZones()
	w.stepPathfindingAndSteering()
	pathUS := time.Since(tPath).Microseconds()

	// 3c. Crushable static obstacles (L/XL crushing trees & fences; XL crushing walls)
	w.stepObstacleCrushing()

	// 4. Advance hybrid 2D+vertical physics
	tPhys := time.Now()
	w.phys.StepTick()
	physUS := time.Since(tPhys).Microseconds()

	// 5. Sync physics poses, update 3D debris tumble, suspension bobbing, and water/Tier-3 lifecycle
	var toRemove []uint32
	var tier3IDs []uint32
	var wreckIDs []uint32
	for _, id := range w.order {
		u := w.units[id]
		if u.Static {
			continue
		}
		if u.PartKind == PartTreeFallen {
			if u.fallProgress < 1.0 {
				u.fallProgress = math.Min(1.0, u.fallProgress+dt/0.65)
			}
			u.FadeTimer -= dt
			const shrinkWindow = 4.0
			if u.FadeTimer <= 0 {
				toRemove = append(toRemove, id)
			} else if u.FadeTimer < shrinkWindow {
				u.Scale = vec.Clamp(u.FadeTimer/shrinkWindow, 0.02, 1.0)
			}
			continue
		}
		st, ok := w.phys.Body(u.BodyID)
		if !ok {
			if u.Kind.IsAlive() {
				w.emitEvent(SeverityError, "missing_phys_body", u.Team, u.ID, u.Pos,
					fmt.Sprintf("live %s lost its physics body %d", u.TypeKey, u.BodyID))
			}
			toRemove = append(toRemove, id)
			continue
		}
		wasAirborne := u.Airborne
		prevVel := u.Vel
		u.Pos = st.Pos
		u.Z = st.Z
		u.Angle = st.Angle
		if !u.Kind.IsAlive() {
			u.TurretAngle = st.Angle
		}
		u.Vel = st.Vel
		u.VZ = st.VZ
		u.Airborne = st.Airborne
		u.Sinking = st.Sinking
		u.SinkTimer = st.SinkTimer
		u.WaterDepth = st.WaterDepth

		stepDebrisTumble(u, wasAirborne, dt)
		w.stepUnitSuspension(u, prevVel, dt)
		if u.Kind.IsVehicle() && w.gd.Units.Units[u.TypeKey].Robot {
			spd := u.Vel.Len()
			if !u.Airborne && !u.Sinking && spd > 0.35 {
				u.WalkPhase += spd * dt * 2.15
				u.WalkBlend = math.Min(1.0, u.WalkBlend+dt*6.5)
			} else {
				u.WalkBlend = math.Max(0.0, u.WalkBlend-dt*7.5)
			}
		}

		if !u.Airborne && u.Kind.IsAlive() && u.HP > 0 {
			if surf := w.ter.SurfaceAt(u.Pos.X, u.Pos.Y); surf.DPS > 0 {
				u.HP -= surf.DPS * dt
				if u.HP <= 0 {
					u.HP = 0
					u.lastBreakCause = BreakImpact
				}
			}
		}

		if st.Sunk && u.Kind.IsVehicle() {
			// Over-depth flooded vehicle stalls into a submerged dead wreck resting on the riverbed
			w.drownUnit(id)
			continue
		}

		// Track Tier-1/2 vehicle wrecks & detached parts for extreme late-game high-water capping
		if u.Kind == EntityWreck && !u.PartKind.IsRockPart() {
			wreckIDs = append(wreckIDs, id)
		}

		// Tier-3 scrap shards (and any oldest excess vehicle wrecks flagged past the high-water cap)
		// gradually shrink & disappear cleanly over shrinkWindow seconds.
		if u.Kind.IsScrap() || u.FadeTimer > 0 {
			if u.Kind.IsScrap() {
				tier3IDs = append(tier3IDs, id)
			}
			u.FadeTimer -= dt
			const shrinkWindow = 4.0
			if u.FadeTimer <= 0 {
				toRemove = append(toRemove, id)
			} else if u.FadeTimer < shrinkWindow {
				u.Scale = vec.Clamp(u.FadeTimer/shrinkWindow, 0.02, 1.0)
			}
		}
	}

	// Keep extreme blast-spam sandboxes smooth by gently accelerating fade on oldest excess Tier-3 shards
	const maxTier3Shards = 220
	if len(tier3IDs) > maxTier3Shards {
		excess := len(tier3IDs) - maxTier3Shards
		for i := 0; i < excess; i++ {
			if u := w.units[tier3IDs[i]]; u != nil && u.FadeTimer > 2.5 {
				u.FadeTimer = 2.5
			}
		}
	}

	// Keep 15-30 minute full-map matches bounded smoothly: Tier-1/2 wrecks persist normally,
	// and only once total vehicle wrecks/parts exceed 220 do the oldest excess gently fade over 4s.
	const maxVehicleWrecks = 220
	if len(wreckIDs) > maxVehicleWrecks {
		excess := len(wreckIDs) - maxVehicleWrecks
		for i := 0; i < excess; i++ {
			if u := w.units[wreckIDs[i]]; u != nil && u.FadeTimer <= 0 {
				u.FadeTimer = 4.0
			}
		}
	}

	// 5b. Record water-entry plunge splashes as visual water splash events
	for _, sp := range w.phys.LastSplashes() {
		if sp.Speed >= 2.8 {
			w.blasts = append(w.blasts, BlastEvent{
				Tick:       w.tick,
				Pos:        sp.Pos,
				Z:          w.ter.WaterLevel,
				Radius:     vec.Clamp(sp.Radius*1.45+sp.Speed*0.32, 2.4, 9.0),
				InWater:    true,
				SplashOnly: true,
			})
		}
	}

	// 6. Landing impact damage & suspension compression on touchdown
	w.applyLandingImpacts()

	// 7. Tank-vs-rock glacis sweeping & crushing, plus ramming/overrun contact damage
	w.stepTankRockContacts(dt)
	w.applyContactDamage()

	// 7b. Turret aiming, nearest-target auto-targeting, ballistic firing & projectile impacts
	tCombat := time.Now()
	w.rebuildCombatCaches()
	w.stepCombat(dt)
	combatUS := time.Since(tCombat).Microseconds()

	// 7c. Abandoned vehicle claims, repair bays, flag capture, flow economy, factory production & turret building
	tEcon := time.Now()
	w.stepAbandonedVehicleClaims()
	w.stepRepairFacilities(dt)
	w.stepCaptureAndEconomy(dt)
	econUS := time.Since(tEcon).Microseconds()

	// 8. Progressive multi-stage breakup on HP <= 0 (facility complex modules collapse to repairable shells)
	var toBreak []uint32
	for _, id := range w.order {
		u := w.units[id]
		if u.Indestructible {
			u.HP = u.MaxHP
			continue
		}
		if u.Kind == EntityStructure && u.FacilityID > 0 {
			if u.HP <= 0 {
				if !u.Collapsed {
					w.collapseFacilityModule(u)
				} else {
					u.HP = 0
				}
			}
			continue
		}
		if u.HP > 0 {
			continue
		}
		if u.Sinking {
			toRemove = append(toRemove, id)
		} else if !u.Kind.IsScrap() {
			toBreak = append(toBreak, id)
		} else {
			// Tier-3 scrap already at smallest size: accelerate fade if blasted directly
			if u.FadeTimer > 1.2 {
				u.FadeTimer = 1.2
			}
		}
	}
	for _, id := range toBreak {
		if u := w.units[id]; u != nil {
			w.breakApart(id, u.lastBreakCause)
		}
	}
	for _, id := range toRemove {
		w.removeUnit(id)
	}

	// 8b. Evaluate map win conditions (HQ destruction by default, or per-map rules)
	w.updateMatchWinner(dt)

	// 8c. Observational 5-second timeline sampling for post-match graphs (excluded from StateHash)
	w.sampleMatchStatsIfDue()

	// 9. Expire old blast flash events (> 0.6 s old)
	keep := w.blasts[:0]
	for _, be := range w.blasts {
		if w.tick-be.Tick <= int64(w.gd.Physics.TickRate*6/10) {
			keep = append(keep, be)
		}
	}
	w.blasts = keep

	// 9b. Observational anomaly checks & per-tick profiling (never affects StateHash)
	w.checkStepAnomalies()
	living, wrecks := w.UnitCount()
	w.lastProfile = TickProfile{
		Tick:         w.tick,
		TotalUS:      time.Since(tStepStart).Microseconds(),
		PathUS:       pathUS,
		PhysUS:       physUS,
		CombatUS:     combatUS,
		EconUS:       econUS,
		NavUpdates:   w.tickNavUpdates,
		Repaths:      w.tickRepaths,
		HPAFallbacks: w.tickHPAFallbacks,
		LivingUnits:  living,
		Wrecks:       wrecks,
		Projectiles:  len(w.projectiles),
	}

	w.tick++
}

// rebuildTrafficCache builds a compact ascending-ID slice of living vehicles, dynamic
// boulders/stone chunks, and persistent blocking wrecks for zero-alloc local avoidance in sim/nav.
func (w *World) rebuildTrafficCache() {
	w.trafficActors = w.trafficActors[:0]
	for _, id := range w.order {
		u := w.units[id]
		isVeh := u.Kind.IsVehicle()
		isBoulder := (u.PartKind == PartBoulder || u.PartKind == PartRockMedium) && !u.Static
		isWreck := u.Kind == EntityWreck && !u.Static && u.Radius >= 0.85
		if !isVeh && !isBoulder && !isWreck {
			continue
		}
		var nextWP vec.Vec2
		hasNext := u.order.Kind != OrderNone && len(u.waypoints) > 0
		if hasNext {
			nextWP = u.waypoints[0]
		}
		stationary := (u.order.Kind == OrderNone && !u.hasTacticalGoal) || u.Vel.LenSq() < 0.64
		w.trafficActors = append(w.trafficActors, nav.TrafficActor{
			ID:         u.ID,
			Team:       u.Team,
			Pos:        u.Pos,
			Vel:        u.Vel,
			NextWP:     nextWP,
			Radius:     u.Radius,
			Mass:       u.Mass,
			IsVehicle:  isVeh,
			IsBoulder:  isBoulder,
			IsWreck:    isWreck,
			Stationary: stationary,
			HasNextWP:  hasNext,
		})
	}
}

// rebuildCombatCaches builds compact ascending-ID pointer slices for targeting, LOF ray checks,
// and swept projectile collision tests without scanning unrelated rocks/scrap via map lookups.
func (w *World) rebuildCombatCaches() {
	w.lofBlockers = w.lofBlockers[:0]
	w.coverObstacles = w.coverObstacles[:0]
	w.hittableUnits = w.hittableUnits[:0]
	w.aliveTeam[0] = w.aliveTeam[0][:0]
	w.aliveTeam[1] = w.aliveTeam[1][:0]
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind.IsScrap() || !u.PartKind.BlocksShells() {
			continue
		}
		w.hittableUnits = append(w.hittableUnits, u)
		if u.Kind.IsAlive() {
			if u.HP > 0 && !u.Indestructible && (u.Team == 0 || u.Team == 1) {
				if !u.Collapsed || u.HP >= u.MaxHP*0.05 {
					w.aliveTeam[u.Team] = append(w.aliveTeam[u.Team], u)
				}
			}
		} else {
			w.lofBlockers = append(w.lofBlockers, u)
			if u.Static && (u.PartKind == PartTree || u.PartKind == PartWall || u.PartKind == PartRuin || u.PartKind == PartBuilding) {
				w.coverObstacles = append(w.coverObstacles, u)
			}
		}
	}
	// Refresh cached per-tick cover & forest concealment flags for living robots
	for _, teamSlice := range w.aliveTeam {
		for _, u := range teamSlice {
			if u.Kind.IsVehicle() && w.gd.Units.Units[u.TypeKey].Robot {
				u.inCover = w.robotHasAnyCover(u)
				u.concealed = w.isRobotConcealed(u)
			} else {
				u.inCover = false
				u.concealed = false
			}
		}
	}
}

func (w *World) applyLandingImpacts() {
	for _, le := range w.phys.LastLandings() {
		uid, ok := w.bodyToUnit[le.ID]
		if !ok {
			continue
		}
		u, exists := w.units[uid]
		if !exists || u.Kind.IsScrap() {
			continue
		}
		w.kickLandingSuspension(u, le.ImpactSpeed)
		safeSpd := 12.0
		scaleDmg := 6.5
		if u.Wreck {
			safeSpd = 22.0
			scaleDmg = 3.5
		}
		if le.ImpactSpeed <= safeSpd {
			continue
		}
		u.HP -= (le.ImpactSpeed - safeSpd) * scaleDmg
		if u.lastHitStrength < 0.3 {
			u.lastHitStrength = 0.35
			u.lastHitDir = vec.FromAngle(u.Angle)
		}
	}
}

// stepTankRockContacts prevents Battle/Assault tanks from unrealistically rolling loose boulders
// dead-center across the map: frontal pushing smoothly sweeps rocks off the angled glacis to the
// clearer side, while pinned boulders and smaller fractured rock chunks crush into smaller debris.
func (w *World) stepTankRockContacts(dt float64) {
	contacts := w.phys.LastContacts()
	if len(contacts) > 0 {
		type pairKey struct{ a, b phys.BodyID }
		type pairRec struct {
			a, b   phys.BodyID
			relSpd float64
		}
		idxByPair := make(map[pairKey]int, len(contacts))
		merged := make([]pairRec, 0, len(contacts))
		for _, ce := range contacts {
			k := pairKey{ce.A, ce.B}
			if idx, exists := idxByPair[k]; exists {
				if ce.RelativeSpeed > merged[idx].relSpd {
					merged[idx].relSpd = ce.RelativeSpeed
				}
			} else {
				idxByPair[k] = len(merged)
				merged = append(merged, pairRec{a: ce.A, b: ce.B, relSpd: ce.RelativeSpeed})
			}
		}

		for _, rec := range merged {
			uidA, okA := w.bodyToUnit[rec.a]
			uidB, okB := w.bodyToUnit[rec.b]
			if !okA || !okB {
				continue
			}
			uA := w.units[uidA]
			uB := w.units[uidB]
			if uA == nil || uB == nil {
				continue
			}
			var tank, rock *Unit
			if uA.Kind.IsVehicle() && !uB.Static && (uB.PartKind == PartBoulder || uB.PartKind == PartRockMedium) {
				tank, rock = uA, uB
			} else if uB.Kind.IsVehicle() && !uA.Static && (uA.PartKind == PartBoulder || uA.PartKind == PartRockMedium) {
				tank, rock = uB, uA
			} else {
				continue
			}
			if tank.Airborne || tank.Sinking || rock.Airborne {
				continue
			}
			st, ok := w.phys.Body(tank.BodyID)
			if !ok {
				continue
			}
			fwd := vec.FromAngle(tank.Angle)
			right := fwd.Perp()
			rel := rock.Pos.Sub(tank.Pos)
			ahead := rel.Dot(fwd)
			lat := rel.Dot(right)
			pushingFwd := ahead > 0.05 && ((st.HasDrive && st.DriveSpeed > 0.5) || tank.Vel.Dot(fwd) > 1.5)
			if !pushingFwd {
				continue
			}

			// Heavy pushers (Battle tank, Assault tank, and heavier; mass >= 35) sweep or crush rocks.
			// Lighter vehicles (scout buggy, light tank) only gently deflect small fractured chunks.
			isHeavyPusher := tank.Mass >= 35.0
			if !isHeavyPusher && rock.PartKind != PartRockMedium {
				continue
			}

			rock.rockPushedThisTick = true
			rock.rockPushTicks++

			// Choose deterministic lateral sweep side toward the rock's existing offset or clearer side.
			clrR, clrL := 6.0, 6.0
			if w.nav != nil {
				probeR := rock.Pos.Add(right.Scale(rock.Radius + 1.8))
				probeL := rock.Pos.Sub(right.Scale(rock.Radius + 1.8))
				rcx, rcy := w.nav.WorldToCell(probeR)
				lcx, lcy := w.nav.WorldToCell(probeL)
				clrR = float64(w.nav.Clearance[0][rcy*w.nav.Cols+rcx])
				clrL = float64(w.nav.Clearance[0][lcy*w.nav.Cols+lcx])
			}
			side := 1.0
			if lat > 0.14 {
				side = 1.0
				if clrR < 1.2 && clrL > clrR+1.8 && lat < tank.Radius*0.55 {
					side = -1.0
				}
			} else if lat < -0.14 {
				side = -1.0
				if clrL < 1.2 && clrR > clrL+1.8 && -lat < tank.Radius*0.55 {
					side = 1.0
				}
			} else if math.Abs(clrR-clrL) > 0.5 {
				if clrL > clrR {
					side = -1.0
				}
			} else if (tank.ID^rock.ID)&1 == 1 {
				side = -1.0
			}

			// Glacis lateral sweep after initial 9-tick (~0.30s) shove so the impact feels weighty
			// (~4-9u forward push) while rocks deflect cleanly off the front corner instead of
			// rolling dead-center in front of the tank across the map.
			if rock.rockPushTicks >= 9 {
				ramp := vec.Clamp(float64(rock.rockPushTicks-8)/10.0, 0.25, 1.0)
				massRatio := vec.Clamp(tank.Mass/math.Max(18.0, rock.Mass), 0.65, 1.55)
				targetLatSpd := (3.8 + 3.0*ramp) * massRatio
				if !isHeavyPusher {
					targetLatSpd *= 0.65
				}
				vLat := rock.Vel.Dot(right) * side
				if vLat < targetLatSpd {
					dvLat := math.Min(targetLatSpd-vLat, 1.8)
					w.phys.ApplyBodyImpulse(rock.BodyID, right.Scale(side*rock.Mass*dvLat))
					if rst, rok := w.phys.Body(rock.BodyID); rok {
						rock.Vel = rst.Vel
					}
				}
			}

			if !isHeavyPusher {
				continue
			}

			// Crushing damage: fractured medium chunks crumble quickly; loose boulders shatter
			// when pinned against static obstacles/chokes or continuously ground head-on.
			if rock.PartKind == PartRockMedium {
				dmg := 240.0 * (tank.Mass / 52.0) * dt
				if rec.relSpd >= 3.5 && rock.rockPushTicks <= 3 {
					dmg += (rec.relSpd - 2.5) * (tank.Mass / 45.0) * 18.0
				}
				rock.HP -= dmg
				rock.lastBreakCause = BreakImpact
				rock.lastHitDir = fwd
				rock.lastHitStrength = 0.45
			} else {
				// PartBoulder
				if rec.relSpd >= 5.5 && rock.rockPushTicks <= 3 {
					rock.HP -= (rec.relSpd - 4.5) * (tank.Mass / 52.0) * 14.0
					rock.lastBreakCause = BreakImpact
					rock.lastHitDir = fwd
					rock.lastHitStrength = 0.45
				}
				pinned := rock.rockPushTicks >= 12 && math.Abs(rock.Vel.Dot(right)) < 2.2 && rock.Vel.Len() < 3.8
				prolonged := rock.rockPushTicks >= 30
				if pinned || prolonged {
					rock.HP -= 190.0 * (tank.Mass / 52.0) * dt
					rock.lastBreakCause = BreakImpact
					rock.lastHitDir = fwd
					rock.lastHitStrength = 0.45
				}
			}
		}
	}

	for _, id := range w.order {
		u := w.units[id]
		if u.Static || (u.PartKind != PartBoulder && u.PartKind != PartRockMedium) {
			continue
		}
		if u.rockPushedThisTick {
			u.rockPushedThisTick = false
		} else if u.rockPushTicks > 0 {
			u.rockPushTicks -= 2
			if u.rockPushTicks < 0 {
				u.rockPushTicks = 0
			}
		}
	}
}

func (w *World) applyContactDamage() {
	overrunRatio := w.gd.Physics.OverrunMassRatio
	if overrunRatio <= 1.0 {
		overrunRatio = 4.0
	}
	for _, ce := range w.phys.LastContacts() {
		if ce.RelativeSpeed < 3.5 {
			continue
		}
		uidA, okA := w.bodyToUnit[ce.A]
		uidB, okB := w.bodyToUnit[ce.B]
		if !okA || !okB {
			continue
		}
		uA := w.units[uidA]
		uB := w.units[uidB]
		if uA == nil || uB == nil {
			continue
		}
		if uA.Kind.IsAlive() && uB.Kind.IsAlive() && uA.Team == uB.Team {
			continue
		}
		// Only living vehicles or genuinely fast-approaching/falling boulders deal crushing damage on impact.
		// Stationary, gently-nudged, or tank-swept boulders must NOT crush tanks that push them.
		if !uA.Kind.IsAlive() && !uB.Kind.IsAlive() {
			continue
		}
		boulderApproaching := func(boulder, veh *Unit) bool {
			if boulder.PartKind != PartBoulder || boulder.rockPushTicks > 0 {
				return false
			}
			if boulder.Airborne {
				return true
			}
			if boulder.Vel.Len() < 4.5 {
				return false
			}
			toVeh := veh.Pos.Sub(boulder.Pos)
			if toVeh.LenSq() < 1e-4 {
				return false
			}
			closing := boulder.Vel.Sub(veh.Vel).Dot(toVeh.Norm())
			return closing > 4.5
		}
		aCrusher := uA.Kind.IsAlive() || boulderApproaching(uA, uB)
		bCrusher := uB.Kind.IsAlive() || boulderApproaching(uB, uA)

		if aCrusher && uA.Mass >= uB.Mass*overrunRatio {
			uB.HP -= (ce.RelativeSpeed - 3.0) * (uA.Mass / math.Max(1, uB.Mass)) * 1.4
		} else if bCrusher && uB.Mass >= uA.Mass*overrunRatio {
			uA.HP -= (ce.RelativeSpeed - 3.0) * (uB.Mass / math.Max(1, uA.Mass)) * 1.4
		} else if ((uA.PartKind == PartBoulder && aCrusher) || (uB.PartKind == PartBoulder && bCrusher)) && ce.RelativeSpeed > 5.0 {
			// Fast rolling/falling boulder hitting a vehicle deals impact damage
			dmg := (ce.RelativeSpeed - 4.5) * 14.0
			if uA.PartKind == PartBoulder && uB.Kind.IsAlive() {
				uB.HP -= dmg
			} else if uB.PartKind == PartBoulder && uA.Kind.IsAlive() {
				uA.HP -= dmg
			}
		} else if ce.RelativeSpeed > 10.5 {
			base := (ce.RelativeSpeed - 10.5) * 3.0
			totalM := math.Max(1, uA.Mass+uB.Mass)
			uA.HP -= base * (uB.Mass / totalM)
			uB.HP -= base * (uA.Mass / totalM)
		}
	}
}

func (w *World) applyCommands() {
	if len(w.pendingCmds) == 0 {
		return
	}
	cmds := w.pendingCmds
	w.pendingCmds = nil

	sort.SliceStable(cmds, func(i, j int) bool {
		return cmds[i].Player < cmds[j].Player
	})

	for _, cmd := range cmds {
		// Record applied command with exact authoritative tick for lossless command-log replay
		rec := cmd
		rec.Tick = w.tick
		if len(cmd.UnitIDs) > 0 {
			rec.UnitIDs = append([]uint32(nil), cmd.UnitIDs...)
		}
		if len(w.appliedCmds) < 2048 {
			w.appliedCmds = append(w.appliedCmds, rec)
		}
		switch cmd.Kind {
		case CmdSandboxSpawn:
			if cmd.Arg == "boulder" {
				w.SpawnBoulder(cmd.Target, 0, 0)
			} else {
				w.SpawnUnit(cmd.Arg, cmd.Player, cmd.Target, cmd.Value, false)
			}
		case CmdSandboxBlast:
			scale := cmd.Value
			if scale <= 0 {
				scale = 1.0
			}
			// Tuned for heavier vehicle masses: punches light tanks airborne & breaks wrecks into stages
			w.Explode(cmd.Target, 18.0*scale, 220.0*scale, 0.74, 125.0*scale)
		case CmdSandboxClear:
			w.ClearUnits()
		case CmdMove, CmdAttackMove, CmdAttack, CmdAttackGround, CmdPatrol, CmdRepair, CmdStop, CmdHoldPosition, CmdSetFireStance, CmdSetMoveStance:
			w.issueOrderCommand(cmd)
		case CmdQueueUnit, CmdDequeueUnit, CmdSetRally, CmdToggleRepeat, CmdBuildDefence:
			w.applyStructureCommand(cmd)
		}
	}
}

func (w *World) registerUnit(u *Unit) {
	w.units[u.ID] = u
	w.bodyToUnit[u.BodyID] = u.ID
	w.insertUnitSorted(u.ID)
}

func (w *World) removeUnit(unitID uint32) {
	u, ok := w.units[unitID]
	if !ok {
		return
	}
	if u.BodyID != 0 {
		delete(w.bodyToUnit, u.BodyID)
		w.phys.RemoveBody(u.BodyID)
	}
	if w.pathfinder != nil {
		w.pathfinder.Cancel(unitID)
	}
	delete(w.units, unitID)
	idx := sort.Search(len(w.order), func(i int) bool { return w.order[i] >= unitID })
	if idx < len(w.order) && w.order[idx] == unitID {
		w.order = append(w.order[:idx], w.order[idx+1:]...)
	}
}

func (w *World) insertUnitSorted(id uint32) {
	idx := sort.Search(len(w.order), func(i int) bool { return w.order[i] >= id })
	if idx < len(w.order) && w.order[idx] == id {
		return
	}
	w.order = append(w.order, 0)
	copy(w.order[idx+1:], w.order[idx:])
	w.order[idx] = id
}

func (w *World) nextRand() uint64 {
	w.rng += 0x9e3779b97f4a7c15
	z := w.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (w *World) randUnit() float64 {
	return float64(w.nextRand()>>11) / float64(uint64(1)<<53)
}

func (w *World) randSigned() float64 {
	return w.randUnit()*2.0 - 1.0
}

func (w *World) randDir() vec.Vec2 {
	return vec.FromAngle(w.randUnit() * 2.0 * math.Pi)
}

// StateHash returns a bit-exact SHA-256 hex digest of the simulation state.
func (w *World) StateHash() string {
	h := sha256.New()
	var buf [8]byte
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		h.Write(buf[:])
	}
	writeF64 := func(v float64) {
		if v == 0 {
			v = 0
		}
		writeU64(math.Float64bits(v))
	}

	writeU64(uint64(w.tick))
	writeU64(w.rng)
	for _, id := range w.order {
		u := w.units[id]
		binary.LittleEndian.PutUint32(buf[:4], u.ID)
		h.Write(buf[:4])
		h.Write([]byte(u.TypeKey))
		writeU64(uint64(int64(u.Team)))
		h.Write([]byte{byte(u.PartKind), byte(u.Parts), u.BreakTier, byte(u.fireStance), byte(u.moveStance), byte(u.behavior)})
		writeF64(u.HP)
		writeF64(u.FadeTimer)
		writeF64(u.Pos.X)
		writeF64(u.Pos.Y)
		writeF64(u.Z)
		writeF64(u.Angle)
		writeF64(u.TurretAngle)
		writeF64(u.reloadTimer)
		writeF64(u.deployTimer)
		writeU64(uint64(u.salvoLeft))
		writeU64(uint64(u.zeroShots))
		writeU64(uint64(u.lastFiredTick))
		writeF64(u.buildSpent)
		writeF64(u.buildStallTimer)
		writeU64(uint64(len(u.buildQueue)))
		for _, qk := range u.buildQueue {
			h.Write([]byte(qk))
		}
		if u.UnderConstruction {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		if u.Collapsed {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		writeU64(uint64(u.FacilityID))
		writeU64(uint64(u.repairTargetID))
		writeF64(u.Pitch)
		writeF64(u.Roll)
		writeF64(u.VZ)
	}
	writeU64(uint64(len(w.facilities)))
	for _, fc := range w.facilities {
		writeU64(uint64(fc.ID))
		writeU64(uint64(int64(fc.Team)))
		writeU64(uint64(fc.NextSpawnIdx))
		writeF64(fc.BuildSpent)
		writeU64(uint64(len(fc.BuildQueue)))
		for _, qk := range fc.BuildQueue {
			h.Write([]byte(qk))
		}
		if fc.RepeatQueue {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		writeF64(fc.RallyPos.X)
		writeF64(fc.RallyPos.Y)
	}
	writeU64(uint64(len(w.projectiles)))
	for _, p := range w.projectiles {
		writeU64(uint64(p.ID))
		writeF64(p.Pos.X)
		writeF64(p.Pos.Y)
		writeF64(p.Z)
		writeF64(p.Vel.X)
		writeF64(p.Vel.Y)
		writeF64(p.VZ)
	}
	if w.capture != nil {
		for _, s := range w.capture.Sectors() {
			writeU64(uint64(int64(s.Owner)))
			writeU64(uint64(int64(s.CapturingTeam)))
			writeF64(s.Progress)
		}
	}
	if w.econ != nil {
		for p := 0; p < 2; p++ {
			st := w.econ.Player(p)
			writeF64(st.Stored)
			writeF64(st.Efficiency)
		}
	}
	writeU64(uint64(int64(w.winner)))
	if w.phys != nil {
		h.Write([]byte(w.phys.StateHash()))
	}
	return hex.EncodeToString(h.Sum(nil))
}
