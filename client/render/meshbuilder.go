package render

import (
	"math"
	"runtime"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// MeshBuilder accumulates flat-shaded non-indexed 3D triangles and uploads them as a
// cgo-safe GPU-resident rl.Mesh (with positions, flat outward normals, and RGBA vertex colors).
//
// Vertex color convention for the unified lit unit/prop shader:
//   - R, G, B: literal base surface color (used directly when A == 0, e.g. tracks, barrels, rocks).
//   - A (0..255):
//     * 0       = literal RGB (no team tinting)
//     * 1..199  = primary team hull color scaled by brightness R/255
//     * 200..255 = bright team accent color scaled by brightness R/255
type MeshBuilder struct {
	verts  []float32
	norms  []float32
	colors []uint8
}

// AddTri appends a single outward-facing CCW triangle (a -> b -> c) with automatic flat normal.
func (mb *MeshBuilder) AddTri(a, b, c vec.Vec3, col rl.Color) {
	u := b.Sub(a)
	v := c.Sub(a)
	n := u.Cross(v)
	if n.LenSq() < 1e-12 {
		return
	}
	n = n.Norm()
	mb.AddTriWithNormal(a, b, c, n, col)
}

// AddTriWithNormal appends a single triangle with an explicit unit normal.
func (mb *MeshBuilder) AddTriWithNormal(a, b, c, n vec.Vec3, col rl.Color) {
	pts := [3]vec.Vec3{a, b, c}
	for _, p := range pts {
		mb.verts = append(mb.verts, float32(p.X), float32(p.Y), float32(p.Z))
		mb.norms = append(mb.norms, float32(n.X), float32(n.Y), float32(n.Z))
		mb.colors = append(mb.colors, col.R, col.G, col.B, col.A)
	}
}

// AddQuad appends an outward CCW quad (a -> b -> c -> d) split into two triangles.
func (mb *MeshBuilder) AddQuad(a, b, c, d vec.Vec3, col rl.Color) {
	mb.AddTri(a, b, c, col)
	mb.AddTri(a, c, d, col)
}

// AddBox appends an axis-aligned closed 3D box centered at (cx, cy, cz) with full dimensions (lx, ly, lz)
// along (+X forward, +Y up, +Z right/starboard). All 6 faces are emitted with outward CCW winding
// so shadow casting is completely watertight from every sun angle.
func (mb *MeshBuilder) AddBox(cx, cy, cz, lx, ly, lz float64, col rl.Color) {
	hx, hy, hz := lx*0.5, ly*0.5, lz*0.5
	x0, x1 := cx-hx, cx+hx
	y0, y1 := cy-hy, cy+hy
	z0, z1 := cz-hz, cz+hz

	p000 := vec.V3(x0, y0, z0)
	p001 := vec.V3(x0, y0, z1)
	p010 := vec.V3(x0, y1, z0)
	p011 := vec.V3(x0, y1, z1)
	p100 := vec.V3(x1, y0, z0)
	p101 := vec.V3(x1, y0, z1)
	p110 := vec.V3(x1, y1, z0)
	p111 := vec.V3(x1, y1, z1)

	// +Y Top
	mb.AddQuad(p010, p011, p111, p110, col)
	// -Y Bottom
	mb.AddQuad(p000, p100, p101, p001, col)
	// +X Front
	mb.AddQuad(p100, p110, p111, p101, col)
	// -X Rear
	mb.AddQuad(p001, p011, p010, p000, col)
	// +Z Starboard
	mb.AddQuad(p101, p111, p011, p001, col)
	// -Z Port
	mb.AddQuad(p000, p010, p110, p100, col)
}

// AddCylinder appends a vertical closed cylinder centered horizontally at (cx, cz), spanning y in [y0, y1].
func (mb *MeshBuilder) AddCylinder(cx, y0, y1, cz, rBottom, rTop float64, segs int, col rl.Color) {
	if segs < 3 {
		segs = 6
	}
	bot := make([]vec.Vec3, segs)
	top := make([]vec.Vec3, segs)
	for i := 0; i < segs; i++ {
		ang := float64(i) * (2.0 * math.Pi / float64(segs))
		ca, sa := math.Cos(ang), math.Sin(ang)
		bot[i] = vec.V3(cx+ca*rBottom, y0, cz+sa*rBottom)
		top[i] = vec.V3(cx+ca*rTop, y1, cz+sa*rTop)
	}
	topC := vec.V3(cx, y1, cz)
	botC := vec.V3(cx, y0, cz)
	for i := 0; i < segs; i++ {
		j := (i + 1) % segs
		// Outward side quad: as angle increases from +X toward +Z, CCW from outside is bot[i]->top[i]->top[j]->bot[j]
		mb.AddQuad(bot[i], top[i], top[j], bot[j], col)
		// Top cap (+Y): topC -> top[j] -> top[i]
		mb.AddTri(topC, top[j], top[i], col)
		// Bottom cap (-Y): botC -> bot[i] -> bot[j]
		mb.AddTri(botC, bot[i], bot[j], col)
	}
}

// Upload uploads all accumulated triangles to GPU VBOs and returns a cgo-safe rl.Mesh.
// Returns an empty rl.Mesh (VertexCount == 0) if no triangles were added.
func (mb *MeshBuilder) Upload() rl.Mesh {
	vCount := len(mb.verts) / 3
	if vCount == 0 {
		return rl.Mesh{}
	}
	m := rl.Mesh{
		VertexCount:   int32(vCount),
		TriangleCount: int32(vCount / 3),
		Vertices:      &mb.verts[0],
		Normals:       &mb.norms[0],
		Colors:        &mb.colors[0],
	}

	var pinner runtime.Pinner
	pinner.Pin(&mb.verts[0])
	pinner.Pin(&mb.norms[0])
	pinner.Pin(&mb.colors[0])
	rl.UploadMesh(&m, false)
	pinner.Unpin()

	// Clear Go-owned pointers so DrawMesh/UnloadMesh never touch Go heap memory across cgo.
	m.Vertices = nil
	m.Normals = nil
	m.Colors = nil
	return m
}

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
// crisp, readable facades across the 60..80 deg camera pitch range:
//   - 60 deg camera -> 60 deg apparent building pitch (k = 0.000)
//   - 70 deg camera -> 65 deg apparent building pitch (k = 0.086)
//   - 80 deg camera -> 70 deg apparent building pitch (k = 0.171)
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

// FlagShearFactor returns a slightly stronger northward shear for non-physical capture flags so
// the flagpole and waving banner read clearly across the entire 60..80 deg range:
//   - 60 deg camera -> 55 deg apparent flag pitch
//   - 70 deg camera -> 60 deg apparent flag pitch
//   - 80 deg camera -> 65 deg apparent flag pitch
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
