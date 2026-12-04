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

// BreakCause distinguishes external blast splashes (directional away from epicenter) from
// internal ammo cook-offs (radial 360° burst from the vehicle itself, hooked for Milestone 4)
// and non-explosive impact/crushing destruction.
type BreakCause uint8

const (
	BreakImpact BreakCause = iota
	BreakExternalBlast
	BreakInternalCookOff
)

// Unit represents a living multi-part vehicle, a persistent Tier-1/Tier-2 wreck or detached part,
// or a gradually fading Tier-3 scrap shard inside sim.World.
type Unit struct {
	ID              uint32
	BodyID          phys.BodyID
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

// spawnMapObstacles populates map rock formations and loose boulders from ter.Meta.Obstacles
// as real destructible simulation entities (large outcrops static & high-HP; smaller stones
// dynamic, pushable, and rollable).
func (w *World) spawnMapObstacles() {
	rockDef := w.gd.Obstacles.Obstacles["rock"]
	boulderDef := w.gd.Obstacles.Obstacles["boulder"]
	baseRockHP := rockDef.HP
	if baseRockHP <= 0 {
		baseRockHP = 600
	}
	baseBoulderHP := boulderDef.HP
	if baseBoulderHP <= 0 {
		baseBoulderHP = 250
	}
	baseBoulderMass := boulderDef.Mass
	if baseBoulderMass <= 0 {
		baseBoulderMass = 85
	}

	for _, obs := range w.ter.Meta.Obstacles {
		if obs.Type != "rock" && obs.Type != "boulder" {
			continue
		}
		if len(obs.Polygon) < 3 {
			continue
		}
		local := make([]vec.Vec2, len(obs.Polygon))
		maxR := obs.Scale
		if maxR < 0.8 {
			maxR = 1.0
		}
		for i, p := range obs.Polygon {
			rel := p.Sub(obs.Pos)
			local[i] = rel
			if d := rel.Len(); d > maxR {
				maxR = d
			}
		}

		isLooseBoulder := obs.Type == "boulder" || obs.Scale <= 2.4
		ang := float64((obs.ID*37)%360) * 0.0174532925
		variant := uint8(obs.ID % 3)
		h := obs.Height
		if h <= 0 {
			h = maxR * 1.15
		}

		if isLooseBoulder {
			scaleFrac := vec.Clamp(obs.Scale/2.2, 0.55, 1.35)
			mass := baseBoulderMass * scaleFrac
			hp := baseBoulderHP * vec.Clamp(obs.Scale/2.2, 0.70, 1.25)
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      false,
				Shape:       phys.ShapeCircle,
				Radius:      maxR * 0.88,
				Pos:         obs.Pos,
				Angle:       ang,
				BodyHeight:  h,
				Mass:        mass,
				Friction:    0.65,
				Restitution: 0.08,
				Rolling:     true,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				TypeKey:      "boulder",
				Team:         -1,
				Wreck:        true,
				Static:       false,
				PartKind:     PartBoulder,
				BreakTier:    1,
				ShapeVariant: variant,
				Height:       h,
				HP:           hp,
				MaxHP:        hp,
				Mass:         mass,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        st.Angle,
				PrevAngle:    st.Angle,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.units[id] = u
			w.bodyToUnit[bodyID] = id
			w.insertUnitSorted(id)
		} else {
			hp := baseRockHP * vec.Clamp(obs.Scale/4.0, 0.70, 1.45)
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      true,
				Shape:       phys.ShapePolygon,
				Radius:      maxR,
				Polygon:     local,
				Pos:         obs.Pos,
				Angle:       0,
				BodyHeight:  h,
				Friction:    0.85,
				Restitution: 0.05,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				TypeKey:      "rock",
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     PartRockOutcrop,
				BreakTier:    0,
				ShapeVariant: variant,
				Height:       h,
				HP:           hp,
				MaxHP:        hp,
				Mass:         1000,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        ang,
				PrevAngle:    ang,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.units[id] = u
			w.bodyToUnit[bodyID] = id
			w.insertUnitSorted(id)
		}
	}
}

// SpawnBoulder spawns a dynamic, pushable, destructible loose boulder at pos.
func (w *World) SpawnBoulder(pos vec.Vec2, radius, height float64) uint32 {
	if radius <= 0 {
		radius = 2.0 + w.randUnit()*0.65
	}
	if height <= 0 {
		height = radius * (1.05 + w.randUnit()*0.30)
	}
	margin := radius + 2.0
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	boulderDef := w.gd.Obstacles.Obstacles["boulder"]
	baseHP := boulderDef.HP
	if baseHP <= 0 {
		baseHP = 250
	}
	baseMass := boulderDef.Mass
	if baseMass <= 0 {
		baseMass = 85
	}
	scaleFrac := vec.Clamp(radius/2.2, 0.55, 1.4)
	mass := baseMass * scaleFrac
	hp := baseHP * scaleFrac
	ang := w.randUnit() * 2.0 * math.Pi
	variant := uint8(w.nextRand() % 3)

	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      false,
		Shape:       phys.ShapeCircle,
		Radius:      radius * 0.90,
		Pos:         pos,
		Angle:       ang,
		BodyHeight:  height,
		Mass:        mass,
		Friction:    0.65,
		Restitution: 0.08,
		Rolling:     true,
	})
	st, _ := w.phys.Body(bodyID)
	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:           id,
		BodyID:       bodyID,
		TypeKey:      "boulder",
		Team:         -1,
		Wreck:        true,
		Static:       false,
		PartKind:     PartBoulder,
		BreakTier:    1,
		ShapeVariant: variant,
		Height:       height,
		HP:           hp,
		MaxHP:        hp,
		Mass:         mass,
		Radius:       radius,
		Pos:          st.Pos,
		PrevPos:      st.Pos,
		Z:            st.Z,
		PrevZ:        st.Z,
		Angle:        st.Angle,
		PrevAngle:    st.Angle,
		Scale:        1.0,
		PrevScale:    1.0,
	}
	w.units[id] = u
	w.bodyToUnit[bodyID] = id
	w.insertUnitSorted(id)
	return id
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

// Units returns deterministic read-only snapshots of all living units, wrecks, detached parts, and scrap.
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

