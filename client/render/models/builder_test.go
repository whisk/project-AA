package models

import (
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func assertOutwardNormals(t *testing.T, name string, mb *MeshBuilder, center vec.Vec3) {
	t.Helper()
	if len(mb.verts) == 0 || len(mb.verts)%9 != 0 {
		t.Fatalf("%s: invalid vertex buffer len=%d", name, len(mb.verts))
	}
	tris := len(mb.verts) / 9
	for i := 0; i < tris; i++ {
		base := i * 9
		p0 := vec.V3(float64(mb.verts[base+0]), float64(mb.verts[base+1]), float64(mb.verts[base+2]))
		p1 := vec.V3(float64(mb.verts[base+3]), float64(mb.verts[base+4]), float64(mb.verts[base+5]))
		p2 := vec.V3(float64(mb.verts[base+6]), float64(mb.verts[base+7]), float64(mb.verts[base+8]))
		n := vec.V3(float64(mb.norms[base+0]), float64(mb.norms[base+1]), float64(mb.norms[base+2]))
		triCenter := p0.Add(p1).Add(p2).Scale(1.0 / 3.0)
		outward := triCenter.Sub(center)
		if outward.Dot(n) <= 0 {
			t.Errorf("%s tri %d has inward normal %v at center %v (centroid %v)", name, i, n, triCenter, center)
		}
	}
}

func TestMeshBuilderPrimitivesOutwardWinding(t *testing.T) {
	col := rl.NewColor(128, 128, 128, 0)

	var b1 MeshBuilder
	b1.AddBox(1, 2, 3, 2, 3, 4, col)
	assertOutwardNormals(t, "AddBox", &b1, vec.V3(1, 2, 3))

	var b2 MeshBuilder
	xAx := vec.V3(1, 1, 0).Norm()
	yAx := vec.V3(-1, 1, 0).Norm()
	zAx := vec.V3(0, 0, -1) // intentionally left-handed to verify automatic flip!
	b2.AddOrientedBox(vec.V3(0, 0.5, 0), xAx, yAx, zAx, 1.2, 0.3, 0.2, col)
	assertOutwardNormals(t, "AddOrientedBox", &b2, vec.V3(0, 0.5, 0))

	var b3 MeshBuilder
	b3.AddTaperedBox(0, 0, 1.0, 0, 0.9, 0.9, 0.2, 0.2, col)
	assertOutwardNormals(t, "AddTaperedBox", &b3, vec.V3(0, 0.4, 0))

	var b4 MeshBuilder
	b4.AddCylinder(0, 0, 1.0, 0, 0.5, 0.2, 8, col)
	assertOutwardNormals(t, "AddCylinder", &b4, vec.V3(0, 0.4, 0))

	var b5 MeshBuilder
	b5.AddCylinderX(-1.0, 1.0, 0.2, -0.3, 0.4, 0.2, 8, col)
	assertOutwardNormals(t, "AddCylinderX", &b5, vec.V3(0, 0.2, -0.3))

	var b6 MeshBuilder
	b6.AddCylinderZ(0.5, 0.4, -0.25, 0.25, 0.44, 0.44, 10, col)
	assertOutwardNormals(t, "AddCylinderZ", &b6, vec.V3(0.5, 0.4, 0))
}
