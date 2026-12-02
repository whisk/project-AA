package mapfmt

import (
	"math"
	"strings"
	"testing"

	"github.com/whisk/project-aa/vec"
)

func TestParseAndExpandSketch(t *testing.T) {
	src := `
# tiny mirrored test sketch
size 128x128
cell 16
biome temperate
symmetry mirror-x
heights
  2211
  2211
  1100
  1100
  1100
  1100
  2211
  2211
features
  ....
  ..=.
  ...~
  ...~
  ...~
  ...~
  ../.
  ....
markers
  hq 0,3
  factory 2,1
  flag 3,6
`
	sk, err := ParseSketch(strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParseSketch failed: %v", err)
	}
	if sk.Cols != 4 || sk.Rows != 8 {
		t.Fatalf("authored grid %dx%d, want 4x8", sk.Cols, sk.Rows)
	}
	exp, err := sk.Expand()
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if exp.Cols != 8 || exp.Rows != 8 {
		t.Fatalf("expanded grid %dx%d, want 8x8", exp.Cols, exp.Rows)
	}
	if exp.HeightAt(7, 0) != 2 || exp.HeightAt(4, 0) != 1 {
		t.Fatalf("mirrored heights wrong: (7,0)=%d (4,0)=%d", exp.HeightAt(7, 0), exp.HeightAt(4, 0))
	}
	if exp.FeatureAt(4, 2) != '~' {
		t.Fatalf("mirrored feature wrong: %q", exp.FeatureAt(4, 2))
	}
	if len(exp.Markers) != 6 {
		t.Fatalf("expected 6 mirrored markers, got %d", len(exp.Markers))
	}

	var buf strings.Builder
	if err := sk.Write(&buf); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	sk2, err := ParseSketch(strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("re-parse failed: %v", err)
	}
	if sk2.Width != sk.Width || len(sk2.Markers) != len(sk.Markers) {
		t.Fatalf("round-trip mismatch")
	}
}

func TestPackageRoundTrip(t *testing.T) {
	dir := t.TempDir()
	w, h := 128, 128
	sw, sh := w/SurfaceCellSize, h/SurfaceCellSize
	heights := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			heights[y*w+x] = float32(x+y) * 0.1
		}
	}
	surfaces := make([]uint8, sw*sh)
	sectors := make([]int16, sw*sh)
	for i := range surfaces {
		surfaces[i] = uint8(i % 6)
		sectors[i] = int16(i % 4)
	}

	pkg := &MapPackage{
		Meta: MapMeta{
			Name:             "test",
			Width:            w,
			Height:           h,
			MaxHeight:        64,
			WaterLevel:       2,
			Biome:            "temperate",
			Seed:             42,
			GeneratorVersion: "0.1",
			HQs: []HQSpec{
				{Player: 0, SectorID: 0, Pos: vec.V2(16, 64), SketchCell: [2]int{1, 4}},
			},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectors,
	}

	if err := WritePackage(dir, pkg); err != nil {
		t.Fatalf("WritePackage failed: %v", err)
	}
	got, err := ReadPackage(dir)
	if err != nil {
		t.Fatalf("ReadPackage failed: %v", err)
	}
	if got.Meta.Name != "test" || got.Meta.Width != w || got.Meta.Height != h {
		t.Fatalf("meta mismatch: %+v", got.Meta)
	}
	for i := range heights {
		if math.Abs(float64(got.Heights[i]-heights[i])) > 0.002 {
			t.Fatalf("height[%d]=%v want %v", i, got.Heights[i], heights[i])
		}
	}
	for i := range surfaces {
		if got.Surfaces[i] != surfaces[i] {
			t.Fatalf("surface[%d]=%d want %d", i, got.Surfaces[i], surfaces[i])
		}
		if got.SectorGrid[i] != sectors[i] {
			t.Fatalf("sector[%d]=%d want %d", i, got.SectorGrid[i], sectors[i])
		}
	}
}
