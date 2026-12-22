package mapfmt

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"

	"github.com/whisk/project-aa/vec"
)

const (
	// SurfaceCellSize is the world-unit resolution of surfaces.png and the sector grid.
	SurfaceCellSize = 2
	// DefaultMaxHeight is the maximum height encodable in 16-bit height.png.
	DefaultMaxHeight = 64.0
)

// ObstacleSpec describes a map obstacle placed in map.json.
type ObstacleSpec struct {
	ID       int        `json:"id"`
	Type     string     `json:"type"`
	Variant  int        `json:"variant,omitempty"` // explicit model variant (e.g. 0..4 building/ruin/foundation archetype, 0..5 rock, 0..3 bush)
	Pos      vec.Vec2   `json:"pos"`
	Rotation float64    `json:"rotation"`
	Scale    float64    `json:"scale"`
	Height   float64    `json:"height"`
	Polygon  []vec.Vec2 `json:"polygon"` // world-space CCW convex hull vertices
}

// TreeSpec describes an individual tree (populated in Phase 2).
type TreeSpec struct {
	ID           int      `json:"id"`
	Pos          vec.Vec2 `json:"pos"`
	TrunkRadius  float64  `json:"trunkRadius"`
	CanopyHeight float64  `json:"canopyHeight"`
	Species      string   `json:"species,omitempty"` // "" = auto, or "pine" | "oak" | "cypress" | "willow" | "birch" | "snag"
}

// BridgeSegmentSpec describes one destructible segment of a bridge.
type BridgeSegmentSpec struct {
	ID        int      `json:"id"`
	Pos       vec.Vec2 `json:"pos"`
	Angle     float64  `json:"angle"`
	Length    float64  `json:"length,omitempty"`    // span length along bridge axis (defaults to 9.0)
	Width     float64  `json:"width"`               // clear drivable deck width
	DeckZ0    float64  `json:"deckZ0,omitempty"`    // deck elevation at segment start (-Length/2)
	DeckZ1    float64  `json:"deckZ1,omitempty"`    // deck elevation at segment end (+Length/2)
	HP        float64  `json:"hp,omitempty"`        // optional segment HP override
	Destroyed bool     `json:"destroyed,omitempty"` // true for pre-collapsed ancient ruined bridge spans
}

// BridgeSpec describes a 3D segmented bridge spanning water, lava, or a ravine.
type BridgeSpec struct {
	ID         int                 `json:"id"`
	Style      string              `json:"style,omitempty"` // "highway" (20u concrete viaduct) | "country" (16u steel-truss)
	Narrow     bool                `json:"narrow,omitempty"`
	Width      float64             `json:"width"`
	StartPos   vec.Vec2            `json:"startPos,omitempty"`
	EndPos     vec.Vec2            `json:"endPos,omitempty"`
	DeckZStart float64             `json:"deckZStart,omitempty"`
	DeckZEnd   float64             `json:"deckZEnd,omitempty"`
	CrownZ     float64             `json:"crownZ,omitempty"`
	Segments   []BridgeSegmentSpec `json:"segments"`
}

// SectorSpec describes one territory sector.
type SectorSpec struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	HomePlayer  int      `json:"homePlayer"` // -1 for capturable sector, 0/1 for flagless home sector
	HasFlag     bool     `json:"hasFlag"`
	FlagPos     vec.Vec2 `json:"flagPos"`
	CenterPos   vec.Vec2 `json:"centerPos"`
	HasFactory  bool     `json:"hasFactory"`
	FactoryKind string   `json:"factoryKind,omitempty"` // "" / "vehicle" = vehicle factory, "robot" = robot factory
	FactoryPos  vec.Vec2 `json:"factoryPos,omitempty"`
	Income      float64  `json:"income"`
	SketchCell  [2]int   `json:"sketchCell"`
}

// HQSpec describes a player HQ placement.
type HQSpec struct {
	Player     int      `json:"player"`
	SectorID   int      `json:"sectorId"`
	Pos        vec.Vec2 `json:"pos"`
	SketchCell [2]int   `json:"sketchCell"`
}

// Facility kind identifiers for multi-building sector complexes.
const (
	FacilityVehicleFactory = "vehicle_factory"
	FacilityRobotFactory   = "robot_factory"
	FacilityPowerStation   = "power_station"
	FacilityRadar          = "radar"
	FacilityRepair         = "repair_facility"
)

