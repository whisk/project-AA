package data

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
)

//go:embed files/*.json files/maps/phase1_main/* files/maps/phase1_tiny/* files/maps/phase1_huge/*
var embeddedFiles embed.FS

// EmbeddedFS exposes the embedded data/files filesystem (JSON definitions and built-in maps).
func EmbeddedFS() fs.FS {
	sub, err := fs.Sub(embeddedFiles, "files")
	if err != nil {
		return embeddedFiles
	}
	return sub
}

// RGB is an 8-bit colour triple stored in JSON.
type RGB [3]uint8

// MovementClass is an extensible enum for unit movement layers (Ground now, Air later).
type MovementClass string

const (
	MovementGround MovementClass = "ground"
	MovementAir    MovementClass = "air"
)

// SizeClass classifies unit physical footprint and clearance rules.
type SizeClass string

const (
	SizeS  SizeClass = "S"
	SizeM  SizeClass = "M"
	SizeL  SizeClass = "L"
	SizeXL SizeClass = "XL"
)

// AllSizeClasses returns size classes in stable ascending order.
var AllSizeClasses = []SizeClass{SizeS, SizeM, SizeL, SizeXL}

// PhysicsConfig holds simulation and terrain-slope parameters.
type PhysicsConfig struct {
	TickRate             int        `json:"tickRate"`
	Substeps             int        `json:"substeps"`
	Gravity              float64    `json:"gravity"`
	GentleMaxSlope       float64    `json:"gentleMaxSlope"`
	MaxSlope             float64    `json:"maxSlope"`
	StepHeight           float64    `json:"stepHeight"`
	HeightLevelUnits     float64    `json:"heightLevelUnits"`
	WaterLevel           float64    `json:"waterLevel"`
	WaterSinkSeconds     float64    `json:"waterSinkSeconds"`
	WreckMassFactor      float64    `json:"wreckMassFactor"`
	WreckLifetimeSeconds float64    `json:"wreckLifetimeSeconds"`
	OverrunMassRatio     float64    `json:"overrunMassRatio"`
	CameraPitchDeg       float64    `json:"cameraPitchDeg"`
	ContourInterval      float64    `json:"contourInterval"`
	HeightBandInterval   float64    `json:"heightBandInterval"`
	SunDir               [3]float64 `json:"sunDir"`
}

// SurfaceSpeed holds speed multipliers by size class and wheeled modifier.
type SurfaceSpeed struct {
	S       float64 `json:"S"`
	M       float64 `json:"M"`
	L       float64 `json:"L"`
	XL      float64 `json:"XL"`
	Wheeled float64 `json:"wheeled"`
}

// SurfaceDef describes a terrain surface type.
type SurfaceDef struct {
	ID        uint8        `json:"id"`
	Name      string       `json:"name"`
	Passable  bool         `json:"passable"`
	Friction  float64      `json:"friction"`
	Roughness float64      `json:"roughness"` // 0.0 (glass-smooth) .. 1.0 (heavy rubble)
	DPS       float64      `json:"dps"`
	Speed     SurfaceSpeed `json:"speed"`
}

// BiomeDef holds rendering colours and base surface for a biome.
type BiomeDef struct {
	BaseSurface string         `json:"baseSurface"`
	Colors      map[string]RGB `json:"colors"`
	HighTint    RGB            `json:"highTint"`
	CliffEdge   RGB            `json:"cliffEdge"`
	WaterDeep   RGB            `json:"waterDeep"`
}

// SurfacesConfig holds all surface types and biome palettes.
type SurfacesConfig struct {
	Surfaces []SurfaceDef        `json:"surfaces"`
	Biomes   map[string]BiomeDef `json:"biomes"`

	ByName map[string]SurfaceDef `json:"-"`
	ByID   []SurfaceDef          `json:"-"`
}

// ObstacleDef describes an obstacle category.
type ObstacleDef struct {
	Height       float64     `json:"height"`
	Destructible bool        `json:"destructible"`
	HP           float64     `json:"hp"`
	Dynamic      bool        `json:"dynamic"`
	Mass         float64     `json:"mass"`
	BlocksVision bool        `json:"blocksVision"`
	BlocksShells bool        `json:"blocksShells"`
	CrushClasses []SizeClass `json:"crushClasses"`
	PushClasses  []SizeClass `json:"pushClasses"`
}

// ObstaclesConfig holds obstacle definitions by type name.
type ObstaclesConfig struct {
	Obstacles map[string]ObstacleDef `json:"obstacles"`
}

