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
	CmdPatrol
	CmdStop
	CmdHoldPosition
	CmdSetFireStance
	CmdSetMoveStance
	CmdQueueUnit
	CmdDequeueUnit
	CmdSetRally
	CmdToggleRepeat
	CmdBuildDefence
	CmdRepair
	// Sandbox commands (still routed through Command so determinism and replay stay intact)
	CmdSandboxSpawn
	CmdSandboxBlast
	CmdSandboxClear
)

// FireStance controls when an armed unit automatically engages enemies.
type FireStance uint8

const (
	FireAtWill FireStance = iota // engage any valid enemy in range (default)
	HoldFire                     // never auto-fire (explicit Attack / Attack-Ground still fires)
)

func (s FireStance) String() string {
	switch s {
	case HoldFire:
		return "Hold Fire"
	default:
		return "Fire at Will"
	}
}

// MoveStance controls autonomous movement leashes (Idle Leash & Moving Leash) and defensive pivoting.
type MoveStance uint8

const (
	MoveManeuver MoveStance = iota // Idle leash = X, Moving leash = 0; opportunistic when idle, stays on route when moving (default)
	MoveHold                       // Idle leash = 0, Moving leash = 0; stays put & locked facing (only briefly yields to passing allies)
	MoveRoam                       // Idle leash = 2X, Moving leash = X; wide opportunistic radius & tactical weave when moving
)

func (s MoveStance) String() string {
	switch s {
	case MoveHold:
		return "Hold"
	case MoveRoam:
		return "Roam"
	default:
		return "Maneuver"
	}
}

// UnitBehavior identifies the unit's current explicit tactical FSM state.
type UnitBehavior uint8

const (
	BehaviorIdle UnitBehavior = iota
	BehaviorTransit
	BehaviorCapturing
	BehaviorEngaging
	BehaviorRepositionLOF
	BehaviorPursuing
	BehaviorKiting
	BehaviorYielding
	BehaviorReturning
	BehaviorUnwedging
	BehaviorRepairing
)

func (b UnitBehavior) String() string {
	switch b {
	case BehaviorTransit:
		return "Transit"
	case BehaviorCapturing:
		return "Capturing"
	case BehaviorEngaging:
		return "Engaging"
	case BehaviorRepositionLOF:
		return "Reposition LOF"
	case BehaviorPursuing:
		return "Pursuing"
	case BehaviorKiting:
		return "Kiting"
	case BehaviorYielding:
		return "Yielding"
	case BehaviorReturning:
		return "Returning"
	case BehaviorUnwedging:
		return "Unwedging"
	case BehaviorRepairing:
		return "Repairing"
	default:
		return "Idle"
	}
}

// OrderKind describes a living unit's current high-level strategic order.
type OrderKind uint8

const (
	OrderNone OrderKind = iota
	OrderMove
	OrderAttackMove
	OrderAttackUnit
	OrderAttackGround
	OrderPatrol
	OrderRepair
)

// Order is a single queued or active unit command.
type Order struct {
	Kind         OrderKind
	Target       vec.Vec2
	TargetUnitID uint32
	FullSpeed    bool    // when true (Alt+right-click), unit moves at its own max speed instead of matching cohort speed
	SpeedCap     float64 // cohort speed cap (u/s) for group speed matching (0 = uncapped)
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
	FullSpeed    bool // Alt+right-click: bypass group speed matching
}

