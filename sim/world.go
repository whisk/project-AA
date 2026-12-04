package sim

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// WorldConfig holds deterministic creation parameters for a simulation World.
type WorldConfig struct {
	Seed        int64
	PhysFactory phys.Factory // nil defaults to box2d.New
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
	Static          bool
	PartKind        PartKind
	Parts           PartMask // attached modular sub-parts (Hull, TrackLeft, TrackRight, Turret, Gun)
	BreakTier       uint8    // 0 = living vehicle/outcrop, 1 = major wreck/boulder, 2 = medium chunk, 3 = small fading scrap
	ShapeVariant    uint8    // 0..2 for irregular fractured rock shapes
	Height          float64  // visual height (used by rocks/boulders)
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

	// Simple direct-drive waypoint (used by Milestone 2 sandbox right-click move & S hard-brake)
	hasMoveGoal bool
	moveGoal    vec.Vec2
}

// World owns the authoritative headless simulation state, running deterministically at TickRate (30 Hz).
type World struct {
	tick   int64
	rng    uint64
	ter    *terrain.Terrain
	gd     *data.GameData
	phys   *phys.World
	owners []int

	units      map[uint32]*Unit
	bodyToUnit map[phys.BodyID]uint32
	order      []uint32 // strictly ascending UnitID order; never iterate Go maps in sim logic
	nextUnitID uint32

	pendingCmds []Command
	blasts      []BlastEvent
	onTickHook  func(w *World) // optional deterministic scene script hook (used by sandbox scenes)
}

// NewWorld creates a deterministic simulation World over ter using cfg.
func NewWorld(ter *terrain.Terrain, gd *data.GameData, cfg WorldConfig) *World {
	factory := cfg.PhysFactory
	if factory == nil {
		factory = box2d.New
	}
	owners := make([]int, len(ter.Meta.Sectors))
	for i, s := range ter.Meta.Sectors {
		owners[i] = s.HomePlayer
	}
	seed := uint64(cfg.Seed)
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	w := &World{
		rng:        seed,
		ter:        ter,
		gd:         gd,
		phys:       phys.NewWorldWithOptions(factory(), ter, gd, false),
		owners:     owners,
		units:      make(map[uint32]*Unit, 128),
		bodyToUnit: make(map[phys.BodyID]uint32, 128),
		nextUnitID: 1,
	}
	w.spawnMapObstacles()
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
	if sectorID < 0 || sectorID >= len(w.owners) {
		return -1
	}
	return w.owners[sectorID]
}

// Units returns deterministic read-only snapshots of all living units, wrecks, obstacles, and scrap.
func (w *World) Units() []UnitSnapshot {
	sinkMax := w.gd.Physics.WaterSinkSeconds
	if sinkMax <= 0 {
		sinkMax = 3.0
	}
	out := make([]UnitSnapshot, 0, len(w.order))
	for _, id := range w.order {
		u := w.units[id]
		out = append(out, UnitSnapshot{
			ID:              u.ID,
			Kind:            u.Kind,
			TypeKey:         u.TypeKey,
			Team:            u.Team,
			Wreck:           u.Wreck,
			PartKind:        u.PartKind,
			Parts:           u.Parts,
			BreakTier:       u.BreakTier,
			ShapeVariant:    u.ShapeVariant,
			Height:          u.Height,
			HP:              u.HP,
			MaxHP:           u.MaxHP,
			Radius:          u.Radius,
			Pos:             u.Pos,
			PrevPos:         u.PrevPos,
			Z:               u.Z,
			PrevZ:           u.PrevZ,
			Angle:           u.Angle,
			PrevAngle:       u.PrevAngle,
			TurretAngle:     u.TurretAngle,
			PrevTurretAngle: u.PrevTurretAngle,
			Pitch:           u.Pitch,
			PrevPitch:       u.PrevPitch,
			Roll:            u.Roll,
			PrevRoll:        u.PrevRoll,
			SuspZ:           u.SuspZ,
			PrevSuspZ:       u.PrevSuspZ,
			SuspPitch:       u.SuspPitch,
			PrevSuspPitch:   u.PrevSuspPitch,
			SuspRoll:        u.SuspRoll,
			PrevSuspRoll:    u.PrevSuspRoll,
			Scale:           u.Scale,
			PrevScale:       u.PrevScale,
			VZ:              u.VZ,
			Airborne:        u.Airborne,
			Sinking:         u.Sinking,
			SinkProgress:    vec.Clamp(u.SinkTimer/sinkMax, 0, 1),
			WaterDepth:      u.WaterDepth,
		})
	}
	return out
}

