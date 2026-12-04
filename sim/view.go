package sim

import (
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// CommandKind identifies a player, AI, or sandbox command applied at the start of a tick.
type CommandKind uint8

const (
	CmdNone CommandKind = iota
	CmdMove
	CmdAttack
	CmdAttackMove
	CmdAttackGround
	CmdStop
	CmdHoldPosition
	CmdQueueUnit
	CmdDequeueUnit
	CmdSetRally
	CmdBuildDefence
	// Sandbox commands (still routed through Command so determinism and replay stay intact)
	CmdSandboxSpawn
	CmdSandboxBlast
	CmdSandboxClear
)

// OrderKind describes a living unit's current high-level order.
type OrderKind uint8

const (
	OrderNone OrderKind = iota
	OrderMove
	OrderAttackMove
	OrderAttackUnit
	OrderAttackGround
	OrderHoldPosition
)

// Order is a single queued or active unit command.
type Order struct {
	Kind         OrderKind
	Target       vec.Vec2
	TargetUnitID uint32
}

// Command is the sole interface for mutating simulation state.
type Command struct {
	Tick         int64
	Player       int
	Kind         CommandKind
	UnitIDs      []uint32
	Target       vec.Vec2
	TargetUnitID uint32  // optional enemy/target unit ID for CmdAttack
	Arg          string  // unit type key for CmdSandboxSpawn / CmdQueueUnit / CmdBuildDefence
	Value        float64 // optional scalar (e.g. initial heading or blast scale)
	Queue        bool
}

// UnitSnapshot is a read-only view of one living vehicle, wreck, detached part, or scrap shard,
// carrying both previous-tick and current-tick poses so the client interpolates smoothly at 60+ fps.
type UnitSnapshot struct {
	ID              uint32
	Kind            EntityKind
	TypeKey         string
	Team            int // 0 = player 0 (blue), 1 = player 1 (red), -1 = neutral/wreck
	Wreck           bool
	PartKind        PartKind
	Parts           PartMask // attached sub-parts (Hull, TrackLeft, TrackRight, Turret, Gun)
	BreakTier       uint8    // 0 = intact vehicle/outcrop, 1 = major wreck/boulder, 2 = medium chunk, 3 = small fading scrap
	ShapeVariant    uint8    // visual shape variant (0..2 for irregular fractured rocks / building tones)
	Height          float64  // visual height (used by rocks/boulders/buildings)
	HalfExtents     vec.Vec2 // half-width/half-length for rectangular PartBuilding obstacles
	HP              float64
	MaxHP           float64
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
	SuspZ           float64 // vertical hull+turret bounce on suspension springs (tracks stay grounded)
	PrevSuspZ       float64
	SuspPitch       float64 // hull+turret suspension pitch rock (radians)
	PrevSuspPitch   float64
	SuspRoll        float64 // hull+turret suspension roll rock (radians)
	PrevSuspRoll    float64
	Scale           float64 // 1.0 normally; fades 1.0 -> 0.0 for Tier-3 scrap before removal
	PrevScale       float64
	Recoil          float64 // 0..1 primary/left gun barrel recoil kickback (decays after firing)
	PrevRecoil      float64
	Recoil2         float64 // 0..1 secondary/right gun barrel recoil kickback (twin cannons)
	PrevRecoil2     float64
	VZ              float64
	Airborne        bool
	Sinking         bool
	SinkProgress    float64 // 0..1 while over-depth flooding
	WaterDepth      float64 // water depth above riverbed at unit position (0 on dry land)
	Order           Order
	Waypoints       []vec.Vec2 // remaining active path waypoints (for selected-unit order overlay)
	OrderQueue      []Order    // Shift-queued follow-up orders
}

// SuspensionInstability returns a 0..1 measure of current hull pitch/roll/bounce displacement
// (available for Milestone 4 moving-shot sway / stabilizer rules).
func (u UnitSnapshot) SuspensionInstability() float64 {
	mag := u.SuspZ*u.SuspZ*6.0 + u.SuspPitch*u.SuspPitch*18.0 + u.SuspRoll*u.SuspRoll*18.0
	if mag <= 0 {
		return 0
	}
	v := mag
	if v > 1.0 {
		v = 1.0
	}
	return v
}

// BlastEvent describes a recent explosion or water-plunge splash for short-lived visual effects.
type BlastEvent struct {
	Tick       int64
	Pos        vec.Vec2
	Z          float64
	Radius     float64
	InWater    bool // true when detonated in water or triggered by a water plunge
	SplashOnly bool // true for non-explosive water entry splashes (cliff plunge / fast entry)
}

// ProjectileSnapshot is a read-only interpolated view of one in-flight ballistic shell.
type ProjectileSnapshot struct {
	ID          uint32
	Kind        string
	WeaponKey   string
	Team        int
	StartPos    vec.Vec2
	Pos         vec.Vec2
	PrevPos     vec.Vec2
	Z           float64
	PrevZ       float64
	Vel         vec.Vec2
	VZ          float64
	BlastRadius float64
}

// ShotEvent describes a recent weapon firing event for client muzzle flashes and gun smoke.
type ShotEvent struct {
	Tick        int64
	ShooterID   uint32
	Team        int
	WeaponKey   string
	Pos         vec.Vec2
	Z           float64
	Angle       float64
	BlastRadius float64
}

// View is the read-only interface exposed by sim to the client renderer and UI.
type View interface {
	Tick() int64
	Terrain() *terrain.Terrain
	GameData() *data.GameData
	SectorOwner(sectorID int) int // -1 neutral, 0 player 0, 1 player 1
	Units() []UnitSnapshot
	Projectiles() []ProjectileSnapshot
	RecentBlasts() []BlastEvent
	RecentShots() []ShotEvent
	BackendName() string
}

// StaticView is a minimal read-only View backed by a loaded Terrain (used when viewing
// static maps without a running World).
type StaticView struct {
	terrain *terrain.Terrain
	gd      *data.GameData
	owners  []int
}

// NewStaticView creates a read-only sim.View for viewing a map.
func NewStaticView(ter *terrain.Terrain, gd *data.GameData) *StaticView {
	owners := make([]int, len(ter.Meta.Sectors))
	for i, s := range ter.Meta.Sectors {
		owners[i] = s.HomePlayer
	}
	return &StaticView{
		terrain: ter,
		gd:      gd,
		owners:  owners,
	}
}

func (v *StaticView) Tick() int64               { return 0 }
func (v *StaticView) Terrain() *terrain.Terrain { return v.terrain }
func (v *StaticView) GameData() *data.GameData  { return v.gd }
func (v *StaticView) SectorOwner(sectorID int) int {
	if sectorID < 0 || sectorID >= len(v.owners) {
		return -1
	}
	return v.owners[sectorID]
}
func (v *StaticView) Units() []UnitSnapshot {
	if v.terrain == nil || len(v.terrain.Meta.Obstacles) == 0 {
		return nil
	}
	out := make([]UnitSnapshot, 0, len(v.terrain.Meta.Obstacles))
	for _, obs := range v.terrain.Meta.Obstacles {
		if obs.Type != "rock" && obs.Type != "boulder" {
			continue
		}
		z := v.terrain.HeightAt(obs.Pos.X, obs.Pos.Y)
		kind := PartRockOutcrop
		if obs.Type == "boulder" || obs.Scale <= 2.4 {
			kind = PartBoulder
		}
		ang := float64((obs.ID*37)%360) * 0.0174532925
		out = append(out, UnitSnapshot{
			ID:           uint32(obs.ID),
			Kind:         EntityObstacle,
			TypeKey:      obs.Type,
			Team:         -1,
			Wreck:        true,
			PartKind:     kind,
			ShapeVariant: uint8(obs.ID % 3),
			Radius:       obs.Scale,
			Height:       obs.Height,
			Pos:          obs.Pos,
			PrevPos:      obs.Pos,
			Z:            z,
			PrevZ:        z,
			Angle:        ang,
			PrevAngle:    ang,
			Scale:        1.0,
			PrevScale:    1.0,
		})
	}
	return out
}
func (v *StaticView) Projectiles() []ProjectileSnapshot { return nil }
func (v *StaticView) RecentBlasts() []BlastEvent        { return nil }
func (v *StaticView) RecentShots() []ShotEvent          { return nil }
func (v *StaticView) BackendName() string               { return "none" }
