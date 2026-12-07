package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render/models"
	"github.com/whisk/project-aa/vec"
)

// MeshBuilder is an alias to models.MeshBuilder so render helpers and external callers share one builder.
type MeshBuilder = models.MeshBuilder

// BasisMatrix constructs a raylib transform matrix mapping local (+X=fwd, +Y=up, +Z=right)
// to world space at origin. (fwd, up, right) must be a right-handed orthonormal basis.
func BasisMatrix(origin, fwd, up, right vec.Vec3) rl.Matrix {
	return rl.Matrix{
		M0: float32(fwd.X), M4: float32(up.X), M8: float32(right.X), M12: float32(origin.X),
		M1: float32(fwd.Y), M5: float32(up.Y), M9: float32(right.Y), M13: float32(origin.Y),
		M2: float32(fwd.Z), M6: float32(up.Z), M10: float32(right.Z), M14: float32(origin.Z),
		M3: 0, M7: 0, M11: 0, M15: 1,
	}
}

// BuildingShearFactor returns the ground-locked northward shear k = -dz/dy so buildings keep
// crisp, readable facades across the 60..80 deg camera pitch range.
func BuildingShearFactor(pitchDeg float64) float64 {
	if pitchDeg <= 60.0 {
		return 0
	}
	effDeg := 60.0 + 0.5*(pitchDeg-60.0)
	pRad := vec.Clamp(pitchDeg, 60.0, 89.0) * math.Pi / 180.0
	eRad := effDeg * math.Pi / 180.0
	sinP := math.Sin(pRad)
	if sinP < 0.2 {
		return 0
	}
	return math.Max(0, (math.Cos(eRad)-math.Cos(pRad))/sinP)
}

// FlagShearFactor returns a slightly stronger northward shear for non-physical capture flags.
func FlagShearFactor(pitchDeg float64) float64 {
	effDeg := 55.0 + 0.5*(vec.Clamp(pitchDeg, 60.0, 80.0)-60.0)
	pRad := vec.Clamp(pitchDeg, 55.0, 89.0) * math.Pi / 180.0
	eRad := effDeg * math.Pi / 180.0
	sinP := math.Sin(pRad)
	if sinP < 0.2 {
		return 0
	}
	return math.Max(0, (math.Cos(eRad)-math.Cos(pRad))/sinP)
}

// NorthShearMatrix returns a ground-locked shear matrix (z' = z - k*y) that leans vertical
// building/flag geometry northward (-Z) while keeping ground-level y=0 pads 100% flush on terrain.
func NorthShearMatrix(k float64) rl.Matrix {
	m := rl.MatrixIdentity()
	m.M6 = float32(-k)
	return m
}
