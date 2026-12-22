package data

import "fmt"

// EconomyConfig holds flow economy and sector rules.
type EconomyConfig struct {
	StartStored              float64 `json:"startStored"`
	StorageCap               float64 `json:"storageCap"`
	HomeSectorIncome         float64 `json:"homeSectorIncome"`
	HQBaseEnergy             float64 `json:"hqBaseEnergy,omitempty"`            // baseline energy/s from HQ on Power-Station maps (defaults to HomeSectorIncome)
	SectorIncome             float64 `json:"sectorIncome"`                      // fallback per-sector income on legacy maps with no Power Stations
	MaxDefencesPerSector     int     `json:"maxDefencesPerSector"`
	FlagCaptureRadius        float64 `json:"flagCaptureRadius"`
	FlagCaptureSeconds       float64 `json:"flagCaptureSeconds"`
	FlagNoBuildRadius        float64 `json:"flagNoBuildRadius"`
	BuildStartHPFraction     float64 `json:"buildStartHPFraction"`
	RepairHPPerSec           float64 `json:"repairHPPerSec"`
	FacilityRebuildHPPerSec  float64 `json:"facilityRebuildHPPerSec,omitempty"` // HP/s repaired by an Engineer on structures/collapsed facility modules
	RepairCostFraction       float64 `json:"repairCostFraction"`
	FacilityRebuildCost      float64 `json:"facilityRebuildCost,omitempty"` // flow cost to rebuild a facility module from 0 -> 100% HP
	BridgeSegmentRebuildCost float64 `json:"bridgeSegmentRebuildCost"`
	BridgeSegmentRebuildSec  float64 `json:"bridgeSegmentRebuildSec"`
	DominationSeconds        float64 `json:"dominationSeconds"`
	FactoryMaxQueue          int     `json:"factoryMaxQueue"`
	EnableEscalation         bool    `json:"enableEscalation,omitempty"`
}

// EffectiveHQBaseEnergy returns baseline HQ energy/s for Power-Station economy maps.
func (c EconomyConfig) EffectiveHQBaseEnergy() float64 {
	if c.HQBaseEnergy > 0 {
		return c.HQBaseEnergy
	}
	if c.HomeSectorIncome > 0 {
		return c.HomeSectorIncome
	}
	return 8.0
}

// EffectiveFacilityRebuildHPPerSec returns the Engineer repair/rebuild rate on structures (HP/s).
func (c EconomyConfig) EffectiveFacilityRebuildHPPerSec() float64 {
	if c.FacilityRebuildHPPerSec > 0 {
		return c.FacilityRebuildHPPerSec
	}
	if c.RepairHPPerSec > 0 {
		return c.RepairHPPerSec * 2.0
	}
	return 55.0
}

// EffectiveFacilityRebuildCost returns the total flow cost to rebuild a collapsed facility module from 0->100% HP.
func (c EconomyConfig) EffectiveFacilityRebuildCost() float64 {
	if c.FacilityRebuildCost > 0 {
		return c.FacilityRebuildCost
	}
	return 160.0
}

func (gd *GameData) validateEconomy() error {
	if gd.Economy.StorageCap < gd.Economy.StartStored || gd.Economy.StorageCap <= 0 {
		return fmt.Errorf("economy: invalid storageCap/startStored")
	}
	if gd.Economy.BuildStartHPFraction <= 0 || gd.Economy.BuildStartHPFraction > 1 {
		return fmt.Errorf("economy: buildStartHPFraction must be in (0,1]")
	}
	return nil
}