// RecentBlasts returns recent blast events (kept for ~0.55 s for visual shockwave rings).
func (w *World) RecentBlasts() []BlastEvent {
	out := make([]BlastEvent, len(w.blasts))
	copy(out, w.blasts)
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
	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      uDef.Static && !wreck,
		Shape:       phys.ShapeBox,
		Radius:      uDef.Radius,
		Mass:        mass,
		Friction:    fric,
		Restitution: 0.06,
		SizeClass:   uDef.Class,
		Pos:         pos,
		Angle:       angle,
		MaxSpeed:    uDef.Speed,
		MaxAccel:    math.Max(18.0, uDef.Speed*2.8),
		TurnRate:    3.0,
		Wheeled:     uDef.Wheeled,
		WadeDepth:   wadeDepth,
	})
	st, _ := w.phys.Body(bodyID)

	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:              id,
		BodyID:          bodyID,
		Kind:            entKind,
		TypeKey:         typeKey,
		Team:            team,
		Wreck:           wreck,
		Static:          uDef.Static && !wreck,
		PartKind:        partKind,
		Parts:           parts,
		BreakTier:       tier,
		HP:              hp,
		MaxHP:           maxHP,
		Mass:            mass,
		Radius:          uDef.Radius,
		Pos:             st.Pos,
		PrevPos:         st.Pos,
		Z:               st.Z,
		PrevZ:           st.Z,
		Angle:           st.Angle,
		PrevAngle:       st.Angle,
		TurretAngle:     st.Angle,
		PrevTurretAngle: st.Angle,
		Scale:           1.0,
		PrevScale:       1.0,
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
			if u, exists := w.units[uid]; exists {
				u.HP -= h.Damage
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
}

