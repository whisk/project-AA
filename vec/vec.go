package vec

import "math"

// Vec2 is a 2D vector in float64 world units (horizontal X, Y plane).
type Vec2 struct {
	X, Y float64
}

// Vec3 is a 3D vector in float64 world units (X, Y horizontal, Z up).
type Vec3 struct {
	X, Y, Z float64
}

func V2(x, y float64) Vec2     { return Vec2{X: x, Y: y} }
func V3(x, y, z float64) Vec3  { return Vec3{X: x, Y: y, Z: z} }
func Zero2() Vec2              { return Vec2{} }
func Zero3() Vec3              { return Vec3{} }
func FromAngle(rad float64) Vec2 { return Vec2{X: math.Cos(rad), Y: math.Sin(rad)} }

func (a Vec2) Add(b Vec2) Vec2      { return Vec2{X: a.X + b.X, Y: a.Y + b.Y} }
func (a Vec2) Sub(b Vec2) Vec2      { return Vec2{X: a.X - b.X, Y: a.Y - b.Y} }
func (a Vec2) Scale(s float64) Vec2 { return Vec2{X: a.X * s, Y: a.Y * s} }
func (a Vec2) Neg() Vec2            { return Vec2{X: -a.X, Y: -a.Y} }
func (a Vec2) Dot(b Vec2) float64   { return a.X*b.X + a.Y*b.Y }
func (a Vec2) Cross(b Vec2) float64 { return a.X*b.Y - a.Y*b.X }
func (a Vec2) LenSq() float64       { return a.X*a.X + a.Y*a.Y }
func (a Vec2) Len() float64         { return math.Hypot(a.X, a.Y) }
func (a Vec2) DistSq(b Vec2) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}
func (a Vec2) Dist(b Vec2) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
func (a Vec2) Angle() float64      { return math.Atan2(a.Y, a.X) }
func (a Vec2) Perp() Vec2          { return Vec2{X: -a.Y, Y: a.X} }

func (a Vec2) Norm() Vec2 {
	l := a.Len()
	if l == 0 {
		return Vec2{}
	}
	return Vec2{X: a.X / l, Y: a.Y / l}
}

func (a Vec2) ClampLen(maxLen float64) Vec2 {
	if maxLen <= 0 {
		return Vec2{}
	}
	l := a.Len()
	if l <= maxLen || l == 0 {
		return a
	}
	return a.Scale(maxLen / l)
}

func (a Vec2) Rotate(rad float64) Vec2 {
	c, s := math.Cos(rad), math.Sin(rad)
	return Vec2{X: a.X*c - a.Y*s, Y: a.X*s + a.Y*c}
}

func (a Vec2) Lerp(b Vec2, t float64) Vec2 {
	return Vec2{
		X: a.X + (b.X-a.X)*t,
		Y: a.Y + (b.Y-a.Y)*t,
	}
}

func (a Vec3) Add(b Vec3) Vec3      { return Vec3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z} }
func (a Vec3) Sub(b Vec3) Vec3      { return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z} }
func (a Vec3) Scale(s float64) Vec3 { return Vec3{X: a.X * s, Y: a.Y * s, Z: a.Z * s} }
func (a Vec3) Dot(b Vec3) float64   { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func (a Vec3) LenSq() float64       { return a.X*a.X + a.Y*a.Y + a.Z*a.Z }
func (a Vec3) Len() float64         { return math.Sqrt(a.LenSq()) }
func (a Vec3) XY() Vec2             { return Vec2{X: a.X, Y: a.Y} }

func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func (a Vec3) Norm() Vec3 {
	l := a.Len()
	if l == 0 {
		return Vec3{}
	}
	return Vec3{X: a.X / l, Y: a.Y / l, Z: a.Z / l}
}

func (a Vec3) Lerp(b Vec3, t float64) Vec3 {
	return Vec3{
		X: a.X + (b.X-a.X)*t,
		Y: a.Y + (b.Y-a.Y)*t,
		Z: a.Z + (b.Z-a.Z)*t,
	}
}

func Clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func Lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func Smoothstep(edge0, edge1, x float64) float64 {
	if edge1 == edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := Clamp((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}
