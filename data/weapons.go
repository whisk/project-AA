package data

// FacingArmorConfig holds directional armour damage multipliers and arc widths (degrees).
// Defaults when FrontDeg / RearDeg are omitted: FrontDeg = 150 (±75°), RearDeg = 90 (±45°), Sides = 60° + 60°.
type FacingArmorConfig struct {
	Front    float64 `json:"front"`
	Side     float64 `json:"side"`
	Rear     float64 `json:"rear"`
	FrontDeg float64 `json:"frontDeg,omitempty"`
	RearDeg  float64 `json:"rearDeg,omitempty"`
}

func (fa FacingArmorConfig) EffectiveFrontDeg() float64 {
	if fa.FrontDeg > 0 {
		return fa.FrontDeg
	}
	return 150.0
}

func (fa FacingArmorConfig) EffectiveRearDeg() float64 {
	if fa.RearDeg > 0 {
		return fa.RearDeg
	}
	return 90.0
}

// AccuracyConfig controls ballistic dispersion and static bracketing/zeroing-in accuracy gain.
type AccuracyConfig struct {
	ZeroInMoveTolerance      float64 `json:"zeroInMoveTolerance"`                // max displacement (units) for shooter & target to keep zeroing in
	ZeroInFactorPerShot      float64 `json:"zeroInFactorPerShot"`                // spread multiplier per consecutive ranged shot (< 1 tightens)
	ZeroInMinMult            float64 `json:"zeroInMinMult"`                      // floor on zeroed-in spread multiplier
	MovingSpreadBonus        float64 `json:"movingSpreadBonus"`                  // fractional extra spread while moving/bouncing
	ElevationSpreadRatio     float64 `json:"elevationSpreadRatio"`               // vertical pitch spread relative to horizontal yaw spread
	RobotBallisticSpreadMult float64 `json:"robotBallisticSpreadMult,omitempty"` // extra spread multiplier when direct-fire cannons target agile robots (default 1.45)
	RobotZeroInMinMult       float64 `json:"robotZeroInMinMult,omitempty"`       // higher zero-in floor when cannons target agile robots (default 0.65)
}

func (a AccuracyConfig) EffectiveRobotBallisticSpreadMult() float64 {
	if a.RobotBallisticSpreadMult > 0 {
		return a.RobotBallisticSpreadMult
	}
	return 1.45
}

func (a AccuracyConfig) EffectiveRobotZeroInMinMult() float64 {
	if a.RobotZeroInMinMult > 0 {
		return a.RobotZeroInMinMult
	}
	return 0.65
}

// CoverConfig configures directional obstacle cover and forest canopy concealment (robots only).
type CoverConfig struct {
	TreeDamageMult    float64 `json:"treeDamageMult,omitempty"`    // incoming damage multiplier behind tree cover (default 0.65)
	WallDamageMult    float64 `json:"wallDamageMult,omitempty"`    // incoming damage multiplier behind wall/ruin/building cover (default 0.55)
	CoverRadiusPad    float64 `json:"coverRadiusPad,omitempty"`    // max distance from obstacle boundary to count as hugging cover (default 3.2)
	CoverConeCos      float64 `json:"coverConeCos,omitempty"`      // min cos(angle) between robot->cover and robot->threat vectors (default 0.35)
	CanopySightMult   float64 `json:"canopySightMult,omitempty"`   // enemy sight multiplier against concealed robot under tree canopy (default 0.38)
	CanopyMinSpotDist float64 `json:"canopyMinSpotDist,omitempty"` // close-range floor at which concealed robot is always spotted (default 20.0)
	FireRevealSec     float64 `json:"fireRevealSec,omitempty"`     // seconds a firing robot stays revealed in canopy (default 2.0)
}

func (w WeaponsConfig) EffectiveCover() CoverConfig {
	c := w.Cover
	if c.TreeDamageMult <= 0 {
		c.TreeDamageMult = 0.65
	}
	if c.WallDamageMult <= 0 {
		c.WallDamageMult = 0.55
	}
	if c.CoverRadiusPad <= 0 {
		c.CoverRadiusPad = 3.2
	}
	if c.CoverConeCos <= 0 {
		c.CoverConeCos = 0.35
	}
	if c.CanopySightMult <= 0 {
		c.CanopySightMult = 0.38
	}
	if c.CanopyMinSpotDist <= 0 {
		c.CanopyMinSpotDist = 20.0
	}
	if c.FireRevealSec <= 0 {
		c.FireRevealSec = 2.0
	}
	return c
}

// WeaponDef describes a weapon.
type WeaponDef struct {
	Kind          string  `json:"kind"`
	Range         float64 `json:"range"`
	MinRange      float64 `json:"minRange"`
	Damage        float64 `json:"damage"`
	ArmoredMult   float64 `json:"armoredMult,omitempty"` // optional damage multiplier vs armored targets (0 or 1 = full; <1 for small-arms MG)
	Salvo         int     `json:"salvo"`
	SalvoDelaySec float64 `json:"salvoDelaySec"` // 0 = simultaneous strictly-parallel salvo; > 0 = staggered alternating barrels / rocket ripple
	SetupSec      float64 `json:"setupSec,omitempty"` // optional deploy/setup delay (s) after stopping before firing (e.g. MLRS)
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
	Cover                       CoverConfig          `json:"cover,omitempty"`
	Weapons                     map[string]WeaponDef `json:"weapons"`
}