// UnitCount returns the number of living vehicles and vehicle wreck/debris pieces (excluding map rocks).
func (w *World) UnitCount() (living, wrecks int) {
	for _, id := range w.order {
		u := w.units[id]
		if u.PartKind.IsRockPart() {
			continue
		}
		if u.Wreck {
			wrecks++
		} else {
			living++
		}
	}
	return living, wrecks
}

// Enqueue schedules a Command to be applied deterministically at the start of the next Step.
func (w *World) Enqueue(cmd Command) {
	w.pendingCmds = append(w.pendingCmds, cmd)
}

// SpawnUnit adds an intact multi-part tank (or pre-placed Tier-1 wreck hull) to the world.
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
	partKind := PartAssembled
	parts := MaskAllTankParts
	tier := uint8(0)
	if wreck {
		team = -1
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
		TypeKey:         typeKey,
		Team:            team,
		Wreck:           wreck,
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
	w.units[id] = u
	w.bodyToUnit[bodyID] = id
	w.insertUnitSorted(id)
	return id
}

// spawnDebrisPart spawns a physical detached part (Tier 1), medium chunk (Tier 2), or
// small gradually-fading scrap shard (Tier 3) with 3D launch velocity and tumble spin.
func (w *World) spawnDebrisPart(
	typeKey string,
	kind PartKind,
	parts PartMask,
	tier uint8,
	pos vec.Vec2,
	z float64,
	angle float64,
	vel vec.Vec2,
	angVel float64,
	vz float64,
	pitchVel, rollVel float64,
	radius float64,
	halfExt vec.Vec2,
	mass float64,
	hp float64,
) uint32 {
	margin := radius + 1.5
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	nonBlocking := tier >= 3
	fadeTimer := 0.0
	if tier >= 3 {
		// ONLY Tier-3 small scrap shards gradually disappear (10..16 s lifetime)
		fadeTimer = 10.0 + w.randUnit()*6.0
	}
	bodyH := math.Max(0.75, radius*0.9)
	if tier >= 3 {
		bodyH = 0.45
	}

	shape := phys.ShapeBox
	bodyRadius := radius
	friction := 1.05
	rolling := false
	if kind == PartBoulder || kind == PartRockMedium {
		shape = phys.ShapeCircle
		bodyRadius = radius * 0.90
		friction = 0.65
		rolling = true
	}

	bodyID := w.phys.AddBody(phys.BodySpec{
		Shape:       shape,
		Radius:      bodyRadius,
		HalfExtents: halfExt,
		Mass:        math.Max(1.2, mass),
		Friction:    friction,
		Restitution: 0.08,
		Pos:         pos,
		Angle:       angle,
		Z:           z,
		StartAir:    vz > 0.5 || z > w.ter.HeightAt(pos.X, pos.Y)+0.2,
		BodyHeight:  bodyH,
		Rolling:     rolling,
		NonBlocking: nonBlocking,
	})
	airborne := vz > 0.5 || z > w.ter.HeightAt(pos.X, pos.Y)+0.2
	w.phys.SetBodyMotion(bodyID, vel, angVel, vz, airborne)
	st, _ := w.phys.Body(bodyID)

	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:              id,
		BodyID:          bodyID,
		TypeKey:         typeKey,
		Team:            -1,
		Wreck:           true,
		PartKind:        kind,
		Parts:           parts,
		BreakTier:       tier,
		FadeTimer:       fadeTimer,
		HP:              hp,
		MaxHP:           hp,
		Mass:            math.Max(1.2, mass),
		Radius:          radius,
		Pos:             st.Pos,
		PrevPos:         st.Pos,
		Z:               st.Z,
		PrevZ:           st.Z,
		Angle:           st.Angle,
		PrevAngle:       st.Angle,
		TurretAngle:     st.Angle,
		PrevTurretAngle: st.Angle,
		PitchVel:        pitchVel,
		RollVel:         rollVel,
		Scale:           1.0,
		PrevScale:       1.0,
		Vel:             st.Vel,
		VZ:              st.VZ,
		Airborne:        st.Airborne,
	}
	w.units[id] = u
	w.bodyToUnit[bodyID] = id
	w.insertUnitSorted(id)
	return id
}

