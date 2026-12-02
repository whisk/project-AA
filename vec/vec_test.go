package vec

import (
	"math"
	"testing"
)

func almostEq(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func TestVec2Ops(t *testing.T) {
	a := V2(3, 4)
	b := V2(1, -2)

	if got := a.Len(); !almostEq(got, 5, 1e-9) {
		t.Fatalf("Len = %v, want 5", got)
	}
	if got := a.Add(b); got != V2(4, 2) {
		t.Fatalf("Add = %v", got)
	}
	if got := a.Sub(b); got != V2(2, 6) {
		t.Fatalf("Sub = %v", got)
	}
	if got := a.Dot(b); !almostEq(got, -5, 1e-9) {
		t.Fatalf("Dot = %v, want -5", got)
	}
	if got := a.Cross(b); !almostEq(got, -10, 1e-9) {
		t.Fatalf("Cross = %v, want -10", got)
	}
	if got := a.Norm(); !almostEq(got.Len(), 1, 1e-9) {
		t.Fatalf("Norm len = %v", got.Len())
	}
	if got := Zero2().Norm(); got != Zero2() {
		t.Fatalf("Zero norm = %v", got)
	}
	if got := a.ClampLen(2.5); !almostEq(got.Len(), 2.5, 1e-9) {
		t.Fatalf("ClampLen = %v", got.Len())
	}
	rot := V2(1, 0).Rotate(math.Pi / 2)
	if !almostEq(rot.X, 0, 1e-9) || !almostEq(rot.Y, 1, 1e-9) {
		t.Fatalf("Rotate = %v", rot)
	}
}

func TestVec3Ops(t *testing.T) {
	x := V3(1, 0, 0)
	y := V3(0, 1, 0)
	z := x.Cross(y)
	if z != V3(0, 0, 1) {
		t.Fatalf("Cross = %v, want (0,0,1)", z)
	}
	n := V3(0, 3, 4).Norm()
	if !almostEq(n.Len(), 1, 1e-9) || !almostEq(n.Z, 0.8, 1e-9) {
		t.Fatalf("Norm = %v", n)
	}
}

func TestHelpers(t *testing.T) {
	if got := Clamp(5, 0, 3); got != 3 {
		t.Fatalf("Clamp = %v", got)
	}
	if got := Lerp(10, 20, 0.25); !almostEq(got, 12.5, 1e-9) {
		t.Fatalf("Lerp = %v", got)
	}
	if got := Smoothstep(0, 1, 0.5); !almostEq(got, 0.5, 1e-9) {
		t.Fatalf("Smoothstep(0.5) = %v", got)
	}
}
