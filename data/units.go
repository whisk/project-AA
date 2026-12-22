package data

import "fmt"

// MovementClass is an extensible enum for unit movement layers (Ground now, Air later).
type MovementClass string

const (
	MovementGround MovementClass = "ground"
	MovementAir    MovementClass = "air"
)

// LocomotionType classifies a unit's physical ground propulsion mechanism.
type LocomotionType string

const (
	LocomotionFoot   LocomotionType = "foot"
	LocomotionWheels LocomotionType = "wheels"
	LocomotionTracks LocomotionType = "tracks"
	LocomotionStatic LocomotionType = "static"
)

// AllMobileLocomotions lists the three mobile ground locomotion types in stable order.
var AllMobileLocomotions = []LocomotionType{LocomotionFoot, LocomotionWheels, LocomotionTracks}

// SizeClass classifies unit physical footprint and clearance rules.
type SizeClass string

const (
	SizeXS SizeClass = "XS"
	SizeS  SizeClass = "S"
	SizeM  SizeClass = "M"
	SizeL  SizeClass = "L"
	SizeXL SizeClass = "XL"
)

// AllSizeClasses returns size classes in stable ascending order.
var AllSizeClasses = []SizeClass{SizeXS, SizeS, SizeM, SizeL, SizeXL}

// SuspensionDef configures a vehicle's spring-damper suspension feel.
// Higher stiffness reduces bobbing amplitude and speeds up oscillation; higher damping settles faster.
type SuspensionDef struct {
	Stiffness float64 `json:"stiffness"` // spring stiffness multiplier (~0.6 soft .. ~2.4 ultra-stiff)
	Damping   float64 `json:"damping"`   // damping ratio zeta (~0.20 bouncy .. ~0.50 firm)
	Travel    float64 `json:"travel"`    // max vertical/angular travel scale (~0.4 .. ~1.3)
}

// UnitDef describes a unit or structure type.
type UnitDef struct {
	Name             string         `json:"name"`
	Class            SizeClass      `json:"class"`
	Movement         MovementClass  `json:"movement"`
	Locomotion       LocomotionType `json:"locomotion"`
	Armor            string         `json:"armor,omitempty"`            // "soft" (buggies, robots) or default "armored" (tanks, structures)
	Robot            bool           `json:"robot,omitempty"`            // true for bipedal foot robots (360° agility, cover/stealth, steeper slopes, scrap-only death)
	DirectionalArmor bool           `json:"directionalArmor,omitempty"` // front/side/rear facing armor multipliers (tanks only; not buggies/artillery/robots)
	Static           bool           `json:"static"`
	IsEngineer       bool           `json:"isEngineer"`
	IsDefence        bool           `json:"isDefence"`
	IsHQ             bool           `json:"isHQ"`
	IsFactory        bool           `json:"isFactory"`
	IsFacilityModule bool           `json:"isFacilityModule,omitempty"` // true for destructible/repairable multi-building facility complex modules
	FacilityKind     string         `json:"facilityKind,omitempty"`     // "vehicle_factory", "robot_factory", "power_station", "radar", "repair_facility"
	PowerOutput      float64        `json:"powerOutput,omitempty"`      // fallback energy/s contributed when intact (if map FacilitySpec.PowerOutput is unset)
	RadarRadius      float64        `json:"radarRadius,omitempty"`      // sensor radius contributed when intact (Radar modules)
	RepairBayRate    float64        `json:"repairBayRate,omitempty"`    // free HP/s repaired per bay slot (Repair Facility)
	RepairBayRadius  float64        `json:"repairBayRadius,omitempty"`  // proximity pad radius for drive-in repairs (default 18.0)
	RepairBaySlots   int            `json:"repairBaySlots,omitempty"`   // simultaneous vehicles/robots repaired per intact repair structure (default 1)
	Produces         []string       `json:"produces,omitempty"`         // optional per-factory buildable unit list (empty falls back to default roster)
	FireWhenStopped  bool           `json:"fireWhenStopped"`
	ManualFireOnly   bool           `json:"manualFireOnly,omitempty"` // locked to HoldFire; fires only on explicit orders
	Cost             float64        `json:"cost"`
	BuildSec         float64        `json:"buildSec"`
	HP               float64        `json:"hp"`
	Mass             float64        `json:"mass"`
	Radius           float64        `json:"radius"`
	Speed            float64        `json:"speed"`
	ReverseSpeed     float64        `json:"reverseSpeed,omitempty"` // max reverse speed (u/s); defaults to 0.45 * Speed
	Accel            float64        `json:"accel"`                  // longitudinal drive acceleration (u/s^2)
	Brake            float64        `json:"brake"`                  // longitudinal braking deceleration (u/s^2)
	TurnRate         float64        `json:"turnRate"`               // max hull pivot rate (rad/s)
	Sight            float64        `json:"sight"`
	Weapon           string         `json:"weapon"`
	UnlockSec        float64        `json:"unlockSec"`
	MaxPerPlayer     int            `json:"maxPerPlayer"`
	WadeDepth        float64        `json:"wadeDepth"`              // max water depth (world units) before engine floods
	ContactCoeff     float64        `json:"contactCoeff,omitempty"` // optional multiplier on locomotion base groundContact (default 1.0; e.g. 1.25 wide assault tracks)
	BumpHandling     float64        `json:"bumpHandling,omitempty"` // optional [0, 1] bump-handling override (0 = locomotion default)
	ModelKey         string         `json:"modelKey,omitempty"`
	Suspension       SuspensionDef  `json:"suspension"`

	// Resolved effective terrain mobility ratings populated during validateUnits (safe defaults if zero).
	GroundContact float64 `json:"-"`
}