// SetUnitDrive applies forward drive speed and desired heading to a living unit.
func (w *World) SetUnitDrive(unitID uint32, speed, heading float64) {
	u, ok := w.units[unitID]
	if !ok || u.Wreck {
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

// drownUnit converts an over-depth flooded living vehicle into an intact dead wreck resting
// on the riverbed (keeping its turret/gun attached since it drowned rather than exploded).
func (w *World) drownUnit(unitID uint32) {
	u, ok := w.units[unitID]
	if !ok || u.Wreck {
		return
	}
	u.Wreck = true
	u.Team = -1
	u.PartKind = PartWreckHull
	u.BreakTier = 1
	u.HP = math.Max(45.0, u.MaxHP*0.45)
	u.MaxHP = u.HP
	u.Sinking = false
	u.SinkTimer = 0
	u.hasMoveGoal = false
	u.SuspZ, u.SuspVZ = 0, 0
	u.SuspPitch, u.SuspPitchVel = 0, 0
	u.SuspRoll, u.SuspRollVel = 0, 0
	w.phys.MarkDrownedWreck(u.BodyID)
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
				// Kick tank suspension: blast overpressure compresses the hull down into its tracks
				// and rocks the hull+turret away from the shockwave (scaled by suspension stiffness!).
				if !u.Wreck {
					_, _, _, comp := w.unitSuspension(u)
					fwd := vec.FromAngle(u.Angle)
					right := fwd.Perp()
					u.SuspVZ -= (2.8 + 3.4*strength) * comp
					u.SuspPitchVel += u.lastHitDir.Dot(fwd) * (1.8 + 2.4*strength) * comp
					u.SuspRollVel -= u.lastHitDir.Dot(right) * (2.0 + 2.6*strength) * comp
				}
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
		if u.Wreck || !u.hasMoveGoal {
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

		// 3D tumble integration for flying detached parts, medium chunks, boulders, and shards
		if u.Wreck && u.PartKind != PartWreckHull && !u.Static {
			if u.Airborne {
				u.Pitch += u.PitchVel * dt
				u.Roll += u.RollVel * dt
			} else {
				if wasAirborne {
					// Heavy clatter on touchdown damps tumble spin
					u.PitchVel *= 0.25
					u.RollVel *= 0.25
				}
				// Rolling boulders rock gently with horizontal motion down hills!
				if u.PartKind == PartBoulder || u.PartKind == PartRockMedium {
					spd := u.Vel.Len()
					if spd > 1.2 {
						fwd := vec.FromAngle(u.Angle)
						right := fwd.Perp()
						u.Pitch += (u.Vel.Dot(fwd) / math.Max(0.8, u.Radius)) * dt
						u.Roll -= (u.Vel.Dot(right) / math.Max(0.8, u.Radius)) * dt
					} else {
						u.Pitch = settleAngle(u.Pitch, dt*5.0)
						u.Roll = settleAngle(u.Roll, dt*5.0)
					}
				} else {
					u.Pitch = settleAngle(u.Pitch, dt*7.5)
					u.Roll = settleAngle(u.Roll, dt*7.5)
				}
				u.PitchVel *= math.Max(0, 1.0-10.0*dt)
				u.RollVel *= math.Max(0, 1.0-10.0*dt)
			}
		}

		// Unified damped harmonic suspension for living vehicles (hull + turret bounce & rock over tracks):
		// responds to terrain roughness, hill/ramp crests, sudden braking/acceleration, obstacle bumps,
		// landings, and blast shockwaves, governed by each unit's (stiffness, damping, travel).
		if !u.Wreck {
			stiff, damp, travel, comp := w.unitSuspension(u)
			if !u.Airborne && !u.Sinking {
				fwd := vec.FromAngle(u.Angle)
				right := fwd.Perp()
				speed := u.Vel.Len()

				// (a) Inertial braking, sudden stops, acceleration squat, and obstacle/vehicle bumps
				if u.blastKickTick != w.tick {
					dv := u.Vel.Sub(prevVel)
					dvFwd := dv.Dot(fwd)
					dvLat := dv.Dot(right)

					if math.Abs(dvFwd) > 0.14 {
						// Braking or front bump (dvFwd < 0) pitches nose down (negative pitch);
						// hard acceleration (dvFwd > 0) squats rear (positive pitch).
						u.SuspPitchVel += vec.Clamp(dvFwd, -9.0, 9.0) * 0.44 * comp
						if math.Abs(dvFwd) > 0.65 {
							// Sharp sudden stop or obstacle impact jolts vertical suspension too
							jolt := math.Min(4.5, math.Abs(dvFwd)-0.55)
							u.SuspVZ -= jolt * 0.42 * comp
						}
					}
					if math.Abs(dvLat) > 0.22 {
						u.SuspRollVel -= vec.Clamp(dvLat, -9.0, 9.0) * 0.48 * comp
						if math.Abs(dvLat) > 0.85 {
							jolt := math.Min(4.0, math.Abs(dvLat)-0.75)
							u.SuspVZ -= jolt * 0.34 * comp
						}
					}
				}

				// (b) Rolling terrain roughness (surface roughness in surfaces.json + spatial micro-bumps)
				if speed > 0.35 {
					uDef := w.gd.Units.Units[u.TypeKey]
					surf := w.ter.SurfaceAt(u.Pos.X, u.Pos.Y)
					rough := surf.Roughness
					if rough <= 0 {
						rough = 0.4
					}
					speedFrac := vec.Clamp(speed/math.Max(2.0, uDef.Speed), 0, 1.35)
					halfL := u.Radius * 0.90
					halfW := u.Radius * 0.72

					bFL := terrainRipple(u.Pos.Add(fwd.Scale(halfL)).Sub(right.Scale(halfW)))
					bFR := terrainRipple(u.Pos.Add(fwd.Scale(halfL)).Add(right.Scale(halfW)))
					bBL := terrainRipple(u.Pos.Sub(fwd.Scale(halfL)).Sub(right.Scale(halfW)))
					bBR := terrainRipple(u.Pos.Sub(fwd.Scale(halfL)).Add(right.Scale(halfW)))

					bAvg := 0.25 * (bFL + bFR + bBL + bBR)
					bPitch := 0.5 * ((bFL + bFR) - (bBL + bBR))
					bRoll := 0.5 * ((bFL + bBL) - (bFR + bBR))

					amp := rough * speedFrac * comp
					u.SuspVZ += bAvg * amp * 30.0 * dt
					u.SuspPitchVel += bPitch * amp * 19.0 * dt
					u.SuspRollVel += bRoll * amp * 21.0 * dt
				}

				// (c) Macro heightmap slope/crest transitions (hills, dells, and ramp entries/exits)
				halfL := u.Radius * 0.90
				halfW := u.Radius * 0.72
				zF := w.ter.HeightAt(u.Pos.X+fwd.X*halfL, u.Pos.Y+fwd.Y*halfL)
				zB := w.ter.HeightAt(u.Pos.X-fwd.X*halfL, u.Pos.Y-fwd.Y*halfL)
				zL := w.ter.HeightAt(u.Pos.X-right.X*halfW, u.Pos.Y-right.Y*halfW)
				zR := w.ter.HeightAt(u.Pos.X+right.X*halfW, u.Pos.Y+right.Y*halfW)
				gPitch := math.Atan2(zF-zB, 2.0*halfL)
				gRoll := math.Atan2(zL-zR, 2.0*halfW)
				if u.hasPrevGround && speed > 0.35 {
					dgPitch := vec.Clamp(gPitch-u.prevGroundPitch, -0.35, 0.35)
					dgRoll := vec.Clamp(gRoll-u.prevGroundRoll, -0.35, 0.35)
					if math.Abs(dgPitch) > 0.004 {
						u.SuspPitchVel -= dgPitch * 7.5 * comp
						u.SuspVZ -= dgPitch * 2.8 * comp
					}
					if math.Abs(dgRoll) > 0.004 {
						u.SuspRollVel -= dgRoll * 7.5 * comp
					}
				}
				u.prevGroundPitch = gPitch
				u.prevGroundRoll = gRoll
				u.hasPrevGround = true
			} else {
				u.hasPrevGround = false
			}

			// Exact spring-damper integration parameterized by per-unit (stiffness, damping, travel)
			kZ := 185.0 * stiff
			cZ := 2.0 * damp * math.Sqrt(kZ)
			kRot := 125.0 * stiff
			cRot := 2.0 * damp * math.Sqrt(kRot)

			maxZDown := 0.26 * travel
			maxZUp := 0.34 * travel
			maxAng := 0.24 * travel

			subDt := dt * 0.5
			for s := 0; s < 2; s++ {
				u.SuspVZ += (-kZ*u.SuspZ - cZ*u.SuspVZ) * subDt
				u.SuspZ = vec.Clamp(u.SuspZ+u.SuspVZ*subDt, -maxZDown, maxZUp)

				u.SuspPitchVel += (-kRot*u.SuspPitch - cRot*u.SuspPitchVel) * subDt
				u.SuspPitch = vec.Clamp(u.SuspPitch+u.SuspPitchVel*subDt, -maxAng, maxAng)

				u.SuspRollVel += (-kRot*u.SuspRoll - cRot*u.SuspRollVel) * subDt
				u.SuspRoll = vec.Clamp(u.SuspRoll+u.SuspRollVel*subDt, -maxAng, maxAng)
			}
			if math.Abs(u.SuspZ) < 1e-4 && math.Abs(u.SuspVZ) < 1e-3 {
				u.SuspZ, u.SuspVZ = 0, 0
			}
			if math.Abs(u.SuspPitch) < 1e-4 && math.Abs(u.SuspPitchVel) < 1e-3 {
				u.SuspPitch, u.SuspPitchVel = 0, 0
			}
			if math.Abs(u.SuspRoll) < 1e-4 && math.Abs(u.SuspRollVel) < 1e-3 {
				u.SuspRoll, u.SuspRollVel = 0, 0
			}
		} else {
			u.SuspZ, u.SuspVZ = 0, 0
			u.SuspPitch, u.SuspPitchVel = 0, 0
			u.SuspRoll, u.SuspRollVel = 0, 0
		}

		if st.Sunk && !u.Wreck {
			// Over-depth flooded vehicle stalls into a submerged dead wreck resting on the riverbed
			w.drownUnit(id)
			continue
		}

		// ONLY Tier-3 small scrap shards gradually shrink & disappear
		if u.BreakTier >= 3 {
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
	for _, le := range w.phys.LastLandings() {
		if uid, ok := w.bodyToUnit[le.ID]; ok {
			if u, exists := w.units[uid]; exists && u.BreakTier < 3 {
				// Any living tank landing compresses its suspension into the tracks and rebounds!
				if !u.Wreck && le.ImpactSpeed > 2.0 {
					_, _, _, comp := w.unitSuspension(u)
					u.SuspVZ -= vec.Clamp(le.ImpactSpeed*0.30, 1.2, 5.5) * comp
					u.SuspPitchVel += w.randSigned() * vec.Clamp(le.ImpactSpeed*0.10, 0.3, 1.6) * comp
					u.SuspRollVel += w.randSigned() * vec.Clamp(le.ImpactSpeed*0.10, 0.3, 1.6) * comp
				}
				safeSpd := 12.0
				scaleDmg := 6.5
				if u.Wreck {
					safeSpd = 22.0
					scaleDmg = 3.5
				}
				if le.ImpactSpeed <= safeSpd {
					continue
				}
				dmg := (le.ImpactSpeed - safeSpd) * scaleDmg
				u.HP -= dmg
				if u.lastHitStrength < 0.3 {
					u.lastHitStrength = 0.35
					u.lastHitDir = vec.FromAngle(u.Angle)
				}
			}
		}
	}

	// 7. Ramming / overrun contact damage (high mass ratio or violent collision)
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
		if !uA.Wreck && !uB.Wreck && uA.Team == uB.Team {
			continue
		}
		// Only living vehicles or heavy rolling/falling boulders deal crushing damage on impact
		if uA.Wreck && uB.Wreck {
			continue
		}
		if (!uA.Wreck || uA.PartKind == PartBoulder) && uA.Mass >= uB.Mass*overrunRatio {
			uB.HP -= (ce.RelativeSpeed - 3.0) * (uA.Mass / math.Max(1, uB.Mass)) * 1.4
		} else if (!uB.Wreck || uB.PartKind == PartBoulder) && uB.Mass >= uA.Mass*overrunRatio {
			uA.HP -= (ce.RelativeSpeed - 3.0) * (uB.Mass / math.Max(1, uA.Mass)) * 1.4
		} else if (uA.PartKind == PartBoulder || uB.PartKind == PartBoulder) && ce.RelativeSpeed > 5.0 {
			// Heavy boulder rolling/falling onto a tank deals impact damage to the tank
			dmg := (ce.RelativeSpeed - 4.5) * 14.0
			if uA.PartKind == PartBoulder && !uB.Wreck {
				uB.HP -= dmg
			} else if uB.PartKind == PartBoulder && !uA.Wreck {
				uA.HP -= dmg
			}
		} else if ce.RelativeSpeed > 10.0 {
			base := (ce.RelativeSpeed - 10.0) * 3.0
			totalM := math.Max(1, uA.Mass+uB.Mass)
			uA.HP -= base * (uB.Mass / totalM)
			uB.HP -= base * (uA.Mass / totalM)
		}
	}

	// 8. Progressive multi-stage breakup on HP <= 0:
	//    Tier 0 (living tank) -> Tier 1 (wreck hull + flying turret + detached track/gun)
	//    Tier 1 (wreck/part)  -> Tier 2 (shattered medium chunks + remaining detached parts)
	//    Tier 2 (medium chunk)-> Tier 3 (small scrap shards that gradually fade & disappear)
	var toBreak []uint32
	for _, id := range w.order {
		u := w.units[id]
		if u.HP > 0 {
			continue
		}
		if u.Sinking {
			toRemove = append(toRemove, id)
		} else if u.BreakTier < 3 {
			toBreak = append(toBreak, id)
		} else {
			// Tier-3 scrap already at smallest size: keep shrinking or remove if blasted directly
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
					if u, ok := w.units[uid]; ok && !u.Wreck {
						targets = append(targets, u)
					}
				}
			} else {
				for _, id := range w.order {
					if u := w.units[id]; !u.Wreck && (cmd.Player < 0 || u.Team == cmd.Player) {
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
					if !u.Wreck && (cmd.Player < 0 || u.Team == cmd.Player) {
						u.hasMoveGoal = false
						w.ClearUnitDrive(id)
					}
				}
			}
		}
	}
}

// splashVelocity computes a physically coherent outward launch velocity for a detached part,
// medium chunk, or scrap shard.
//
// For external explosions (BreakExternalBlast):
//   - Splash direction follows the ray from the exact blast epicenter to the piece's spawn position.
//   - Cone width tightens naturally with distance from the explosion (wide radial scatter at point-blank,
//     focused outward spray at medium/far distance), and pieces outside point-blank radius NEVER fly
//     backward toward the explosion center.
//   - Lighter parts (turrets, guns, tracks, scrap shards) splash noticeably faster & farther than heavy hulls.
//
// For internal cook-offs (BreakInternalCookOff, Milestone 4 hook):
//   - Epicenter is the vehicle's own center, spraying parts 360° radially outward.
func (w *World) splashVelocity(
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	hitPow float64,
	cause BreakCause,
	piecePos vec.Vec2,
	baseVel vec.Vec2,
	baseVZ float64,
	pieceMass float64,
	liftScale float64,
) (vel vec.Vec2, vz float64) {
	massFactor := vec.Clamp(math.Sqrt(18.0/math.Max(1.5, pieceMass)), 0.45, 2.35)
	pow := vec.Clamp(hitPow, 0.30, 1.0)

	if cause == BreakExternalBlast && hasBlastPos {
		parentDelta := parentPos.Sub(blastPos)
		parentDist := parentDelta.Len()
		var outward vec.Vec2
		if parentDist > 1e-4 {
			outward = parentDelta.Scale(1.0 / parentDist)
		} else {
			outward = w.randDir()
		}

		// Ray from exact blast epicenter to this piece's spawn point
		pieceDelta := piecePos.Sub(blastPos)
		var ray vec.Vec2
		if pieceDelta.LenSq() > 1e-4 {
			ray = pieceDelta.Norm()
		} else {
			ray = outward
		}

		// Distance-dependent cone spread: wide scatter at point-blank, tight jet farther away
		distRatio := parentDist / math.Max(0.8, parentRadius)
		farT := vec.Smoothstep(0.35, 4.5, distRatio)
		halfCone := vec.Lerp(0.60, 0.22, farT) // ~±34° point-blank -> ~±13° far
		dir := ray.Rotate(w.randSigned() * halfCone)

		// Hard outward invariant whenever the explosion isn't dead-center inside the body:
		// never allow a piece to fly backward toward the blast center!
		if distRatio > 0.55 {
			minForward := vec.Lerp(0.25, 0.78, farT)
			if dir.Dot(outward) < minForward {
				lat := outward.Perp()
				sideSign := 1.0
				if dir.Dot(lat) < 0 {
					sideSign = -1.0
				}
				latComp := math.Sqrt(math.Max(0, 1.0-minForward*minForward))
				dir = outward.Scale(minForward).Add(lat.Scale(sideSign * latComp)).Norm()
			}
			// Strip any residual inward velocity (e.g. if the tank was driving toward the blast)
			if inDot := baseVel.Dot(outward); inDot < 0 {
				baseVel = baseVel.Sub(outward.Scale(inDot))
			}
		}

		splashSpd := (3.6 + 5.2*pow) * massFactor * (0.85 + 0.30*w.randUnit())
		vel = baseVel.Scale(0.75).Add(dir.Scale(splashSpd))
		vz = math.Min(15.5, math.Max(baseVZ*0.65, 0)+(4.0+4.8*pow)*liftScale*math.Min(1.45, 0.65+0.38*massFactor)*(0.85+0.30*w.randUnit()))
		return vel, vz
	}

	// Internal ammo cook-off (radial 360° from parentPos) or non-explosive impact breakup
	ray := piecePos.Sub(parentPos)
	var dir vec.Vec2
	if ray.LenSq() > 1e-4 {
		dir = ray.Norm().Rotate(w.randSigned() * 0.45)
	} else {
		dir = w.randDir()
	}
	burstMult := 0.75
	if cause == BreakInternalCookOff {
		burstMult = 1.45
	}
	splashSpd := (3.2 + 4.8*pow) * burstMult * massFactor * (0.8 + 0.4*w.randUnit())
	vel = baseVel.Scale(0.70).Add(dir.Scale(splashSpd))
	vz = math.Max(baseVZ*0.6, 0) + (4.0+5.0*pow)*burstMult*liftScale*(0.8+0.4*w.randUnit())
	return vel, vz
}

// breakApart performs one stage of progressive physical breakup:
//   - Tier 0 (living tank) -> Tier 1 (scorched wreck hull + detached flying turret + optional detached track/gun)
//   - Tier 1 (major part)  -> Tier 2 (medium hull/turret/track chunks + remaining attached parts)
//   - Tier 2 (medium chunk)-> Tier 3 (small fading scrap shards)
func (w *World) breakApart(unitID uint32, cause BreakCause) {
	u, ok := w.units[unitID]
	if !ok {
		return
	}

	uDef := w.gd.Units.Units[u.TypeKey]
	st, hasBody := w.phys.Body(u.BodyID)
	baseVel := u.Vel
	baseAngVel := 0.0
	baseVZ := u.VZ
	if hasBody {
		baseVel = st.Vel
		baseAngVel = st.AngVel
		baseVZ = st.VZ
	}
	parentPos := u.Pos
	parentRadius := u.Radius
	hasBlastPos := u.hasBlastPos
	blastPos := u.lastBlastPos
	hitDir := u.lastHitDir
	if hitDir.LenSq() < 1e-4 {
		hitDir = vec.FromAngle(w.randUnit() * 2 * math.Pi)
	}
	hitPow := math.Max(0.45, u.lastHitStrength)
	fwd := vec.FromAngle(u.Angle)
	right := fwd.Perp()
	scaleR := uDef.Radius / 1.5 // 1.0 for light, 1.33 for med, 2.0 for heavy

	if u.PartKind.IsRockPart() {
		w.breakApartRock(u, cause, baseVel, baseVZ, parentPos, parentRadius, hasBlastPos, blastPos, hitPow)
		return
	}

	switch u.BreakTier {
	case 0:
		// --- TIER 0 -> TIER 1: Living tank breaks into scorched wreck hull + flying turret (+ track/gun) ---
		origParts := u.Parts
		remainingParts := origParts &^ (MaskTurret | MaskGun)
		detachTrack := hitPow > 0.50 && (origParts.Has(MaskTrackLeft) || origParts.Has(MaskTrackRight))
		detachedTrackKind := PartAssembled
		if detachTrack {
			// Rip off the far-side track (pushed outward away from the blast)
			if hitDir.Dot(right) >= 0 && origParts.Has(MaskTrackRight) {
				remainingParts &^= MaskTrackRight
				detachedTrackKind = PartTrackRight
			} else if origParts.Has(MaskTrackLeft) {
				remainingParts &^= MaskTrackLeft
				detachedTrackKind = PartTrackLeft
			}
		}

		// 1. Convert main body into persistent Tier-1 Wreck Hull
		delete(w.bodyToUnit, u.BodyID)
		w.phys.RemoveBody(u.BodyID)

		wreckMass := uDef.Mass * 0.58
		newBody := w.phys.AddBody(phys.BodySpec{
			Shape:       phys.ShapeBox,
			Radius:      uDef.Radius,
			Mass:        wreckMass,
			Friction:    1.10,
			Restitution: 0.06,
			SizeClass:   uDef.Class,
			Pos:         u.Pos,
			Angle:       u.Angle,
			Z:           u.Z,
			StartAir:    u.Airborne,
		})
		hullVel := baseVel
		if cause == BreakExternalBlast && hasBlastPos {
			out := parentPos.Sub(blastPos)
			if out.Len() > parentRadius*0.55 {
				outDir := out.Norm()
				if d := hullVel.Dot(outDir); d < 0 {
					hullVel = hullVel.Sub(outDir.Scale(d))
				}
			}
		}
		w.phys.SetBodyMotion(newBody, hullVel, baseAngVel, baseVZ, u.Airborne)

		u.BodyID = newBody
		u.Wreck = true
		u.Team = -1
		u.PartKind = PartWreckHull
		u.Parts = remainingParts
		u.BreakTier = 1
		u.Mass = wreckMass
		u.MaxHP = math.Max(45.0, uDef.HP*0.55)
		u.HP = u.MaxHP
		u.FadeTimer = 0 // persistent!
		w.bodyToUnit[newBody] = u.ID

		// 2. Launch detached Turret (with Gun attached unless point-blank blast snaps the barrel!)
		if origParts.Has(MaskTurret) {
			turParts := MaskTurret
			snapGun := false
			if origParts.Has(MaskGun) {
				if hitPow > 0.84 {
					snapGun = true
				} else {
					turParts |= MaskGun
				}
			}
			turPos := parentPos.Add(hitDir.Scale(0.35))
			turMass := uDef.Mass * 0.24
			// Spawn turret cleanly above the hull's BodyHeight so the 2D overlap solver never
			// ejects it backward off its own parent wreck hull!
			turZ := u.Z + math.Max(1.95, uDef.Radius*1.18)
			turVel, turVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, turPos, baseVel, baseVZ, turMass, 1.35)
			w.spawnDebrisPart(
				u.TypeKey, PartTurret, turParts, 1,
				turPos, turZ, u.TurretAngle,
				turVel, w.randSigned()*5.5, turVZ,
				w.randSigned()*6.5, w.randSigned()*5.5,
				uDef.Radius*0.58, vec.V2(uDef.Radius*0.58, uDef.Radius*0.48),
				turMass, math.Max(30.0, uDef.HP*0.35),
			)
			if snapGun {
				gunPos := parentPos.Add(fwd.Scale(uDef.Radius * 0.70))
				gunMass := uDef.Mass * 0.08
				gunVel, gunVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, gunPos, baseVel, baseVZ, gunMass, 1.15)
				w.spawnDebrisPart(
					u.TypeKey, PartGun, MaskGun, 2,
					gunPos, turZ+0.95, u.TurretAngle,
					gunVel, w.randSigned()*7.0, gunVZ,
					w.randSigned()*8.0, w.randSigned()*6.0,
					uDef.Radius*0.42, vec.V2(uDef.Radius*0.60, 0.22*scaleR),
					gunMass, 22.0,
				)
			}
		}

		// 3. Launch detached Track assembly outward cleanly outside the hull footprint
		if detachedTrackKind != PartAssembled {
			sideSign := 1.0
			tMask := MaskTrackRight
			if detachedTrackKind == PartTrackLeft {
				sideSign = -1.0
				tMask = MaskTrackLeft
			}
			tPos := parentPos.Add(right.Scale(sideSign * (uDef.Radius*0.95 + 0.30*scaleR)))
			tMass := uDef.Mass * 0.14
			tVel, tVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, tPos, baseVel, baseVZ, tMass, 0.90)
			w.spawnDebrisPart(
				u.TypeKey, detachedTrackKind, tMask, 1,
				tPos, u.Z+0.35, u.Angle+sideSign*0.15,
				tVel, w.randSigned()*4.5, tVZ,
				w.randSigned()*5.0, w.randSigned()*6.0,
				uDef.Radius*0.55, vec.V2(uDef.Radius*0.85, 0.22*scaleR),
				tMass, math.Max(22.0, uDef.HP*0.25),
			)
		}

	case 1:
		// --- TIER 1 -> TIER 2: Wreck hull, turret, or track shatters into persistent medium chunks ---
		pos, z, ang, typeKey, kind, parts := u.Pos, u.Z, u.Angle, u.TypeKey, u.PartKind, u.Parts
		w.removeUnit(unitID)

		switch kind {
		case PartWreckHull:
			// Separate front/rear & tracks cleanly so sibling chunks don't overlap-eject backward
			frontPos := pos.Add(fwd.Scale(uDef.Radius * 0.56))
			rearPos := pos.Sub(fwd.Scale(uDef.Radius * 0.56))
			fMass := uDef.Mass * 0.22
			frontVel, frontVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, frontPos, baseVel, baseVZ, fMass, 0.95)
			rearVel, rearVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, rearPos, baseVel, baseVZ, fMass, 0.90)

			w.spawnDebrisPart(
				typeKey, PartHullFront, MaskHull, 2,
				frontPos, z+0.35, ang+w.randSigned()*0.2,
				frontVel, w.randSigned()*5.0, frontVZ,
				w.randSigned()*6.5, w.randSigned()*5.5,
				uDef.Radius*0.52, vec.V2(uDef.Radius*0.44, uDef.Radius*0.56),
				fMass, math.Max(26.0, uDef.HP*0.28),
			)
			w.spawnDebrisPart(
				typeKey, PartHullRear, MaskHull, 2,
				rearPos, z+0.35, ang+w.randSigned()*0.2,
				rearVel, w.randSigned()*5.0, rearVZ,
				w.randSigned()*6.0, w.randSigned()*6.0,
				uDef.Radius*0.52, vec.V2(uDef.Radius*0.44, uDef.Radius*0.56),
				fMass, math.Max(26.0, uDef.HP*0.28),
			)
			if parts.Has(MaskTrackLeft) {
				tlPos := pos.Sub(right.Scale(uDef.Radius*0.92 + 0.25*scaleR))
				tMass := uDef.Mass * 0.12
				tlVel, tlVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, tlPos, baseVel, baseVZ, tMass, 0.85)
				w.spawnDebrisPart(
					typeKey, PartTrackLeft, MaskTrackLeft, 2,
					tlPos, z+0.3, ang-0.15,
					tlVel, w.randSigned()*5.5, tlVZ,
					w.randSigned()*6.0, w.randSigned()*7.0,
					uDef.Radius*0.48, vec.V2(uDef.Radius*0.80, 0.22*scaleR),
					tMass, 22.0,
				)
			}
			if parts.Has(MaskTrackRight) {
				trPos := pos.Add(right.Scale(uDef.Radius*0.92 + 0.25*scaleR))
				tMass := uDef.Mass * 0.12
				trVel, trVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, trPos, baseVel, baseVZ, tMass, 0.85)
				w.spawnDebrisPart(
					typeKey, PartTrackRight, MaskTrackRight, 2,
					trPos, z+0.3, ang+0.15,
					trVel, w.randSigned()*5.5, trVZ,
					w.randSigned()*6.0, w.randSigned()*7.0,
					uDef.Radius*0.48, vec.V2(uDef.Radius*0.80, 0.22*scaleR),
					tMass, 22.0,
				)
			}
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.4, baseVel, baseVZ, hitPow, cause, 2, scaleR)

		case PartTurret:
			if parts.Has(MaskGun) {
				gunPos := pos.Add(fwd.Scale(uDef.Radius * 0.55))
				gunMass := uDef.Mass * 0.08
				gunVel, gunVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, gunPos, baseVel, baseVZ, gunMass, 1.15)
				w.spawnDebrisPart(
					typeKey, PartGun, MaskGun, 2,
					gunPos, z+1.0, ang,
					gunVel, w.randSigned()*7.5, gunVZ,
					w.randSigned()*8.0, w.randSigned()*6.0,
					uDef.Radius*0.40, vec.V2(uDef.Radius*0.60, 0.20*scaleR),
					gunMass, 20.0,
				)
			}
			for i := 0; i < 2; i++ {
				side := -1.0
				if i == 1 {
					side = 1.0
				}
				cPos := pos.Add(right.Scale(side * uDef.Radius * 0.42))
				cMass := uDef.Mass * 0.09
				cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 1.05)
				w.spawnDebrisPart(
					typeKey, PartTurretChunk, MaskTurret, 2,
					cPos, z+0.35, ang+side*0.35,
					cVel, w.randSigned()*6.5, cVZ,
					w.randSigned()*7.5, w.randSigned()*7.5,
					uDef.Radius*0.35, vec.V2(uDef.Radius*0.36, uDef.Radius*0.28),
					cMass, 20.0,
				)
			}
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.4, baseVel, baseVZ, hitPow, cause, 1, scaleR)

		case PartTrackLeft, PartTrackRight:
			for i := 0; i < 2; i++ {
				s := -1.0
				if i == 1 {
					s = 1.0
				}
				cPos := pos.Add(fwd.Scale(s * uDef.Radius * 0.50))
				cMass := uDef.Mass * 0.06
				cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.90)
				w.spawnDebrisPart(
					typeKey, PartTrackSegment, MaskTrackLeft, 2,
					cPos, z+0.3, ang+s*0.25,
					cVel, w.randSigned()*6.0, cVZ,
					w.randSigned()*7.0, w.randSigned()*7.0,
					uDef.Radius*0.34, vec.V2(uDef.Radius*0.38, 0.22*scaleR),
					cMass, 18.0,
				)
			}

		default:
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.3, baseVel, baseVZ, hitPow, cause, 2, scaleR)
		}

	case 2:
		// --- TIER 2 -> TIER 3: Medium chunks shatter into small scrap shards that gradually disappear ---
		z, typeKey := u.Z, u.TypeKey
		w.removeUnit(unitID)
		count := 2
		if uDef.Radius >= 2.5 {
			count = 3
		}
		w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.25, baseVel, baseVZ, hitPow, cause, count, scaleR)
	}
}

