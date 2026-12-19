package data

import "fmt"

// LocomotionPhysicsDef holds terrain slope, default wading limits, and baseline
// off-road mobility characteristics for one locomotion type.
type LocomotionPhysicsDef struct {
	MaxSlope      float64 `json:"maxSlope"`
	WadeDepth     float64 `json:"wadeDepth"`
	GroundContact float64 `json:"groundContact,omitempty"` // [0, 1] baseline ground-contact / flotation rating
	BumpHandling  float64 `json:"bumpHandling,omitempty"`  // [0, 1] baseline ability to absorb bumpy terrain
}

// LocomotionPhysicsMap holds per-locomotion slope and default wade depth profiles.
type LocomotionPhysicsMap struct {
	Foot   LocomotionPhysicsDef `json:"foot"`
	Wheels LocomotionPhysicsDef `json:"wheels"`
	Tracks LocomotionPhysicsDef `json:"tracks"`
}

// PhysicsConfig holds simulation and terrain-slope parameters.
type PhysicsConfig struct {
	TickRate             int                  `json:"tickRate"`
	Substeps             int                  `json:"substeps"`
	Gravity              float64              `json:"gravity"`
	GentleMaxSlope       float64              `json:"gentleMaxSlope"`
	MaxSlope             float64              `json:"maxSlope"`
	Locomotion           LocomotionPhysicsMap `json:"locomotion"`
	StepHeight           float64              `json:"stepHeight"`
	HeightLevelUnits     float64              `json:"heightLevelUnits"`
	WaterLevel           float64              `json:"waterLevel"`
	WaterSinkSeconds     float64              `json:"waterSinkSeconds"`
	WreckMassFactor      float64              `json:"wreckMassFactor"`
	WreckLifetimeSeconds float64              `json:"wreckLifetimeSeconds"`
	OverrunMassRatio     float64              `json:"overrunMassRatio"`
	CameraPitchDeg       float64              `json:"cameraPitchDeg"`
	ContourInterval      float64              `json:"contourInterval"`
	HeightBandInterval   float64              `json:"heightBandInterval"`
	SunDir               [3]float64           `json:"sunDir"`
}

// MaxSlopeFor returns the maximum traversable terrain slope for locomotion type loc.
func (p PhysicsConfig) MaxSlopeFor(loc LocomotionType) float64 {
	switch loc {
	case LocomotionFoot:
		if p.Locomotion.Foot.MaxSlope > 0 {
			return p.Locomotion.Foot.MaxSlope
		}
		return 0.88
	case LocomotionWheels:
		if p.Locomotion.Wheels.MaxSlope > 0 {
			return p.Locomotion.Wheels.MaxSlope
		}
		return 0.55
	case LocomotionTracks:
		if p.Locomotion.Tracks.MaxSlope > 0 {
			return p.Locomotion.Tracks.MaxSlope
		}
		if p.MaxSlope > 0 {
			return p.MaxSlope
		}
		return 0.70
	default:
		if p.MaxSlope > 0 {
			return p.MaxSlope
		}
		return 0.70
	}
}

// DefaultWadeDepthFor returns the default wading depth limit for locomotion type loc.
func (p PhysicsConfig) DefaultWadeDepthFor(loc LocomotionType) float64 {
	switch loc {
	case LocomotionFoot:
		if p.Locomotion.Foot.WadeDepth > 0 {
			return p.Locomotion.Foot.WadeDepth
		}
		return 0.85
	case LocomotionWheels:
		if p.Locomotion.Wheels.WadeDepth > 0 {
			return p.Locomotion.Wheels.WadeDepth
		}
		return 0.55
	case LocomotionTracks:
		if p.Locomotion.Tracks.WadeDepth > 0 {
			return p.Locomotion.Tracks.WadeDepth
		}
		return 1.15
	default:
		return 1.15
	}
}

// DefaultGroundContactFor returns the baseline ground-contact rating [0, 1] for locomotion type loc.
func (p PhysicsConfig) DefaultGroundContactFor(loc LocomotionType) float64 {
	switch loc {
	case LocomotionFoot:
		if p.Locomotion.Foot.GroundContact > 0 {
			return p.Locomotion.Foot.GroundContact
		}
		return 0.92
	case LocomotionWheels:
		if p.Locomotion.Wheels.GroundContact > 0 {
			return p.Locomotion.Wheels.GroundContact
		}
		return 0.08
	case LocomotionTracks:
		if p.Locomotion.Tracks.GroundContact > 0 {
			return p.Locomotion.Tracks.GroundContact
		}
		return 0.56
	default:
		return 0.56
	}
}

// DefaultBumpHandlingFor returns the baseline bump-handling rating [0, 1] for locomotion type loc.
func (p PhysicsConfig) DefaultBumpHandlingFor(loc LocomotionType) float64 {
	switch loc {
	case LocomotionFoot:
		if p.Locomotion.Foot.BumpHandling > 0 {
			return p.Locomotion.Foot.BumpHandling
		}
		return 0.85
	case LocomotionWheels:
		if p.Locomotion.Wheels.BumpHandling > 0 {
			return p.Locomotion.Wheels.BumpHandling
		}
		return 0.25
	case LocomotionTracks:
		if p.Locomotion.Tracks.BumpHandling > 0 {
			return p.Locomotion.Tracks.BumpHandling
		}
		return 0.60
	default:
		return 0.60
	}
}

