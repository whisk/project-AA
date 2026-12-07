package data

import "fmt"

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
	EnableEscalation         bool    `json:"enableEscalation,omitempty"`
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