func (w *World) spawnScrapBurst(
	typeKey string,
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	z float64,
	baseVel vec.Vec2,
	baseVZ float64,
	hitPow float64,
	cause BreakCause,
	count int,
	scaleR float64,
) {
	kinds := [3]PartKind{PartScrapA, PartScrapB, PartScrapC}
	for i := 0; i < count; i++ {
		dir := w.randDir()
		ang := w.randUnit() * 2.0 * math.Pi
		sPos := parentPos.Add(dir.Scale(0.35 + w.randUnit()*0.4))
		sMass := 1.8 + w.randUnit()*1.4
		vel, vz := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, sPos, baseVel, baseVZ, sMass, 1.0)
		r := (0.34 + w.randUnit()*0.18) * math.Min(1.45, 0.85+scaleR*0.28)
		w.spawnDebrisPart(
			typeKey, kinds[int(w.nextRand()%3)], 0, 3,
			sPos, z, ang,
			vel, w.randSigned()*9.0, vz,
			w.randSigned()*10.0, w.randSigned()*10.0,
			r, vec.V2(r*1.1, r*0.75),
			sMass, 12.0,
		)
	}
}

func (w *World) spawnRockPiece(
	kind PartKind,
	tier uint8,
	pos vec.Vec2,
	z float64,
	radius float64,
	height float64,
	vel vec.Vec2,
	angVel float64,
	vz float64,
	mass float64,
	hp float64,
) uint32 {
	id := w.spawnDebrisPart(
		"boulder", kind, 0, tier,
		pos, z, w.randUnit()*2.0*math.Pi,
		vel, angVel, vz,
		w.randSigned()*7.5, w.randSigned()*7.5,
		radius, vec.V2(radius*0.95, radius*0.85),
		mass, hp,
	)
	if u := w.units[id]; u != nil {
		u.ShapeVariant = uint8(w.nextRand() % 3)
		u.Height = height
	}
	return id
}

