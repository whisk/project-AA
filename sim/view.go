package sim

import (
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// CommandKind identifies a player or AI command applied at the start of a tick.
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
)

// Command is the sole interface for mutating simulation state.
type Command struct {
	Tick    int64
	Player  int
	Kind    CommandKind
	UnitIDs []uint32
	Target  vec.Vec2
	Arg     string
	Queue   bool
}

// View is the read-only interface exposed by sim to the client renderer and UI.
type View interface {
	Tick() int64
	Terrain() *terrain.Terrain
	GameData() *data.GameData
	SectorOwner(sectorID int) int // -1 neutral, 0 player 0, 1 player 1
}

// StaticView is a minimal read-only View backed by a loaded Terrain (used in Milestone 1
// before the full World simulation loop is wired in Milestone 2).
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