// FacilityModuleSpec describes one destructible/repairable sub-building belonging to a sector facility complex.
type FacilityModuleSpec struct {
	TypeKey       string   `json:"typeKey"`                 // unit/structure key in units.json (e.g. "factory", "power_generator", "radar_array", "repair_bay")
	Pos           vec.Vec2 `json:"pos"`                     // world center
	Angle         float64  `json:"angle,omitempty"`         // orientation in radians
	CanSpawnUnits bool     `json:"canSpawnUnits,omitempty"` // true for factory bays from which units can roll out
	Weight        float64  `json:"weight,omitempty"`        // relative output contribution (defaults to 1.0)
}

// FacilitySpec describes a capturable sector facility (1-building Factory, local Power Supply,
// Radar Station, Repair Facility, or multi-building Standalone Power Plant).
// PowerOutput, when > 0, explicitly defines this facility's full energy/s output directly in the
// map file (scaled proportionally by surviving modules if multi-building).
type FacilitySpec struct {
	ID          int                  `json:"id"`
	Kind        string               `json:"kind"` // FacilityVehicleFactory, FacilityRobotFactory, FacilityPowerStation, FacilityRadar, FacilityRepair
	SectorID    int                  `json:"sectorId"`
	PowerOutput float64              `json:"powerOutput,omitempty"` // explicit map-defined energy/s for Power Stations/Supplies
	Standalone  bool                 `json:"standalone,omitempty"`  // true for dedicated standalone Power Plants or standalone Radar Stations
	Modules     []FacilityModuleSpec `json:"modules"`
}

// FactorySpec describes a legacy single-building capturable sector factory placement.
type FactorySpec struct {
	ID         int      `json:"id"`
	Kind       string   `json:"kind,omitempty"` // "" / "vehicle" = vehicle factory, "robot" = robot factory
	SectorID   int      `json:"sectorId"`
	Pos        vec.Vec2 `json:"pos"`
	SketchCell [2]int   `json:"sketchCell"`
}

// VehicleSpec describes an abandoned neutral vehicle (Phase 2).
type VehicleSpec struct {
	Type       string   `json:"type"`
	Pos        vec.Vec2 `json:"pos"`
	Angle      float64  `json:"angle"`
	SketchCell [2]int   `json:"sketchCell"`
}

// RLERun is one run-length encoded entry [count, value].
type RLERun [2]int

// MapMeta is serialized as map.json inside a map package.
type MapMeta struct {
	Name              string              `json:"name"`
	Width             int                 `json:"width"`
	Height            int                 `json:"height"`
	MaxHeight         float64             `json:"maxHeight"`
	WaterLevel        float64             `json:"waterLevel"`
	Biome             string              `json:"biome"`
	Seed              int64               `json:"seed"`
	GeneratorVersion  string              `json:"generatorVersion"`
	Source            string              `json:"source,omitempty"`
	License           string              `json:"license,omitempty"`
	Parameters        map[string]any      `json:"parameters,omitempty"`
	Obstacles         []ObstacleSpec      `json:"obstacles"`
	Trees             []TreeSpec          `json:"trees,omitempty"`
	Bridges           []BridgeSpec        `json:"bridges,omitempty"`
	Sectors           []SectorSpec        `json:"sectors"`
	SectorGridRLE     []RLERun            `json:"sectorGridRle"`
	HQs               []HQSpec            `json:"hqs"`
	Factories         []FactorySpec       `json:"factories"`
	Facilities        []FacilitySpec      `json:"facilities,omitempty"`
	AbandonedVehicles []VehicleSpec       `json:"abandonedVehicles,omitempty"`
	BattleWrecks      []VehicleSpec       `json:"battleWrecks,omitempty"`
	Spots             map[string]vec.Vec2 `json:"spots,omitempty"`
	Rules             *MapRules           `json:"rules,omitempty"`
}

// MapPackage is the in-memory representation of a complete map package
// (height.png + surfaces.png + map.json).
type MapPackage struct {
	Meta       MapMeta
	Heights    []float32 // Width * Height samples (1 per world unit), row-major y*Width+x
	Surfaces   []uint8   // (Width/2) * (Height/2) surface IDs, row-major cy*SurfW+cx
	SectorGrid []int16   // (Width/2) * (Height/2) sector IDs, row-major cy*SurfW+cx
}