// Step advances the simulation by exactly one fixed tick (1 / TickRate seconds).
func (w *World) Step() {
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
	}

	// 2. Apply queued commands deterministically at tick start
	w.applyCommands()

	// 3. Optional deterministic scene hook (used by sandbox scenarios)
	if w.onTickHook != nil {
		w.onTickHook(w)
	}

	// 3b. Simple direct-drive steering for sandbox move orders
	for _, id := range w.order {
		u := w.units[id]
		if !u.Kind.IsVehicle() || !u.hasMoveGoal {
			continue
		}
		toGoal := u.moveGoal.Sub(u.Pos)
		dist := toGoal.Len()
		stopR := math.Max(2.2, u.Radius*1.35)
		if dist <= stopR {
			u.hasMoveGoal = false
			w.phys.ClearDrive(u.BodyID)
			continue
		}
		uDef := w.gd.Units.Units[u.TypeKey]
		spd := uDef.Speed
		if dist < stopR*2.5 {
			spd *= vec.Clamp(dist/(stopR*2.5), 0.35, 1.0)
		}
		w.phys.SetDrive(u.BodyID, spd, toGoal.Angle())
	}

	// 4. Advance hybrid 2D+vertical physics
	w.phys.StepTick()

	// 5. Sync physics poses, update 3D debris tumble, suspension bobbing, and water/Tier-3 lifecycle
	var toRemove []uint32
	var tier3IDs []uint32
	for _, id := range w.order {
		u := w.units[id]
		if u.Static {
			continue
		}
		st, ok := w.phys.Body(u.BodyID)
		if !ok {
			toRemove = append(toRemove, id)
			continue
		}
		wasAirborne := u.Airborne
		prevVel := u.Vel
		u.Pos = st.Pos
		u.Z = st.Z
		u.Angle = st.Angle
		u.TurretAngle = st.Angle
		u.Vel = st.Vel
		u.VZ = st.VZ
		u.Airborne = st.Airborne
		u.Sinking = st.Sinking
		u.SinkTimer = st.SinkTimer
		u.WaterDepth = st.WaterDepth

		stepDebrisTumble(u, wasAirborne, dt)
		w.stepUnitSuspension(u, prevVel, dt)

		if st.Sunk && u.Kind.IsVehicle() {
			// Over-depth flooded vehicle stalls into a submerged dead wreck resting on the riverbed
			w.drownUnit(id)
			continue
		}

		// ONLY Tier-3 small scrap shards gradually shrink & disappear
		if u.Kind.IsScrap() {
			tier3IDs = append(tier3IDs, id)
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

	// 7. Ramming / overrun contact damage (high mass ratio or violent collision)
	w.applyContactDamage()

	// 8. Progressive multi-stage breakup on HP <= 0
	var toBreak []uint32
	for _, id := range w.order {
		u := w.units[id]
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

	// 9. Expire old blast flash events (> 0.6 s old)
	keep := w.blasts[:0]
	for _, be := range w.blasts {
		if w.tick-be.Tick <= int64(w.gd.Physics.TickRate*6/10) {
			keep = append(keep, be)
		}
	}
	w.blasts = keep

	w.tick++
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
		// Only living vehicles or heavy rolling/falling boulders deal crushing damage on impact
		if !uA.Kind.IsAlive() && !uB.Kind.IsAlive() {
			continue
		}
		if (uA.Kind.IsAlive() || uA.PartKind == PartBoulder) && uA.Mass >= uB.Mass*overrunRatio {
			uB.HP -= (ce.RelativeSpeed - 3.0) * (uA.Mass / math.Max(1, uB.Mass)) * 1.4
		} else if (uB.Kind.IsAlive() || uB.PartKind == PartBoulder) && uB.Mass >= uA.Mass*overrunRatio {
			uA.HP -= (ce.RelativeSpeed - 3.0) * (uB.Mass / math.Max(1, uA.Mass)) * 1.4
		} else if (uA.PartKind == PartBoulder || uB.PartKind == PartBoulder) && ce.RelativeSpeed > 5.0 {
			// Heavy boulder rolling/falling onto a vehicle deals impact damage
			dmg := (ce.RelativeSpeed - 4.5) * 14.0
			if uA.PartKind == PartBoulder && uB.Kind.IsAlive() {
				uB.HP -= dmg
			} else if uB.PartKind == PartBoulder && uA.Kind.IsAlive() {
				uA.HP -= dmg
			}
		} else if ce.RelativeSpeed > 10.0 {
			base := (ce.RelativeSpeed - 10.0) * 3.0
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
		case CmdMove:
			var targets []*Unit
			if len(cmd.UnitIDs) > 0 {
				for _, uid := range cmd.UnitIDs {
					if u, ok := w.units[uid]; ok && u.Kind.IsVehicle() {
						targets = append(targets, u)
					}
				}
			} else {
				for _, id := range w.order {
					if u := w.units[id]; u.Kind.IsVehicle() && (cmd.Player < 0 || u.Team == cmd.Player) {
						targets = append(targets, u)
					}
				}
			}
			// Spread multi-unit sandbox orders slightly so tanks don't fight over the exact same point
			cols := int(math.Ceil(math.Sqrt(float64(len(targets)))))
			if cols < 1 {
				cols = 1
			}
			for i, u := range targets {
				r := i / cols
				c := i % cols
				off := vec.V2(float64(c-cols/2)*5.5, float64(r-cols/2)*5.5)
				if len(targets) == 1 {
					off = vec.Vec2{}
				}
				u.hasMoveGoal = true
				u.moveGoal = cmd.Target.Add(off)
			}
		case CmdStop, CmdHoldPosition:
			if len(cmd.UnitIDs) > 0 {
				for _, uid := range cmd.UnitIDs {
					if u, ok := w.units[uid]; ok {
						u.hasMoveGoal = false
					}
					w.ClearUnitDrive(uid)
				}
			} else {
				for _, id := range w.order {
					u := w.units[id]
					if u.Kind.IsVehicle() && (cmd.Player < 0 || u.Team == cmd.Player) {
						u.hasMoveGoal = false
						w.ClearUnitDrive(id)
					}
				}
			}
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
	delete(w.bodyToUnit, u.BodyID)
	w.phys.RemoveBody(u.BodyID)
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
		h.Write([]byte{byte(u.PartKind), byte(u.Parts), u.BreakTier})
		writeF64(u.HP)
		writeF64(u.FadeTimer)
		writeF64(u.Pos.X)
		writeF64(u.Pos.Y)
		writeF64(u.Z)
		writeF64(u.Angle)
		writeF64(u.Pitch)
		writeF64(u.Roll)
		writeF64(u.VZ)
	}
	h.Write([]byte(w.phys.StateHash()))
	return hex.EncodeToString(h.Sum(nil))
}