// breakApartRock performs progressive 3-tier stone breakup using directional blast splash:
//   - Tier 0 (static PartRockOutcrop) -> 3 persistent dynamic PartBoulder chunks + 3 fading gravel shards
//   - Tier 1 (dynamic PartBoulder)    -> 2-3 persistent dynamic PartRockMedium chunks + 2 fading gravel shards
//   - Tier 2 (dynamic PartRockMedium) -> 2-3 small non-blocking Tier-3 PartRockShard gravel (fades out)
func (w *World) breakApartRock(
	u *Unit,
	cause BreakCause,
	baseVel vec.Vec2,
	baseVZ float64,
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	hitPow float64,
) {
	id := u.ID
	z := u.Z
	origR := math.Max(1.0, u.Radius)
	origH := math.Max(1.0, u.Height)
	kind := u.PartKind
	w.removeUnit(id)

	var outward vec.Vec2
	if cause == BreakExternalBlast && hasBlastPos && parentPos.Dist(blastPos) > 0.1 {
		outward = parentPos.Sub(blastPos).Norm()
	} else {
		outward = w.randDir()
	}
	perp := outward.Perp()

	spawnGravel := func(count int, baseScale float64) {
		for i := 0; i < count; i++ {
			off := outward.Scale(0.2 + w.randUnit()*0.6).Add(perp.Scale(w.randSigned() * origR * 0.55))
			sPos := parentPos.Add(off)
			sMass := 2.0 + w.randUnit()*1.4
			sVel, sVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, sPos, baseVel, baseVZ, sMass, 1.05)
			r := (0.35 + w.randUnit()*0.20) * baseScale
			w.spawnRockPiece(PartRockShard, 3, sPos, z+0.35, r, r*1.1, sVel, w.randSigned()*9.5, sVZ, sMass, 12.0)
		}
	}

	switch kind {
	case PartRockOutcrop:
		// Split large anchored outcrop into 3 non-overlapping pushable boulders + 3 gravel shards
		offsets := [3]vec.Vec2{
			outward.Scale(origR * 0.55),
			perp.Scale(origR * 0.62).Add(outward.Scale(origR * 0.12)),
			perp.Scale(-origR * 0.62).Add(outward.Scale(origR * 0.12)),
		}
		for _, off := range offsets {
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*(0.42+w.randUnit()*0.10), 1.3, 2.3)
			cH := vec.Clamp(origH*(0.50+w.randUnit()*0.14), 1.6, 3.4)
			cMass := 36.0 + w.randUnit()*18.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.95)
			w.spawnRockPiece(PartBoulder, 1, cPos, z+0.4, cR, cH, cVel, w.randSigned()*5.0, cVZ, cMass, 165.0)
		}
		spawnGravel(3, 1.15)

	case PartBoulder:
		// Split dynamic boulder into 3 persistent medium fractured stones + 2 gravel shards
		count := 3
		if origR < 1.6 {
			count = 2
		}
		for i := 0; i < count; i++ {
			ang := float64(i)*(2.0*math.Pi/float64(count)) + w.randSigned()*0.3
			off := outward.Scale(math.Abs(math.Cos(ang))*origR*0.48 + 0.15).Add(perp.Scale(math.Sin(ang) * origR * 0.58))
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*(0.48+w.randUnit()*0.10), 0.78, 1.35)
			cH := vec.Clamp(origH*(0.55+w.randUnit()*0.15), 0.95, 1.9)
			cMass := 14.0 + w.randUnit()*8.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 1.0)
			w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.35, cR, cH, cVel, w.randSigned()*6.5, cVZ, cMass, 85.0)
		}
		spawnGravel(2, 1.0)

	case PartRockMedium:
		// Split medium stone into 3 small non-blocking gravel shards that gradually fade out
		spawnGravel(3, 0.95)
	}
}

