package data

import "fmt"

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
	Armor            string        `json:"armor,omitempty"`            // "soft" (buggies, future robots) or default "armored" (tanks, structures)
	DirectionalArmor bool          `json:"directionalArmor,omitempty"` // front/side/rear facing armor multipliers (tanks only; not buggies/artillery)
	Wheeled         bool          `json:"wheeled"`
	Static          bool          `json:"static"`
	IsEngineer      bool          `json:"isEngineer"`
	IsDefence       bool          `json:"isDefence"`
	IsHQ            bool          `json:"isHQ"`
	IsFactory       bool          `json:"isFactory"`
	FireWhenStopped bool          `json:"fireWhenStopped"`
	ManualFireOnly  bool          `json:"manualFireOnly,omitempty"` // locked to HoldFire; fires only on explicit orders
	Cost            float64       `json:"cost"`
	BuildSec        float64       `json:"buildSec"`
	HP              float64       `json:"hp"`
	Mass            float64       `json:"mass"`
	Radius          float64       `json:"radius"`
	Speed            float64       `json:"speed"`
	ReverseSpeed     float64       `json:"reverseSpeed,omitempty"` // max reverse speed (u/s); defaults to 0.45 * Speed
	Accel            float64       `json:"accel"`                  // longitudinal drive acceleration (u/s^2)
	Brake           float64       `json:"brake"`    // longitudinal braking deceleration (u/s^2)
	TurnRate        float64       `json:"turnRate"` // max hull pivot rate (rad/s)
	Sight           float64       `json:"sight"`
	Weapon          string        `json:"weapon"`
	UnlockSec       float64       `json:"unlockSec"`
	MaxPerPlayer    int           `json:"maxPerPlayer"`
	WadeDepth       float64       `json:"wadeDepth"` // max water depth (world units) before engine floods
	ModelKey        string        `json:"modelKey,omitempty"`
	Suspension      SuspensionDef `json:"suspension"`
}

// EffectiveModelKey returns ModelKey if explicitly specified in units.json, otherwise fallbackTypeKey.
func (u UnitDef) EffectiveModelKey(fallbackTypeKey string) string {
	if u.ModelKey != "" {
		return u.ModelKey
	}
	return fallbackTypeKey
}

// EffectiveReverseSpeed returns ReverseSpeed if configured, otherwise 45% of forward Speed.
func (u UnitDef) EffectiveReverseSpeed() float64 {
	if u.ReverseSpeed > 0 {
		return u.ReverseSpeed
	}
	return u.Speed * 0.45
}

// IsSoftArmor reports whether u is unarmored / soft-skinned (e.g. buggies, infantry/robots),
// taking full damage from small-arms machineguns.
func (u UnitDef) IsSoftArmor() bool {
	return u.Armor == "soft"
}

// UnitsConfig holds size-class radii, tactical leash scale, and unit definitions.
type UnitsConfig struct {
	BaseLeash   float64               `json:"baseLeash,omitempty"` // base idle/moving leash distance X (default 18.0)
	SizeClasses map[SizeClass]float64 `json:"sizeClasses"`
	Units       map[string]UnitDef    `json:"units"`
}

// EffectiveBaseLeash returns the configured base leash distance X (default 18.0).
func (c UnitsConfig) EffectiveBaseLeash() float64 {
	if c.BaseLeash > 0 {
		return c.BaseLeash
	}
	return 18.0
}

func (gd *GameData) validateUnits() error {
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
	return nil
}
