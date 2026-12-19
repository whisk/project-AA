package models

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
//   - R, G, B: literal base surface color (used directly when A == 0, e.g. tracks, barrels, steel).
//   - A (0..255):
//   - 0        = literal RGB (no team/palette tinting)
//   - 1..199   = primary team hull / stone / wall color scaled by brightness R/255
//   - 200..255 = bright team accent / roof color scaled by brightness R/255
type MeshBuilder struct {
	verts  []float32
	norms  []float32
	colors []uint8
}

// TeamPrimaryColor returns a vertex color tinted by the primary team/material palette at brightness (0..255).
func TeamPrimaryColor(brightness uint8) rl.Color {
	return rl.NewColor(brightness, brightness, brightness, 160)
}

// TeamAccentColor returns a vertex color tinted by the secondary accent palette at brightness (0..255).
func TeamAccentColor(brightness uint8) rl.Color {
	return rl.NewColor(brightness, brightness, brightness, 240)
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

	mb.AddQuad(p010, p011, p111, p110, col) // +Y Top
	mb.AddQuad(p000, p100, p101, p001, col) // -Y Bottom
	mb.AddQuad(p100, p110, p111, p101, col) // +X Front
	mb.AddQuad(p001, p011, p010, p000, col) // -X Rear
	mb.AddQuad(p101, p111, p011, p001, col) // +Z Starboard
	mb.AddQuad(p000, p010, p110, p100, col) // -Z Port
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
		mb.AddQuad(bot[i], top[i], top[j], bot[j], col)
		mb.AddTri(topC, top[j], top[i], col)
		mb.AddTri(botC, bot[i], bot[j], col)
	}
}

// AddOrientedBox appends a closed 6-face box centered at center with full extents (lx, ly, lz)
// along the given orthonormal axes (xAxis, yAxis, zAxis). Enforces right-handed winding so
// all faces point outward for watertight shadow casting.
func (mb *MeshBuilder) AddOrientedBox(center, xAxis, yAxis, zAxis vec.Vec3, lx, ly, lz float64, col rl.Color) {
	xAxis = xAxis.Norm()
	yAxis = yAxis.Norm()
	zAxis = zAxis.Norm()
	if xAxis.Cross(yAxis).Dot(zAxis) < 0 {
		zAxis = zAxis.Scale(-1)
	}
	dx := xAxis.Scale(lx * 0.5)
	dy := yAxis.Scale(ly * 0.5)
	dz := zAxis.Scale(lz * 0.5)

	p000 := center.Sub(dx).Sub(dy).Sub(dz)
	p001 := center.Sub(dx).Sub(dy).Add(dz)
	p010 := center.Sub(dx).Add(dy).Sub(dz)
	p011 := center.Sub(dx).Add(dy).Add(dz)
	p100 := center.Add(dx).Sub(dy).Sub(dz)
	p101 := center.Add(dx).Sub(dy).Add(dz)
	p110 := center.Add(dx).Add(dy).Sub(dz)
	p111 := center.Add(dx).Add(dy).Add(dz)

	mb.AddQuad(p010, p011, p111, p110, col) // +Y Top
	mb.AddQuad(p000, p100, p101, p001, col) // -Y Bottom
	mb.AddQuad(p100, p110, p111, p101, col) // +X Front
	mb.AddQuad(p001, p011, p010, p000, col) // -X Rear
	mb.AddQuad(p101, p111, p011, p001, col) // +Z Starboard
	mb.AddQuad(p000, p010, p110, p100, col) // -Z Port
}

// AddTaperedBox appends a closed vertical frustum / truncated pyramid centered at (cx, cz)
// spanning y in [y0, y1] with bottom footprint (lx0, lz0) and top footprint (lx1, lz1).
func (mb *MeshBuilder) AddTaperedBox(cx, y0, y1, cz, lx0, lz0, lx1, lz1 float64, col rl.Color) {
	if y1 < y0 {
		y0, y1 = y1, y0
		lx0, lx1 = lx1, lx0
		lz0, lz1 = lz1, lz0
	}
	hx0, hz0 := lx0*0.5, lz0*0.5
	hx1, hz1 := lx1*0.5, lz1*0.5

	p000 := vec.V3(cx-hx0, y0, cz-hz0)
	p001 := vec.V3(cx-hx0, y0, cz+hz0)
	p100 := vec.V3(cx+hx0, y0, cz-hz0)
	p101 := vec.V3(cx+hx0, y0, cz+hz0)

	p010 := vec.V3(cx-hx1, y1, cz-hz1)
	p011 := vec.V3(cx-hx1, y1, cz+hz1)
	p110 := vec.V3(cx+hx1, y1, cz-hz1)
	p111 := vec.V3(cx+hx1, y1, cz+hz1)

	mb.AddQuad(p010, p011, p111, p110, col) // +Y Top
	mb.AddQuad(p000, p100, p101, p001, col) // -Y Bottom
	mb.AddQuad(p100, p110, p111, p101, col) // +X Front
	mb.AddQuad(p001, p011, p010, p000, col) // -X Rear
	mb.AddQuad(p101, p111, p011, p001, col) // +Z Starboard
	mb.AddQuad(p000, p010, p110, p100, col) // -Z Port
}