func settleAngle(a, rate float64) float64 {
	// Wrap to [-pi, pi] and decay smoothly toward 0 (flat resting attitude)
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	if math.Abs(a) < 0.02 {
		return 0
	}
	return a * math.Max(0, 1.0-rate)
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

// unitSuspension returns normalized suspension parameters and impulse compliance (travel/sqrt(stiffness)).
func (w *World) unitSuspension(u *Unit) (stiffness, damping, travel, compliance float64) {
	uDef, ok := w.gd.Units.Units[u.TypeKey]
	if ok && uDef.Suspension.Stiffness > 0 {
		stiffness = uDef.Suspension.Stiffness
		damping = uDef.Suspension.Damping
		travel = uDef.Suspension.Travel
	}
	if stiffness <= 0 {
		stiffness = 1.0
	}
	if damping <= 0 {
		damping = 0.28
	}
	if travel <= 0 {
		travel = 1.0
	}
	compliance = travel / math.Sqrt(stiffness)
	return stiffness, damping, travel, compliance
}

// terrainRipple evaluates a smooth deterministic multi-frequency spatial bump field in [-1, 1]
// so rolling tracks sample physically coherent ground unevenness at their world positions.
func terrainRipple(p vec.Vec2) float64 {
	v1 := math.Sin(p.X*1.35+0.4) * math.Cos(p.Y*1.22-0.7)
	v2 := math.Sin((p.X*0.78+p.Y*0.91)*2.45+1.3) * 0.65
	v3 := math.Cos((p.X*1.12-p.Y*0.64)*3.80-0.5) * 0.35
	return (v1 + v2 + v3) * 0.5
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
