package client

import (
	"math"
	"strings"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
)

func TestTerrainWadeThresholdsFromEmbeddedData(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	uni, heavy := terrainWadeThresholds(gd)
	if math.Abs(uni-0.484) > 0.02 {
		t.Errorf("expected universal wheeled wade limit ~0.484m, got %.3fm", uni)
	}
	if heavy <= uni+0.4 || heavy > 1.6 {
		t.Errorf("expected heavy armor wade limit well above universal (%.3fm), got %.3fm", uni, heavy)
	}
}

func TestFormatCornerTerrainReadoutLine(t *testing.T) {
	waterSurf := data.SurfaceDef{Name: "deep_water"}
	groundSurf := data.SurfaceDef{Name: "ground", Speed: data.SurfaceSpeed{Foot: 0.88, Wheels: 0.72, Tracks: 0.76}}
	roadSurf := data.SurfaceDef{Name: "road", Speed: data.SurfaceSpeed{Foot: 0.95, Wheels: 0.95, Tracks: 0.95}}
	const wl = 7.0
	const uni, heavy = 0.484, 1.276

	tests := []struct {
		name           string
		surf           data.SurfaceDef
		zVal           float64
		slope          terrain.SlopeClass
		bridgeLabel    string
		onIntactBridge bool
		wantParts      []string
		wantSlope      terrain.SlopeClass
	}{
		{
			name:      "shallow_waterline_2cm_is_wadeable",
			surf:      waterSurf,
			zVal:      wl - 0.02,
			slope:     terrain.SlopeGentle,
			wantParts: []string{"Fordable Water (0.0m)", "Elev 0.0m", "Gentle", "Wadeable"},
			wantSlope: terrain.SlopeGentle,
		},
		{
			name:      "water_surface_cell_at_waterlevel_is_wadeable",
			surf:      waterSurf,
			zVal:      wl,
			slope:     terrain.SlopeGentle,
			wantParts: []string{"Fordable Water (0.0m)", "Elev 0.0m", "Wadeable"},
			wantSlope: terrain.SlopeGentle,
		},
		{
			name:      "intermediate_water_heavy_wade",
			surf:      waterSurf,
			zVal:      wl - 0.90,
			slope:     terrain.SlopeGentle,
			wantParts: []string{"Shallow Water (0.9m)", "Elev -0.9m", "Heavy Wade"},
			wantSlope: terrain.SlopeGentle,
		},
		{
			name:      "underwater_cliff_stays_impassable",
			surf:      waterSurf,
			zVal:      wl - 0.35,
			slope:     terrain.SlopeCliff,
			wantParts: []string{"Fordable Water (0.3m)", "Cliff", "Impassable"},
			wantSlope: terrain.SlopeCliff,
		},
		{
			name:      "deep_river_impassable",
			surf:      waterSurf,
			zVal:      wl - 3.60,
			slope:     terrain.SlopeGentle,
			wantParts: []string{"Deep Water (3.6m)", "Elev -3.6m", "Impassable"},
			wantSlope: terrain.SlopeGentle,
		},
		{
			name:           "intact_bridge_over_water_overrides_slope_and_speed",
			surf:           waterSurf,
			zVal:           wl + 2.40,
			slope:          terrain.SlopeCliff,
			bridgeLabel:    "Bridge #2",
			onIntactBridge: true,
			wantParts:      []string{"Bridge #2", "Elev +2.4m", "Gentle", "95% spd"},
			wantSlope:      terrain.SlopeGentle,
		},
		{
			name:           "intact_bridge_with_road_surface",
			surf:           roadSurf,
			zVal:           wl + 1.80,
			slope:          terrain.SlopeGentle,
			bridgeLabel:    "Bridge #1",
			onIntactBridge: true,
			wantParts:      []string{"Bridge #1", "Elev +1.8m", "95% spd"},
			wantSlope:      terrain.SlopeGentle,
		},
		{
			name:      "flat_floodplain_meadow",
			surf:      groundSurf,
			zVal:      wl + 0.50,
			slope:     terrain.SlopeGentle,
			wantParts: []string{"Ground", "Elev +0.5m", "Gentle", "76% spd"},
			wantSlope: terrain.SlopeGentle,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, gotSlope := formatCornerTerrainReadoutLine(
				tc.surf, tc.zVal, wl, tc.slope, tc.bridgeLabel, tc.onIntactBridge, uni, heavy,
			)
			if gotSlope != tc.wantSlope {
				t.Errorf("slope = %v, want %v (line=%q)", gotSlope, tc.wantSlope, got)
			}
			for _, part := range tc.wantParts {
				if !strings.Contains(got, part) {
					t.Errorf("line %q missing expected substring %q", got, part)
				}
			}
		})
	}
}