// AddCylinderX appends a closed cylinder/frustum oriented along +X, spanning x in [x0, x1],
// centered at (cy, cz) with end radii r0 (at x0) and r1 (at x1).
func (mb *MeshBuilder) AddCylinderX(x0, x1, cy, cz, r0, r1 float64, segs int, col rl.Color) {
	if segs < 3 {
		segs = 6
	}
	if x1 < x0 {
		x0, x1 = x1, x0
		r0, r1 = r1, r0
	}
	ring0 := make([]vec.Vec3, segs)
	ring1 := make([]vec.Vec3, segs)
	for i := 0; i < segs; i++ {
		ang := float64(i) * (2.0 * math.Pi / float64(segs))
		ca, sa := math.Cos(ang), math.Sin(ang)
		ring0[i] = vec.V3(x0, cy+ca*r0, cz+sa*r0)
		ring1[i] = vec.V3(x1, cy+ca*r1, cz+sa*r1)
	}
	c0 := vec.V3(x0, cy, cz)
	c1 := vec.V3(x1, cy, cz)
	for i := 0; i < segs; i++ {
		j := (i + 1) % segs
		mb.AddQuad(ring0[i], ring0[j], ring1[j], ring1[i], col)
		if r1 > 1e-6 {
			mb.AddTri(c1, ring1[i], ring1[j], col)
		}
		if r0 > 1e-6 {
			mb.AddTri(c0, ring0[j], ring0[i], col)
		}
	}
}

// AddCylinderZ appends a closed cylinder/frustum oriented along +Z (useful for vehicle wheels),
// centered at (cx, cy), spanning z in [z0, z1] with end radii r0 (at z0) and r1 (at z1).
func (mb *MeshBuilder) AddCylinderZ(cx, cy, z0, z1, r0, r1 float64, segs int, col rl.Color) {
	if segs < 3 {
		segs = 6
	}
	if z1 < z0 {
		z0, z1 = z1, z0
		r0, r1 = r1, r0
	}
	ring0 := make([]vec.Vec3, segs)
	ring1 := make([]vec.Vec3, segs)
	for i := 0; i < segs; i++ {
		ang := float64(i) * (2.0 * math.Pi / float64(segs))
		ca, sa := math.Cos(ang), math.Sin(ang)
		ring0[i] = vec.V3(cx+ca*r0, cy+sa*r0, z0)
		ring1[i] = vec.V3(cx+ca*r1, cy+sa*r1, z1)
	}
	c0 := vec.V3(cx, cy, z0)
	c1 := vec.V3(cx, cy, z1)
	for i := 0; i < segs; i++ {
		j := (i + 1) % segs
		mb.AddQuad(ring0[i], ring0[j], ring1[j], ring1[i], col)
		if r1 > 1e-6 {
			mb.AddTri(c1, ring1[i], ring1[j], col)
		}
		if r0 > 1e-6 {
			mb.AddTri(c0, ring0[j], ring0[i], col)
		}
	}
}

// Scale uniformly scales all accumulated vertex positions by s around the local origin.
func (mb *MeshBuilder) Scale(s float64) {
	sf := float32(s)
	for i := range mb.verts {
		mb.verts[i] *= sf
	}
}

// Upload uploads all accumulated triangles to GPU VBOs and returns a cgo-safe rl.Mesh.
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

	m.Vertices = nil
	m.Normals = nil
	m.Colors = nil
	return m
}

// UnloadMeshSafe unloads m if it holds GPU vertices and zeros all fields (including VaoID/VboID).
func UnloadMeshSafe(m *rl.Mesh) {
	if m != nil && m.VertexCount > 0 {
		rl.UnloadMesh(m)
		*m = rl.Mesh{}
	}
}