// SurfaceCols returns the width of the 2-unit surface/sector grid.
func (p *MapPackage) SurfaceCols() int { return p.Meta.Width / SurfaceCellSize }

// SurfaceRows returns the height of the 2-unit surface/sector grid.
func (p *MapPackage) SurfaceRows() int { return p.Meta.Height / SurfaceCellSize }

// ResolvedFacilities returns Meta.Facilities if populated, otherwise synthesizes single-module
// FacilitySpecs from legacy Meta.Factories so older sketches and Phase 1 maps work seamlessly.
func (m *MapMeta) ResolvedFacilities() []FacilitySpec {
	if m == nil {
		return nil
	}
	if len(m.Facilities) > 0 {
		return m.Facilities
	}
	if len(m.Factories) == 0 {
		return nil
	}
	out := make([]FacilitySpec, 0, len(m.Factories))
	for i, f := range m.Factories {
		kind := FacilityVehicleFactory
		typeKey := "factory"
		if f.Kind == "robot" {
			kind = FacilityRobotFactory
			typeKey = "robot_factory"
		}
		id := f.ID
		if id <= 0 {
			id = i + 1
		}
		out = append(out, FacilitySpec{
			ID:       id,
			Kind:     kind,
			SectorID: f.SectorID,
			Modules: []FacilityModuleSpec{
				{
					TypeKey:       typeKey,
					Pos:           f.Pos,
					CanSpawnUnits: true,
					Weight:        1.0,
				},
			},
		})
	}
	return out
}

// HasPowerStations reports whether the map defines any Power Station facility complexes.
func (m *MapMeta) HasPowerStations() bool {
	if m == nil {
		return false
	}
	for _, f := range m.Facilities {
		if f.Kind == FacilityPowerStation && len(f.Modules) > 0 {
			return true
		}
	}
	return false
}