// SuspensionDef configures a vehicle's spring-damper suspension feel.
// Higher stiffness reduces bobbing amplitude and speeds up oscillation; higher damping settles faster.
type SuspensionDef struct {
	Stiffness float64 `json:"stiffness"` // spring stiffness multiplier (~0.6 soft .. ~2.4 ultra-stiff)
	Damping   float64 `json:"damping"`   // damping ratio zeta (~0.20 bouncy .. ~0.50 firm)
	Travel    float64 `json:"travel"`    // max vertical/angular travel scale (~0.4 .. ~1.3)
}

// UnitDef describes a unit or structure type.
type UnitDef struct {
	Name            string        `json:"name"`
	Class           SizeClass     `json:"class"`
	Movement        MovementClass `json:"movement"`
	Wheeled         bool          `json:"wheeled"`
	Static          bool          `json:"static"`
	IsEngineer      bool          `json:"isEngineer"`
	IsDefence       bool          `json:"isDefence"`
	IsHQ            bool          `json:"isHQ"`
	IsFactory       bool          `json:"isFactory"`
	FireWhenStopped bool          `json:"fireWhenStopped"`
	Cost            float64       `json:"cost"`
	BuildSec        float64       `json:"buildSec"`
	HP              float64       `json:"hp"`
	Mass            float64       `json:"mass"`
	Radius          float64       `json:"radius"`
	Speed           float64       `json:"speed"`
	Accel           float64       `json:"accel"`    // longitudinal drive acceleration (u/s^2)
	Brake           float64       `json:"brake"`    // longitudinal braking deceleration (u/s^2)
	TurnRate        float64       `json:"turnRate"` // max hull pivot rate (rad/s)
	Sight           float64       `json:"sight"`
	Weapon          string        `json:"weapon"`
	UnlockSec       float64       `json:"unlockSec"`
	MaxPerPlayer    int           `json:"maxPerPlayer"`
	WadeDepth       float64       `json:"wadeDepth"` // max water depth (world units) before engine floods
	Suspension      SuspensionDef `json:"suspension"`
}

// UnitsConfig holds size-class radii and unit definitions.
type UnitsConfig struct {
	SizeClasses map[SizeClass]float64 `json:"sizeClasses"`
	Units       map[string]UnitDef    `json:"units"`
}

// FacingArmorConfig holds directional armour damage multipliers.
type FacingArmorConfig struct {
	Front float64 `json:"front"`
	Side  float64 `json:"side"`
	Rear  float64 `json:"rear"`
}

// AccuracyConfig controls ballistic dispersion and static bracketing/zeroing-in accuracy gain.
type AccuracyConfig struct {
	ZeroInMoveTolerance  float64 `json:"zeroInMoveTolerance"`  // max displacement (units) for shooter & target to keep zeroing in
	ZeroInFactorPerShot  float64 `json:"zeroInFactorPerShot"`  // spread multiplier per consecutive ranged shot (< 1 tightens)
	ZeroInMinMult        float64 `json:"zeroInMinMult"`        // floor on zeroed-in spread multiplier
	MovingSpreadBonus    float64 `json:"movingSpreadBonus"`    // fractional extra spread while moving/bouncing
	ElevationSpreadRatio float64 `json:"elevationSpreadRatio"` // vertical pitch spread relative to horizontal yaw spread
}

// WeaponDef describes a weapon.
type WeaponDef struct {
	Kind          string  `json:"kind"`
	Range         float64 `json:"range"`
	MinRange      float64 `json:"minRange"`
	Damage        float64 `json:"damage"`
	Salvo         int     `json:"salvo"`
	SalvoDelaySec float64 `json:"salvoDelaySec"` // 0 = simultaneous strictly-parallel salvo; > 0 = staggered alternating barrels
	ReloadSec     float64 `json:"reloadSec"`
	ShellSpeed    float64 `json:"shellSpeed"`
	HighArc       bool    `json:"highArc"`
	SpreadRad     float64 `json:"spreadRad"` // base 1-sigma angular dispersion (radians) before zero-in
	BlastRadius   float64 `json:"blastRadius"`
	BlastImpulse  float64 `json:"blastImpulse"`
}

// WeaponsConfig holds weapon definitions and global combat rules.
type WeaponsConfig struct {
	HighGroundRangeBonusPerUnit float64              `json:"highGroundRangeBonusPerUnit"`
	HighGroundRangeBonusCap     float64              `json:"highGroundRangeBonusCap"`
	FacingArmor                 FacingArmorConfig    `json:"facingArmor"`
	Accuracy                    AccuracyConfig       `json:"accuracy"`
	Weapons                     map[string]WeaponDef `json:"weapons"`
}

