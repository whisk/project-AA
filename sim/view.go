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

// Command is the sole interface for mutating simulation state.
type Command struct {
	Tick    int64
	Player  int
	Kind    CommandKind
	UnitIDs []uint32
	Target  vec.Vec2
	Arg     string  // unit type key for CmdSandboxSpawn / CmdQueueUnit / CmdBuildDefence
	Value   float64 // optional scalar (e.g. initial heading or blast scale)
	Queue   bool
}

// UnitSnapshot is a read-only view of one living vehicle, wreck, detached part, or scrap shard,
// carrying both previous-tick and current-tick poses so the client interpolates smoothly at 60+ fps.
type UnitSnapshot struct {
	ID              uint32
	TypeKey         string
	Team            int // 0 = player 0 (blue), 1 = player 1 (red), -1 = neutral/wreck
	Wreck           bool
	PartKind        PartKind
	Parts           PartMask // attached sub-parts (Hull, TrackLeft, TrackRight, Turret, Gun)
	BreakTier       uint8    // 0 = intact vehicle, 1 = major wreck/part, 2 = medium chunk, 3 = small fading scrap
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
	VZ              float64
	Airborne        bool
	Sinking         bool
	SinkProgress    float64 // 0..1 while submerged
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

// BlastEvent describes a recent explosion for short-lived visual flash/shockwave effects.
type BlastEvent struct {
	Tick   int64
	Pos    vec.Vec2
	Z      float64
	Radius float64
}

// View is the read-only interface exposed by sim to the client renderer and UI.
type View interface {
	Tick() int64
	Terrain() *terrain.Terrain
	GameData() *data.GameData
	SectorOwner(sectorID int) int // -1 neutral, 0 player 0, 1 player 1
	Units() []UnitSnapshot
	RecentBlasts() []BlastEvent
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
func (v *StaticView) Units() []UnitSnapshot      { return nil }
func (v *StaticView) RecentBlasts() []BlastEvent { return nil }
func (v *StaticView) BackendName() string        { return "none" }
