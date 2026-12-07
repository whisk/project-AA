package render

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// BasisMatrixScaled3 builds a world transform from orthonormal (fwd, up, right) with independent
// (sx, sy, sz) scaling along (fwd, up, right).
func BasisMatrixScaled3(origin, fwd, up, right vec.Vec3, sx, sy, sz float64) rl.Matrix {
	return BasisMatrix(origin, fwd.Scale(sx), up.Scale(sy), right.Scale(sz))
}

// BasisMatrixScaled builds a world transform from orthonormal (fwd, up, right) with uniform scale.
func BasisMatrixScaled(origin, fwd, up, right vec.Vec3, scale float64) rl.Matrix {
	return BasisMatrix(origin, fwd.Scale(scale), up.Scale(scale), right.Scale(scale))
}