// EconomyConfig holds flow economy and sector rules.
type EconomyConfig struct {
	StartStored              float64 `json:"startStored"`
	StorageCap               float64 `json:"storageCap"`
	HomeSectorIncome         float64 `json:"homeSectorIncome"`
	SectorIncome             float64 `json:"sectorIncome"`
	MaxDefencesPerSector     int     `json:"maxDefencesPerSector"`
	FlagCaptureRadius        float64 `json:"flagCaptureRadius"`
	FlagCaptureSeconds       float64 `json:"flagCaptureSeconds"`
	FlagNoBuildRadius        float64 `json:"flagNoBuildRadius"`
	BuildStartHPFraction     float64 `json:"buildStartHPFraction"`
	RepairHPPerSec           float64 `json:"repairHPPerSec"`
	RepairCostFraction       float64 `json:"repairCostFraction"`
	BridgeSegmentRebuildCost float64 `json:"bridgeSegmentRebuildCost"`
	BridgeSegmentRebuildSec  float64 `json:"bridgeSegmentRebuildSec"`
	DominationSeconds        float64 `json:"dominationSeconds"`
	FactoryMaxQueue          int     `json:"factoryMaxQueue"`
}

// BasicAIMasteryConfig defines how skilfully the scripted AI manages production, turrets, and reflexes.
type BasicAIMasteryConfig struct {
	DecisionIntervalSec float64  `json:"decisionIntervalSec"`
	MaxFactoriesPerTick int      `json:"maxFactoriesPerTick"` // 0 = unlimited
	QueueDepth          int      `json:"queueDepth"`
	MaxTurretsTotal     int      `json:"maxTurretsTotal"`
	MaxTurretsPerSector int      `json:"maxTurretsPerSector"`
	TurretMinStored     float64  `json:"turretMinStored"`
	TurretMinEfficiency float64  `json:"turretMinEfficiency"`
	HomeDefenseRadius   float64  `json:"homeDefenseRadius"`
	ProductionCycle     []string `json:"productionCycle"`
}

// BasicAIAggressionConfig defines how early and violently the scripted AI expands and attacks.
type BasicAIAggressionConfig struct {
	StartDelaySec       float64 `json:"startDelaySec"`
	CaptureMaxSquads    int     `json:"captureMaxSquads"`
	MaxSectorShare      float64 `json:"maxSectorShare"`      // 0..1 fraction of total sectors AI will expand into
	CaptureEnemySectors bool    `json:"captureEnemySectors"` // false = only capture neutral sectors
	AttackMode          string  `json:"attackMode"`          // "never" | "sector_by_sector" | "relentless"
	AttackArmyValue     float64 `json:"attackArmyValue"`
	RegroupArmyValue    float64 `json:"regroupArmyValue"`
	WaveCooldownSec     float64 `json:"waveCooldownSec"`
}

// AIConfig holds AI timing and tuning parameters.
type AIConfig struct {
	Basic struct {
		Mastery    map[string]BasicAIMasteryConfig    `json:"mastery"`
		Aggression map[string]BasicAIAggressionConfig `json:"aggression"`
	} `json:"basic"`
	Strong struct {
		ReactionDelayTicks    int     `json:"reactionDelayTicks"`
		APMCap                int     `json:"apmCap"`
		StrategyIntervalSec   float64 `json:"strategyIntervalSec"`
		OperationsIntervalSec float64 `json:"operationsIntervalSec"`
		TacticsIntervalTicks  int     `json:"tacticsIntervalTicks"`
		AnalysisIntervalSec   float64 `json:"analysisIntervalSec"`
		BeliefFadeSec         float64 `json:"beliefFadeSec"`
	} `json:"strong"`
}

// GameData bundles all read-only game configuration files.
type GameData struct {
	Physics   PhysicsConfig
	Surfaces  SurfacesConfig
	Obstacles ObstaclesConfig
	Units     UnitsConfig
	Weapons   WeaponsConfig
	Economy   EconomyConfig
	AI        AIConfig
}

// LoadEmbedded loads and validates the embedded data/files/*.json dataset.
func LoadEmbedded() (*GameData, error) {
	return LoadFS(embeddedFiles, "files")
}

// LoadFS loads and validates all data JSON files from fsys under dir.
func LoadFS(fsys fs.FS, dir string) (*GameData, error) {
	gd := &GameData{}
	if err := readJSON(fsys, path.Join(dir, "physics.json"), &gd.Physics); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "surfaces.json"), &gd.Surfaces); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "obstacles.json"), &gd.Obstacles); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "units.json"), &gd.Units); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "weapons.json"), &gd.Weapons); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "economy.json"), &gd.Economy); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "ai.json"), &gd.AI); err != nil {
		return nil, err
	}
	if err := gd.validate(); err != nil {
		return nil, err
	}
	return gd, nil
}

