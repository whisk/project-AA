package data

import "fmt"

// PhysicsConfig holds simulation and terrain-slope parameters.
type PhysicsConfig struct {
	TickRate             int        `json:"tickRate"`
	Substeps             int        `json:"substeps"`
	Gravity              float64    `json:"gravity"`
	GentleMaxSlope       float64    `json:"gentleMaxSlope"`
	MaxSlope             float64    `json:"maxSlope"`
	RobotMaxSlopeMult    float64    `json:"robotMaxSlopeMult,omitempty"` // steeper walkable slope multiplier for bipedal robots (default 1.35)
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

// EffectiveRobotMaxSlope returns the maximum walkable terrain slope for bipedal foot robots.
func (p PhysicsConfig) EffectiveRobotMaxSlope() float64 {
	mult := p.RobotMaxSlopeMult
	if mult < 1.0 {
		mult = 1.35
	}
	return p.MaxSlope * mult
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
	return nil
}