// EffectiveRobotMaxSlope returns the maximum walkable terrain slope for bipedal foot units.
func (p PhysicsConfig) EffectiveRobotMaxSlope() float64 {
	return p.MaxSlopeFor(LocomotionFoot)
}

// MaxWadeDepth returns the deepest wading limit across all mobile units and locomotion defaults.
// Water deeper than this threshold is impassable to all ground units ("deep_water").
func (gd *GameData) MaxWadeDepth() float64 {
	if gd == nil {
		return 1.45
	}
	best := 0.0
	for _, loc := range AllMobileLocomotions {
		if d := gd.Physics.DefaultWadeDepthFor(loc); d > best {
			best = d
		}
	}
	for _, u := range gd.Units.Units {
		if !u.Static && u.WadeDepth > best {
			best = u.WadeDepth
		}
	}
	if best <= 0 {
		return 1.45
	}
	return best
}

// ShallowWaterSpeedScale returns the shallow-water wading multiplier lerp(1.0, 0.50, depth/wadeDepth)
// applied on top of the underlying riverbed terrain's speed (or 0 when depth > wadeDepth).
func ShallowWaterSpeedScale(waterDepth, wadeDepth float64) float64 {
	if waterDepth <= 0 {
		return 1.0
	}
	if wadeDepth <= 0 || waterDepth > wadeDepth {
		return 0.0
	}
	t := waterDepth / wadeDepth
	return 1.0 - 0.50*t
}

func (gd *GameData) validatePhysics() error {
	if gd.Physics.TickRate <= 0 || gd.Physics.Substeps <= 0 {
		return fmt.Errorf("physics: tickRate and substeps must be positive")
	}
	if gd.Physics.GentleMaxSlope <= 0 || gd.Physics.MaxSlope <= gd.Physics.GentleMaxSlope {
		return fmt.Errorf("physics: require 0 < gentleMaxSlope < maxSlope")
	}
	if gd.Physics.HeightLevelUnits <= 0 {
		return fmt.Errorf("physics: heightLevelUnits must be positive")
	}
	// Populate default locomotion physics profiles when omitted (e.g. legacy fixtures).
	if gd.Physics.Locomotion.Foot.MaxSlope <= 0 {
		gd.Physics.Locomotion.Foot.MaxSlope = 0.88
	}
	if gd.Physics.Locomotion.Foot.WadeDepth <= 0 {
		gd.Physics.Locomotion.Foot.WadeDepth = 0.85
	}
	if gd.Physics.Locomotion.Tracks.MaxSlope <= 0 {
		gd.Physics.Locomotion.Tracks.MaxSlope = 0.70
	}
	if gd.Physics.Locomotion.Tracks.WadeDepth <= 0 {
		gd.Physics.Locomotion.Tracks.WadeDepth = 1.15
	}
	if gd.Physics.Locomotion.Wheels.MaxSlope <= 0 {
		gd.Physics.Locomotion.Wheels.MaxSlope = 0.55
	}
	if gd.Physics.Locomotion.Wheels.WadeDepth <= 0 {
		gd.Physics.Locomotion.Wheels.WadeDepth = 0.55
	}
	if gd.Physics.Locomotion.Foot.GroundContact <= 0 {
		gd.Physics.Locomotion.Foot.GroundContact = 0.92
	}
	if gd.Physics.Locomotion.Foot.BumpHandling <= 0 {
		gd.Physics.Locomotion.Foot.BumpHandling = 0.85
	}
	if gd.Physics.Locomotion.Tracks.GroundContact <= 0 {
		gd.Physics.Locomotion.Tracks.GroundContact = 0.56
	}
	if gd.Physics.Locomotion.Tracks.BumpHandling <= 0 {
		gd.Physics.Locomotion.Tracks.BumpHandling = 0.60
	}
	if gd.Physics.Locomotion.Wheels.GroundContact <= 0 {
		gd.Physics.Locomotion.Wheels.GroundContact = 0.08
	}
	if gd.Physics.Locomotion.Wheels.BumpHandling <= 0 {
		gd.Physics.Locomotion.Wheels.BumpHandling = 0.25
	}
	for _, entry := range []struct {
		name string
		def  LocomotionPhysicsDef
	}{
		{"foot", gd.Physics.Locomotion.Foot},
		{"tracks", gd.Physics.Locomotion.Tracks},
		{"wheels", gd.Physics.Locomotion.Wheels},
	} {
		if entry.def.GroundContact > 1.0 || entry.def.BumpHandling > 1.0 {
			return fmt.Errorf("physics: locomotion %q groundContact/bumpHandling must be <= 1.0", entry.name)
		}
	}
	return nil
}