func readJSON(fsys fs.FS, filePath string, dst any) error {
	raw, err := fs.ReadFile(fsys, filePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", filePath, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("parse %s: %w", filePath, err)
	}
	return nil
}

func (gd *GameData) validate() error {
	if gd.Physics.TickRate <= 0 || gd.Physics.Substeps <= 0 {
		return fmt.Errorf("physics: tickRate and substeps must be positive")
	}
	if gd.Physics.GentleMaxSlope <= 0 || gd.Physics.MaxSlope <= gd.Physics.GentleMaxSlope {
		return fmt.Errorf("physics: require 0 < gentleMaxSlope < maxSlope")
	}
	if gd.Physics.HeightLevelUnits <= 0 {
		return fmt.Errorf("physics: heightLevelUnits must be positive")
	}
	if len(gd.Surfaces.Surfaces) == 0 {
		return fmt.Errorf("surfaces: empty surface list")
	}
	gd.Surfaces.ByName = make(map[string]SurfaceDef, len(gd.Surfaces.Surfaces))
	maxID := uint8(0)
	for _, s := range gd.Surfaces.Surfaces {
		if s.Name == "" {
			return fmt.Errorf("surfaces: surface %d has empty name", s.ID)
		}
		if _, dup := gd.Surfaces.ByName[s.Name]; dup {
			return fmt.Errorf("surfaces: duplicate surface name %q", s.Name)
		}
		gd.Surfaces.ByName[s.Name] = s
		if s.ID > maxID {
			maxID = s.ID
		}
	}
	gd.Surfaces.ByID = make([]SurfaceDef, int(maxID)+1)
	seenID := make([]bool, int(maxID)+1)
	for _, s := range gd.Surfaces.Surfaces {
		if seenID[s.ID] {
			return fmt.Errorf("surfaces: duplicate surface id %d", s.ID)
		}
		seenID[s.ID] = true
		gd.Surfaces.ByID[s.ID] = s
	}
	if len(gd.Surfaces.Biomes) == 0 {
		return fmt.Errorf("surfaces: no biomes defined")
	}
	for bName, b := range gd.Surfaces.Biomes {
		if _, ok := gd.Surfaces.ByName[b.BaseSurface]; !ok {
			return fmt.Errorf("biome %q: unknown baseSurface %q", bName, b.BaseSurface)
		}
	}
	for _, sc := range AllSizeClasses {
		if gd.Units.SizeClasses[sc] <= 0 {
			return fmt.Errorf("units: missing size class radius for %s", sc)
		}
	}
	for uKey, u := range gd.Units.Units {
		if u.HP <= 0 || u.Radius <= 0 {
			return fmt.Errorf("unit %q: hp and radius must be positive", uKey)
		}
		if u.Weapon != "" {
			if _, ok := gd.Weapons.Weapons[u.Weapon]; !ok {
				return fmt.Errorf("unit %q: unknown weapon %q", uKey, u.Weapon)
			}
		}
	}
	if gd.Economy.StorageCap < gd.Economy.StartStored || gd.Economy.StorageCap <= 0 {
		return fmt.Errorf("economy: invalid storageCap/startStored")
	}
	if gd.Economy.BuildStartHPFraction <= 0 || gd.Economy.BuildStartHPFraction > 1 {
		return fmt.Errorf("economy: buildStartHPFraction must be in (0,1]")
	}
	for mKey, m := range gd.AI.Basic.Mastery {
		if m.DecisionIntervalSec <= 0 {
			return fmt.Errorf("ai.basic.mastery.%s: decisionIntervalSec must be positive", mKey)
		}
		for _, uKey := range m.ProductionCycle {
			if _, ok := gd.Units.Units[uKey]; !ok {
				return fmt.Errorf("ai.basic.mastery.%s: unknown productionCycle unit %q", mKey, uKey)
			}
		}
	}
	for aKey, a := range gd.AI.Basic.Aggression {
		if a.StartDelaySec < 0 || a.MaxSectorShare <= 0 || a.MaxSectorShare > 1.0 {
			return fmt.Errorf("ai.basic.aggression.%s: invalid startDelaySec/maxSectorShare", aKey)
		}
	}
	return nil
}

// SurfaceID returns the numeric surface ID for name, or 0 if unknown.
func (s *SurfacesConfig) SurfaceID(name string) (uint8, bool) {
	def, ok := s.ByName[name]
	return def.ID, ok
}

// Biome returns the biome palette by name, falling back to temperate.
func (s *SurfacesConfig) Biome(name string) BiomeDef {
	if b, ok := s.Biomes[name]; ok {
		return b
	}
	return s.Biomes["temperate"]
}
