package data

import "fmt"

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

func (gd *GameData) validateAI() error {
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