// HeightmapHash returns a deterministic SHA-256 hex digest of the heightmap samples.
func (p *MapPackage) HeightmapHash() string {
	h := sha256.New()
	var buf [4]byte
	for _, v := range p.Heights {
		binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
		h.Write(buf[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// EncodeRLE encodes a slice of int16 sector IDs into RLERuns.
func EncodeRLE(vals []int16) []RLERun {
	if len(vals) == 0 {
		return nil
	}
	var runs []RLERun
	cur := vals[0]
	count := 1
	for i := 1; i < len(vals); i++ {
		if vals[i] == cur {
			count++
		} else {
			runs = append(runs, RLERun{count, int(cur)})
			cur = vals[i]
			count = 1
		}
	}
	runs = append(runs, RLERun{count, int(cur)})
	return runs
}

// DecodeRLE decodes RLERuns into a slice of length expectedLen.
func DecodeRLE(runs []RLERun, expectedLen int) ([]int16, error) {
	out := make([]int16, 0, expectedLen)
	for _, r := range runs {
		if r[0] < 0 {
			return nil, fmt.Errorf("negative RLE count %d", r[0])
		}
		for i := 0; i < r[0]; i++ {
			out = append(out, int16(r[1]))
		}
	}
	if len(out) != expectedLen {
		return nil, fmt.Errorf("decoded RLE length %d, expected %d", len(out), expectedLen)
	}
	return out, nil
}

// WritePackage writes height.png, surfaces.png, and map.json into dir.
func WritePackage(dir string, pkg *MapPackage) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	w, h := pkg.Meta.Width, pkg.Meta.Height
	if len(pkg.Heights) != w*h {
		return fmt.Errorf("heights length %d != %dx%d", len(pkg.Heights), w, h)
	}
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	if len(pkg.Surfaces) != sw*sh {
		return fmt.Errorf("surfaces length %d != %dx%d", len(pkg.Surfaces), sw, sh)
	}
	maxH := pkg.Meta.MaxHeight
	if maxH <= 0 {
		maxH = DefaultMaxHeight
		pkg.Meta.MaxHeight = maxH
	}

	// 1. height.png (16-bit grayscale)
	hImg := image.NewGray16(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := float64(pkg.Heights[y*w+x]) / maxH
			if v < 0 {
				v = 0
			} else if v > 1 {
				v = 1
			}
			q := uint16(math.Round(v * 65535.0))
			hImg.SetGray16(x, y, color.Gray16{Y: q})
		}
	}
	if err := writePNG(filepath.Join(dir, "height.png"), hImg); err != nil {
		return err
	}

	// 2. surfaces.png (8-bit indexed surface IDs)
	sImg := image.NewGray(image.Rect(0, 0, sw, sh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			sImg.SetGray(x, y, color.Gray{Y: pkg.Surfaces[y*sw+x]})
		}
	}
	if err := writePNG(filepath.Join(dir, "surfaces.png"), sImg); err != nil {
		return err
	}

	// 3. map.json
	meta := pkg.Meta
	if len(pkg.SectorGrid) == sw*sh {
		meta.SectorGridRLE = EncodeRLE(pkg.SectorGrid)
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal map.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "map.json"), append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("write map.json: %w", err)
	}
	return nil
}

func writePNG(filePath string, img image.Image) error {
	f, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("create %s: %w", filePath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return fmt.Errorf("encode %s: %w", filePath, err)
	}
	return nil
}

// ReadPackage reads a map package from a directory on disk.
func ReadPackage(dir string) (*MapPackage, error) {
	return ReadPackageFS(os.DirFS(dir), ".")
}

// ReadPackageFS reads a map package from an fs.FS under dir.
func ReadPackageFS(fsys fs.FS, dir string) (*MapPackage, error) {
	metaBytes, err := fs.ReadFile(fsys, path.Join(dir, "map.json"))
	if err != nil {
		return nil, fmt.Errorf("read map.json: %w", err)
	}
	var meta MapMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, fmt.Errorf("parse map.json: %w", err)
	}
	if meta.Width < 128 || meta.Width > 2048 || meta.Height < 128 || meta.Height > 2048 {
		return nil, fmt.Errorf("map size %dx%d out of range [128..2048]", meta.Width, meta.Height)
	}
	if meta.MaxHeight <= 0 {
		meta.MaxHeight = DefaultMaxHeight
	}

	// Read height.png
	hf, err := fsys.Open(path.Join(dir, "height.png"))
	if err != nil {
		return nil, fmt.Errorf("open height.png: %w", err)
	}
	hImg, err := png.Decode(hf)
	hf.Close()
	if err != nil {
		return nil, fmt.Errorf("decode height.png: %w", err)
	}
	hb := hImg.Bounds()
	if hb.Dx() != meta.Width || hb.Dy() != meta.Height {
		return nil, fmt.Errorf("height.png size %dx%d != map.json %dx%d", hb.Dx(), hb.Dy(), meta.Width, meta.Height)
	}
	heights := make([]float32, meta.Width*meta.Height)
	for y := 0; y < meta.Height; y++ {
		for x := 0; x < meta.Width; x++ {
			g16 := color.Gray16Model.Convert(hImg.At(hb.Min.X+x, hb.Min.Y+y)).(color.Gray16)
			heights[y*meta.Width+x] = float32(float64(g16.Y) / 65535.0 * meta.MaxHeight)
		}
	}

	// Read surfaces.png
	sf, err := fsys.Open(path.Join(dir, "surfaces.png"))
	if err != nil {
		return nil, fmt.Errorf("open surfaces.png: %w", err)
	}
	sImg, err := png.Decode(sf)
	sf.Close()
	if err != nil {
		return nil, fmt.Errorf("decode surfaces.png: %w", err)
	}
	sw, sh := meta.Width/SurfaceCellSize, meta.Height/SurfaceCellSize
	sb := sImg.Bounds()
	if sb.Dx() != sw || sb.Dy() != sh {
		return nil, fmt.Errorf("surfaces.png size %dx%d != expected %dx%d", sb.Dx(), sb.Dy(), sw, sh)
	}
	surfaces := make([]uint8, sw*sh)
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			g := color.GrayModel.Convert(sImg.At(sb.Min.X+x, sb.Min.Y+y)).(color.Gray)
			surfaces[y*sw+x] = g.Y
		}
	}

	var sectorGrid []int16
	if len(meta.SectorGridRLE) > 0 {
		sectorGrid, err = DecodeRLE(meta.SectorGridRLE, sw*sh)
		if err != nil {
			return nil, fmt.Errorf("decode sectorGridRle: %w", err)
		}
	} else {
		sectorGrid = make([]int16, sw*sh)
	}

	return &MapPackage{
		Meta:       meta,
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}, nil
}
