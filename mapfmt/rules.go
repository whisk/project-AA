package mapfmt

import (
	"fmt"

	"github.com/whisk/project-aa/vec"
)

// WinMode identifies a per-map win condition mode in map.json / sketch rules.
type WinMode string

const (
	WinHQDestroy    WinMode = "hq_destroy"    // destroy opponent HQ(s) (default when HQs exist)
	WinDomination   WinMode = "domination"    // hold all non-enemy-home sectors for HoldSec
	WinSectorHold   WinMode = "sector_hold"   // hold >= TargetSectors for HoldSec
	WinSurvive      WinMode = "survive"       // DefenderPlayer wins after HoldSec if still alive
	WinEliminateAll WinMode = "eliminate_all" // destroy all opponent mobile units and HQs
)

// WinConditionSpec configures one map win condition. When multiple are specified,
// they are evaluated in slice order and the first condition satisfied ends the match.
type WinConditionSpec struct {
	Mode           WinMode `json:"mode"`
	TargetSectors  int     `json:"targetSectors,omitempty"`  // required sector count for sector_hold (optional override for domination)
	HoldSec        float64 `json:"holdSec,omitempty"`        // continuous hold / survival seconds
	DefenderPlayer int     `json:"defenderPlayer,omitempty"` // 0 or 1 for survive mode
}

// StartUnitSpec configures one starter or neutral vehicle spawned at match start.
// If UsePos is true (or Pos is non-zero), Pos/Angle are used in world coordinates;
// otherwise Along/Side are relative to the player's HQ facing toward map center.
type StartUnitSpec struct {
	Player int      `json:"player"` // 0 = Blue, 1 = Red, -1 = neutral/abandoned
	Type   string   `json:"type"`   // unit type key from units.json
	Pos    vec.Vec2 `json:"pos,omitempty"`
	UsePos bool     `json:"usePos,omitempty"`
	Along  float64  `json:"along,omitempty"`
	Side   float64  `json:"side,omitempty"`
	Angle  float64  `json:"angle,omitempty"`
}

// MapRules allows Map Design agents to configure asymmetric/scenario spawns,
// custom win conditions, economy overrides, and unit unlock/roster rules purely
// inside map.json (or a sketch rules JSON block) without editing Go engine code.
type MapRules struct {
	NoDefaultSquad bool               `json:"noDefaultSquad,omitempty"`
	StartUnits     []StartUnitSpec    `json:"startUnits,omitempty"`
	WinConditions  []WinConditionSpec `json:"winConditions,omitempty"`

	StartStored      *float64           `json:"startStored,omitempty"`
	StorageCap       *float64           `json:"storageCap,omitempty"`
	HomeSectorIncome *float64           `json:"homeSectorIncome,omitempty"`
	SectorIncome     *float64           `json:"sectorIncome,omitempty"`
	AllowedUnits     []string           `json:"allowedUnits,omitempty"`
	DisabledUnits    []string           `json:"disabledUnits,omitempty"`
	EnableEscalation *bool              `json:"enableEscalation,omitempty"`
	UnlockOverrides  map[string]float64 `json:"unlockOverrides,omitempty"`
}

// Validate checks basic structural sanity of per-map rules.
func (r *MapRules) Validate() error {
	if r == nil {
		return nil
	}
	for i, wc := range r.WinConditions {
		switch wc.Mode {
		case WinHQDestroy, WinEliminateAll:
		case WinDomination:
			if wc.HoldSec < 0 {
				return fmt.Errorf("rules.winConditions[%d]: negative holdSec", i)
			}
		case WinSectorHold:
			if wc.TargetSectors <= 0 || wc.HoldSec < 0 {
				return fmt.Errorf("rules.winConditions[%d]: sector_hold requires targetSectors > 0", i)
			}
		case WinSurvive:
			if wc.HoldSec <= 0 || (wc.DefenderPlayer != 0 && wc.DefenderPlayer != 1) {
				return fmt.Errorf("rules.winConditions[%d]: survive requires holdSec > 0 and defenderPlayer in {0,1}", i)
			}
		default:
			return fmt.Errorf("rules.winConditions[%d]: unknown mode %q", i, wc.Mode)
		}
	}
	for i, su := range r.StartUnits {
		if su.Type == "" {
			return fmt.Errorf("rules.startUnits[%d]: empty unit type", i)
		}
		if su.Player < -1 || su.Player > 1 {
			return fmt.Errorf("rules.startUnits[%d]: invalid player %d", i, su.Player)
		}
	}
	return nil
}