// UnitSnapshot is a read-only view of one living vehicle, wreck, detached part, or scrap shard,
// carrying both previous-tick and current-tick poses so the client interpolates smoothly at 60+ fps.
type UnitSnapshot struct {
	ID              uint32
	Kind            EntityKind
	TypeKey         string
	Team            int // 0 = player 0 (blue), 1 = player 1 (red), -1 = neutral/wreck
	Wreck           bool
	Rusty           bool // ancient pre-placed weathered wreck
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
	Recoil              float64 // 0..1 primary/left gun barrel recoil kickback (decays after firing)
	PrevRecoil          float64
	Recoil2             float64 // 0..1 secondary/right gun barrel recoil kickback (twin cannons)
	PrevRecoil2         float64
	WalkPhase           float64 // continuous deterministic gait phase (radians) for bipedal walkers
	PrevWalkPhase       float64
	WalkBlend           float64 // 0..1 smooth leg-swing amplitude blend (0 = standing, 1 = full stride)
	PrevWalkBlend       float64
	InCover             bool // true when a robot is adjacent to directional cover (tree/wall/ruin/building)
	Concealed           bool // true when a robot is hidden under tree canopy and hasn't fired recently
	VZ              float64
	Airborne        bool
	Sinking         bool
	SinkProgress    float64 // 0..1 while over-depth flooding
	WaterDepth      float64 // water depth above riverbed at unit position (0 on dry land)
	Order             Order
	Behavior          UnitBehavior
	Waypoints         []vec.Vec2 // remaining active path waypoints (for selected-unit order overlay)
	PatrolRoute       []vec.Vec2 // active looping patrol route waypoints (when Order.Kind == OrderPatrol)
	OrderQueue        []Order    // Shift-queued follow-up orders
	FireStance        FireStance
	MoveStance        MoveStance
	UnderConstruction bool       // true while defence turret is being built (fires only once complete)
	BuildProgress     float64    // 0..1 construction progress (turret) or active queue item progress (factory)
	BuildTimeLeftSec  float64    // estimated seconds remaining for active build (accounts for live flow efficiency)
	ReloadRemaining     float64    // seconds remaining until weapon is ready to fire (0 when ready)
	ReloadTotal         float64    // nominal weapon reload duration in seconds (0 if unarmed)
	DeployProgress      float64    // 0..1 weapon setup/deploy progress after stopping (1.0 when ready or SetupSec == 0)
	DeployTotal         float64    // nominal setup/deploy duration in seconds (0 if instant)
	FallProgress        float64    // 0..1 tipping animation progress for felled trees (PartTreeFallen)
	PrevFallProgress    float64
	IsFactory           bool
	IsHQ                bool
	Indestructible      bool
	Collapsed           bool   // true when a destructible facility module is reduced to a repairable rubble shell (offline until 100% HP)
	FacilityID          int    // owning multi-building FacilityComplex ID (0 for standalone HQ/turrets/mobile units)
	FacilityKind        string // "vehicle_factory", "robot_factory", "power_station", "radar", "repair_facility"
	FacilityEfficiency  float64 // 0..1 live complex output ratio (surviving modules / total modules)
	FacilityAlive       int     // intact online modules in this complex
	FacilityTotal       int     // total modules in this complex
	SectorID            int     // home/associated sector ID for HQs and sector facilities (-1 otherwise)
	BuildQueue        []string // queued unit type keys for factories/HQs (max 5)
	RepeatQueue       bool     // true when factory loops completed units back to queue tail
	BuildDrawRate     float64  // flow/sec currently drawn by this factory or under-construction turret
	RallyPos            vec.Vec2
	HasRally            bool
	DoorOpen            float64  // 0..1 factory/HQ bay door openness during rollout
	PrevDoorOpen        float64
	RolloutProgress     float64  // 0..1 newly produced unit bay exit slide progress (1.0 once cleared)
	PrevRolloutProgress float64
	RolloutOrigin       vec.Vec2 // factory bay center from which unit rolled out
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

// SectorSnapshot is a read-only view of one territory sector and its flag capture state.
type SectorSnapshot struct {
	ID              int
	Name            string
	Owner           int     // -1 neutral, 0 player 0 (blue), 1 player 1 (red)
	HomePlayer      int     // -1 capturable, 0/1 permanent home sector
	HasFlag         bool
	FlagPos         vec.Vec2
	Income          float64
	CapturingTeam   int     // -1 if nobody is actively capturing
	CaptureProgress float64 // 0..1
	Contested       bool
}

// EconomySnapshot is a read-only view of one player's flow economy and territory counters.
type EconomySnapshot struct {
	Stored       float64
	Cap          float64
	IncomeRate   float64 // resources/sec from owned sectors
	DemandRate   float64 // resources/sec requested by active factories & turret construction
	SpentRate    float64 // resources/sec actually spent last tick
	Efficiency   float64 // 0..1 (1.0 when demand <= available or demand == 0)
	SectorsOwned int
	TotalSectors int
}

// DominationStatus describes an active domination win countdown (holding all non-enemy-home sectors).
type DominationStatus struct {
	Active       bool    // true while a player holds all required sectors
	Team         int     // 0 or 1 (-1 when inactive)
	RemainingSec float64 // seconds remaining until domination win
	TotalSec     float64 // total hold requirement (e.g. 60 s)
}

// FacilitySnapshot is a read-only view of one multi-building sector facility complex.
type FacilitySnapshot struct {
	ID               int
	Kind             string
	Name             string
	SectorID         int
	Team             int
	Center           vec.Vec2
	ModuleIDs        []uint32
	AliveModules     int
	TotalModules     int
	Efficiency       float64 // 0..1 surviving module output ratio
	PowerOutput      float64 // live energy/s (Power Station)
	MaxPowerOutput   float64
	RadarRadius      float64 // live sweep radius (Radar Complex)
	MaxRadarRadius   float64
	ActiveRepairBays int // intact bay slots (Repair Facility)
	BuildQueue       []string
	BuildProgress    float64
	BuildTimeLeftSec float64
	BuildDrawRate    float64
	RepeatQueue      bool
	RallyPos         vec.Vec2
	HasRally         bool
}

// RadarZoneSnapshot describes an active friendly/enemy Radar sweep circle.
type RadarZoneSnapshot struct {
	FacilityID int
	Team       int
	Center     vec.Vec2
	Radius     float64
}

// RepairLinkSnapshot describes an active repair/welding beam between a Repair Bay or Engineer and its target.
type RepairLinkSnapshot struct {
	SourceID  uint32
	TargetID  uint32
	SourcePos vec.Vec2
	TargetPos vec.Vec2
	Team      int
	FreeBay   bool // true for Repair Facility bay, false for flow-costing Engineer
}

// View is the read-only interface exposed by sim to the client renderer and UI.
type View interface {
	Tick() int64
	Terrain() *terrain.Terrain
	GameData() *data.GameData
	SectorOwner(sectorID int) int // -1 neutral, 0 player 0, 1 player 1
	SectorStates() []SectorSnapshot
	PlayerEconomy(player int) EconomySnapshot
	Domination() DominationStatus
	BuildableUnits() []string
	BuildableUnitsForFactory(factoryTypeKey string) []string
	CanBuildUnit(player int, typeKey string) (ok bool, unlockRemSec float64, reason string)
	CanPlaceDefence(player int, typeKey string, pos vec.Vec2) (bool, string)
	HQAlive(player int) bool
	Winner() int // -1 ongoing, 0 player 0 wins, 1 player 1 wins, 2 draw
	MatchStats() MatchStatsSnapshot
	Units() []UnitSnapshot
	Facilities() []FacilitySnapshot
	RadarZones() []RadarZoneSnapshot
	RepairLinks() []RepairLinkSnapshot
	Bridges() []BridgeSnapshot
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
func (v *StaticView) SectorStates() []SectorSnapshot {
	if v.terrain == nil || len(v.terrain.Meta.Sectors) == 0 {
		return nil
	}
	out := make([]SectorSnapshot, len(v.terrain.Meta.Sectors))
	for i, s := range v.terrain.Meta.Sectors {
		out[i] = SectorSnapshot{
			ID:            s.ID,
			Name:          s.Name,
			Owner:         v.SectorOwner(s.ID),
			HomePlayer:    s.HomePlayer,
			HasFlag:       s.HasFlag && s.HomePlayer < 0,
			FlagPos:       s.FlagPos,
			Income:        s.Income,
			CapturingTeam: -1,
		}
	}
	return out
}
func (v *StaticView) PlayerEconomy(player int) EconomySnapshot {
	return EconomySnapshot{Cap: 1000, Efficiency: 1.0}
}
func (v *StaticView) Domination() DominationStatus {
	return DominationStatus{Team: -1}
}
func (v *StaticView) BuildableUnits() []string {
	return Phase1BuildableUnits
}
func (v *StaticView) BuildableUnitsForFactory(factoryTypeKey string) []string {
	if v.gd != nil {
		if fDef, ok := v.gd.Units.Units[factoryTypeKey]; ok && len(fDef.Produces) > 0 {
			return append([]string(nil), fDef.Produces...)
		}
	}
	return Phase1BuildableUnits
}
func (v *StaticView) CanBuildUnit(player int, typeKey string) (bool, float64, string) {
	return false, 0, "Static map viewer"
}
func (v *StaticView) CanPlaceDefence(player int, typeKey string, pos vec.Vec2) (bool, string) {
	return false, "Static map viewer"
}
func (v *StaticView) HQAlive(player int) bool          { return true }
func (v *StaticView) Winner() int                      { return -1 }
func (v *StaticView) Facilities() []FacilitySnapshot   { return nil }
func (v *StaticView) RadarZones() []RadarZoneSnapshot  { return nil }
func (v *StaticView) RepairLinks() []RepairLinkSnapshot { return nil }
func (v *StaticView) Units() []UnitSnapshot {
	if v.terrain == nil {
		return nil
	}
	out := make([]UnitSnapshot, 0, len(v.terrain.Meta.HQs)+len(v.terrain.Meta.Factories)+len(v.terrain.Meta.Obstacles))
	nextID := uint32(1)
	for _, hq := range v.terrain.Meta.HQs {
		z := v.terrain.HeightAt(hq.Pos.X, hq.Pos.Y)
		r := 6.0
		if v.gd != nil {
			if def, ok := v.gd.Units.Units["hq"]; ok && def.Radius > 0 {
				r = def.Radius
			}
		}
		out = append(out, UnitSnapshot{
			ID:                  nextID,
			Kind:                EntityStructure,
			TypeKey:             "hq",
			Team:                hq.Player,
			PartKind:            PartAssembled,
			Parts:               MaskAllTankParts,
			Radius:              r,
			Pos:                 hq.Pos,
			PrevPos:             hq.Pos,
			Z:                   z,
			PrevZ:               z,
			Scale:               1.0,
			PrevScale:           1.0,
			IsHQ:                true,
			IsFactory:           true,
			SectorID:            hq.SectorID,
			RolloutProgress:     1.0,
			PrevRolloutProgress: 1.0,
		})
		nextID++
	}
	for _, fac := range v.terrain.Meta.Factories {
		z := v.terrain.HeightAt(fac.Pos.X, fac.Pos.Y)
		facKey := "factory"
		r := 4.5
		if fac.Kind == "robot" {
			if v.gd != nil {
				if _, hasRF := v.gd.Units.Units["robot_factory"]; hasRF {
					facKey = "robot_factory"
					r = 3.8
				}
			} else {
				facKey = "robot_factory"
				r = 3.8
			}
		}
		if v.gd != nil {
			if def, ok := v.gd.Units.Units[facKey]; ok && def.Radius > 0 {
				r = def.Radius
			}
		}
		out = append(out, UnitSnapshot{
			ID:                  nextID,
			Kind:                EntityStructure,
			TypeKey:             facKey,
			Team:                v.SectorOwner(fac.SectorID),
			PartKind:            PartAssembled,
			Parts:               MaskAllTankParts,
			Radius:              r,
			Pos:                 fac.Pos,
			PrevPos:             fac.Pos,
			Z:                   z,
			PrevZ:               z,
			Scale:               1.0,
			PrevScale:           1.0,
			IsFactory:           true,
			Indestructible:      true,
			SectorID:            fac.SectorID,
			RolloutProgress:     1.0,
			PrevRolloutProgress: 1.0,
		})
		nextID++
	}
	for _, obs := range v.terrain.Meta.Obstacles {
		z := v.terrain.HeightAt(obs.Pos.X, obs.Pos.Y)
		var kind PartKind
		var halfExt vec.Vec2
		ang := obs.Rotation
		switch obs.Type {
		case "rock":
			if obs.Scale <= 2.4 {
				kind = PartBoulder
			} else {
				kind = PartRockOutcrop
			}
			ang = float64((obs.ID*37)%360) * 0.0174532925
		case "boulder":
			kind = PartBoulder
			ang = float64((obs.ID*37)%360) * 0.0174532925
		case "building":
			kind = PartBuilding
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		case "ruin":
			kind = PartRuin
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		case "foundation":
			kind = PartFoundation
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		case "bush":
			kind = PartBush
		case "reeds":
			kind = PartReeds
		case "wall":
			kind = PartWall
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		case "fence":
			kind = PartFence
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		case "tank_trap":
			kind = PartTankTrap
		case "fuel_tank":
			kind = PartFuelTank
		case "radio_mast":
			kind = PartRadioMast
		case "cargo_prop":
			kind = PartCargoProp
			halfExt = polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
		default:
			continue
		}
		variant := uint8(obs.ID % 6)
		if obs.Type == "cargo_prop" {
			variant = uint8(obs.Variant % 4)
		} else if obs.Type == "fuel_tank" || obs.Type == "radio_mast" {
			variant = uint8(obs.Variant % 2)
		} else if obs.Variant > 0 {
			variant = uint8(obs.Variant)
		} else if kind == PartBuilding || kind == PartRuin || kind == PartFoundation {
			variant = uint8(obs.ID % 9)
		} else if kind == PartBush {
			variant = uint8(obs.ID % 4)
		} else if kind == PartReeds {
			variant = uint8(obs.ID % 3)
		}
		out = append(out, UnitSnapshot{
			ID:                  nextID + uint32(obs.ID),
			Kind:                EntityObstacle,
			TypeKey:             obs.Type,
			Team:                -1,
			Wreck:               true,
			PartKind:            kind,
			ShapeVariant:        variant,
			Radius:              obs.Scale,
			Height:              obs.Height,
			HalfExtents:         halfExt,
			Pos:                 obs.Pos,
			PrevPos:             obs.Pos,
			Z:                   z,
			PrevZ:               z,
			Angle:               ang,
			PrevAngle:           ang,
			Scale:               1.0,
			PrevScale:           1.0,
			DeployProgress:      1.0,
			RolloutProgress:     1.0,
			PrevRolloutProgress: 1.0,
		})
	}
	treeBaseID := nextID + uint32(len(v.terrain.Meta.Obstacles)) + 1000
	for i, tr := range v.terrain.Meta.Trees {
		z := v.terrain.HeightAt(tr.Pos.X, tr.Pos.Y)
		ang := float64((tr.ID*53+i*19)%360) * 0.0174532925
		ch := tr.CanopyHeight
		if ch <= 0 {
			ch = 10.0
		}
		out = append(out, UnitSnapshot{
			ID:                  treeBaseID + uint32(i),
			Kind:                EntityObstacle,
			TypeKey:             "tree",
			Team:                -1,
			Wreck:               true,
			PartKind:            PartTree,
			ShapeVariant:        treeSpeciesVariant(tr.Species, tr.ID+i),
			Radius:              tr.TrunkRadius,
			Height:              ch,
			Pos:                 tr.Pos,
			PrevPos:             tr.Pos,
			Z:                   z,
			PrevZ:               z,
			Angle:               ang,
			PrevAngle:           ang,
			Scale:               1.0,
			PrevScale:           1.0,
			DeployProgress:      1.0,
			RolloutProgress:     1.0,
			PrevRolloutProgress: 1.0,
		})
	}
	return out
}
func (v *StaticView) Bridges() []BridgeSnapshot {
	return buildBridgeSnapshots(v.terrain)
}

func (v *StaticView) Projectiles() []ProjectileSnapshot { return nil }
func (v *StaticView) RecentBlasts() []BlastEvent        { return nil }
func (v *StaticView) RecentShots() []ShotEvent          { return nil }
func (v *StaticView) MatchStats() MatchStatsSnapshot    { return MatchStatsSnapshot{} }
func (v *StaticView) BackendName() string               { return "none" }