// EffectiveLocomotion returns u.Locomotion if set, otherwise infers from Static/Robot flags.
func (u UnitDef) EffectiveLocomotion() LocomotionType {
	if u.Locomotion != "" {
		return u.Locomotion
	}
	if u.Static {
		return LocomotionStatic
	}
	if u.Robot {
		return LocomotionFoot
	}
	return LocomotionTracks
}

// IsFoot reports whether u uses foot locomotion.
func (u UnitDef) IsFoot() bool {
	return u.EffectiveLocomotion() == LocomotionFoot
}

// IsWheeled reports whether u uses wheeled locomotion.
func (u UnitDef) IsWheeled() bool {
	return u.EffectiveLocomotion() == LocomotionWheels
}

// IsTracked reports whether u uses tracked locomotion.
func (u UnitDef) IsTracked() bool {
	return u.EffectiveLocomotion() == LocomotionTracks
}

// EffectiveModelKey returns ModelKey if explicitly specified in units.json, otherwise fallbackTypeKey.
func (u UnitDef) EffectiveModelKey(fallbackTypeKey string) string {
	if u.ModelKey != "" {
		return u.ModelKey
	}
	return fallbackTypeKey
}

// EffectiveReverseSpeed returns ReverseSpeed if configured, full Speed for foot units,
// otherwise 45% of forward Speed for vehicles.
func (u UnitDef) EffectiveReverseSpeed() float64 {
	if u.ReverseSpeed > 0 {
		return u.ReverseSpeed
	}
	if u.IsFoot() || u.Robot {
		return u.Speed
	}
	return u.Speed * 0.45
}

// EffectiveContactCoeff returns ContactCoeff if configured (> 0), otherwise 1.0.
func (u UnitDef) EffectiveContactCoeff() float64 {
	if u.ContactCoeff > 0 {
		return u.ContactCoeff
	}
	return 1.0
}

// EffectiveGroundContact returns the unit's [0, 1] ground-contact rating, combining locomotion
// baseline from p with any per-unit ContactCoeff override.
func (u UnitDef) EffectiveGroundContact(p PhysicsConfig) float64 {
	if u.ContactCoeff > 0 || p.Locomotion.Foot.GroundContact > 0 || p.Locomotion.Wheels.GroundContact > 0 || p.Locomotion.Tracks.GroundContact > 0 {
		return clamp01(p.DefaultGroundContactFor(u.EffectiveLocomotion()) * u.EffectiveContactCoeff())
	}
	if u.GroundContact > 0 {
		return clamp01(u.GroundContact)
	}
	return clamp01(p.DefaultGroundContactFor(u.EffectiveLocomotion()) * u.EffectiveContactCoeff())
}

// EffectiveBumpHandling returns the unit's [0, 1] bump-handling rating, falling back to
// locomotion baseline from p when unset.
func (u UnitDef) EffectiveBumpHandling(p PhysicsConfig) float64 {
	if u.BumpHandling > 0 {
		return clamp01(u.BumpHandling)
	}
	return clamp01(p.DefaultBumpHandlingFor(u.EffectiveLocomotion()))
}

// EffectiveSurfaceSpeed returns the terrain speed multiplier for unit u on surface s.
func (u UnitDef) EffectiveSurfaceSpeed(s SurfaceDef, p PhysicsConfig) float64 {
	return s.EffectiveSpeedFor(u.EffectiveLocomotion(), u.EffectiveGroundContact(p), u.EffectiveBumpHandling(p))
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
	if gd.Units.SizeClasses == nil {
		gd.Units.SizeClasses = make(map[SizeClass]float64)
	}
	// Default SizeXS gracefully when omitted in frozen baseline fixtures.
	if gd.Units.SizeClasses[SizeXS] <= 0 {
		gd.Units.SizeClasses[SizeXS] = 0.85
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
		u.Locomotion = u.EffectiveLocomotion()
		switch u.Locomotion {
		case LocomotionFoot, LocomotionWheels, LocomotionTracks:
			if u.Static {
				return fmt.Errorf("unit %q: static unit must have locomotion %q, got %q", uKey, LocomotionStatic, u.Locomotion)
			}
		case LocomotionStatic:
			if !u.Static {
				return fmt.Errorf("unit %q: non-static unit cannot have locomotion %q", uKey, LocomotionStatic)
			}
		default:
			return fmt.Errorf("unit %q: unknown locomotion %q", uKey, u.Locomotion)
		}
		if u.Locomotion == LocomotionFoot {
			u.Robot = true
		}
		if !u.Static && u.WadeDepth <= 0 {
			u.WadeDepth = gd.Physics.DefaultWadeDepthFor(u.Locomotion)
		}
		if u.ContactCoeff < 0 {
			return fmt.Errorf("unit %q: contactCoeff must be non-negative, got %.3f", uKey, u.ContactCoeff)
		}
		if u.BumpHandling < 0 || u.BumpHandling > 1.0 {
			return fmt.Errorf("unit %q: bumpHandling must be in [0, 1], got %.3f", uKey, u.BumpHandling)
		}
		if !u.Static {
			u.GroundContact = clamp01(gd.Physics.DefaultGroundContactFor(u.Locomotion) * u.EffectiveContactCoeff())
			if u.BumpHandling <= 0 {
				u.BumpHandling = gd.Physics.DefaultBumpHandlingFor(u.Locomotion)
			}
		}
		if u.Weapon != "" {
			if _, ok := gd.Weapons.Weapons[u.Weapon]; !ok {
				return fmt.Errorf("unit %q: unknown weapon %q", uKey, u.Weapon)
			}
		}
		for _, pKey := range u.Produces {
			if _, ok := gd.Units.Units[pKey]; !ok {
				return fmt.Errorf("unit %q: produces unknown unit %q", uKey, pKey)
			}
		}
		gd.Units.Units[uKey] = u
	}
	return nil
}
