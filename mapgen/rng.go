package mapgen

import (
	"math"

	"github.com/whisk/project-aa/vec"
)

// splitMixRNG is a fast, deterministic 64-bit PRNG (SplitMix64).
type splitMixRNG struct {
	state uint64
}

func newRNG(seed int64, salt uint64) *splitMixRNG {
	s := uint64(seed)*0x9e3779b97f4a7c15 ^ salt ^ 0x6a09e667f3bcc909
	if s == 0 {
		s = 0x517cc1b727220a95
	}
	return &splitMixRNG{state: s}
}

func (r *splitMixRNG) Uint64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// Float64 returns a uniform float in [0, 1).
func (r *splitMixRNG) Float64() float64 {
	return float64(r.Uint64()>>11) / float64(uint64(1)<<53)
}

// Range returns a uniform float in [lo, hi).
func (r *splitMixRNG) Range(lo, hi float64) float64 {
	if hi <= lo {
		return lo
	}
	return lo + r.Float64()*(hi-lo)
}

// Intn returns a uniform int in [0, n).
func (r *splitMixRNG) Intn(n int) int {
	if n <= 1 {
		return 0
	}
	return int(r.Uint64() % uint64(n))
}

// Chance returns true with probability p.
func (r *splitMixRNG) Chance(p float64) bool {
	if p <= 0 {
		return false
	}
	if p >= 1 {
		return true
	}
	return r.Float64() < p
}

// BiomeProfile defines procedural terrain & ecological tendencies for a biome.
// Adding new biomes later is pure profile configuration without changing the pipeline.
type BiomeProfile struct {
	Name            string
	BaseSurface     uint8
	DrySurface      uint8
	WetSurface      uint8
	WetFringe       uint8
	MountainSurface uint8
	PeakSnowHeight  float64 // 0 disables snow caps
	HumidityOffset  float64 // shifts Humidity curve (-0.25 drier .. +0.25 wetter)
	TreeScale       float64 // multiplier on tree density
	HedgerowChance  float64 // probability of European field hedgerows along open borders
	RuinOvergrowth  float64 // probability of vegetation spreading into ruined yards
}

var biomeProfiles = map[string]BiomeProfile{
	"abandoned_earth": {
		Name:            "abandoned_earth",
		BaseSurface:     SurfGround,
		DrySurface:      SurfSand,
		WetSurface:      SurfSwamp,
		WetFringe:       SurfMarsh,
		MountainSurface: SurfRock,
		PeakSnowHeight:  38.0,
		HumidityOffset:  0.0,
		TreeScale:       1.0,
		HedgerowChance:  0.42,
		RuinOvergrowth:  0.85,
	},
	"temperate": {
		Name:            "temperate",
		BaseSurface:     SurfGround,
		DrySurface:      SurfSand,
		WetSurface:      SurfSwamp,
		WetFringe:       SurfMarsh,
		MountainSurface: SurfRock,
		PeakSnowHeight:  38.0,
		HumidityOffset:  0.0,
		TreeScale:       1.0,
		HedgerowChance:  0.40,
		RuinOvergrowth:  0.80,
	},
	"desert": {
		Name:            "desert",
		BaseSurface:     SurfSand,
		DrySurface:      SurfSand,
		WetSurface:      SurfMarsh,
		WetFringe:       SurfGround,
		MountainSurface: SurfRock,
		PeakSnowHeight:  0,
		HumidityOffset:  -0.30,
		TreeScale:       0.35,
		HedgerowChance:  0.10,
		RuinOvergrowth:  0.25,
	},
	"arctic": {
		Name:            "arctic",
		BaseSurface:     SurfSnow,
		DrySurface:      SurfRock,
		WetSurface:      SurfSwamp,
		WetFringe:       SurfMarsh,
		MountainSurface: SurfRock,
		PeakSnowHeight:  24.0,
		HumidityOffset:  0.05,
		TreeScale:       0.65,
		HedgerowChance:  0.15,
		RuinOvergrowth:  0.45,
	},
	"volcanic": {
		Name:            "volcanic",
		BaseSurface:     SurfRock,
		DrySurface:      SurfScorched,
		WetSurface:      SurfRubble,
		WetFringe:       SurfRock,
		MountainSurface: SurfRock,
		PeakSnowHeight:  0,
		HumidityOffset:  -0.15,
		TreeScale:       0.20,
		HedgerowChance:  0.05,
		RuinOvergrowth:  0.15,
	},
}

func resolveBiomeProfile(name string) BiomeProfile {
	if p, ok := biomeProfiles[name]; ok {
		return p
	}
	p := biomeProfiles["abandoned_earth"]
	if name != "" {
		p.Name = name
	}
	return p
}

// RidgedFBM2D returns ridged multifractal noise in [0, 1] ideal for mountain ridges and cliffs.
func RidgedFBM2D(x, y float64, seed int64, octaves int) float64 {
	var sum, amp, norm float64
	amp = 1.0
	freq := 1.0
	weight := 1.0
	for i := 0; i < octaves; i++ {
		n := 1.0 - math.Abs(ValueNoise2D(x*freq, y*freq, seed+int64(i)*1997))
		n = n * n * weight
		weight = vec.Clamp(n*1.65, 0.25, 1.0)
		sum += n * amp
		norm += amp
		amp *= 0.5
		freq *= 2.07
	}
	if norm == 0 {
		return 0
	}
	return vec.Clamp(sum/norm, 0, 1)
}

// distPointToSeg returns the Euclidean distance from p to line segment ab and parameter t in [0,1].
func distPointToSeg(p, a, b vec.Vec2) (float64, float64) {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-12 {
		return p.Dist(a), 0
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	proj := a.Add(ab.Scale(t))
	return p.Dist(proj), t
}

// distPointToPolyline returns minimum distance from p to a polyline and the closest point + tangent.
func distPointToPolyline(p vec.Vec2, pts []vec.Vec2) (float64, vec.Vec2, vec.Vec2) {
	if len(pts) == 0 {
		return 1e9, vec.Vec2{}, vec.V2(1, 0)
	}
	if len(pts) == 1 {
		return p.Dist(pts[0]), pts[0], vec.V2(1, 0)
	}
	bestD := 1e18
	var bestPt, bestTan vec.Vec2
	for i := 0; i+1 < len(pts); i++ {
		d, t := distPointToSeg(p, pts[i], pts[i+1])
		if d < bestD {
			bestD = d
			bestPt = pts[i].Lerp(pts[i+1], t)
			bestTan = pts[i+1].Sub(pts[i]).Norm()
		}
	}
	return bestD, bestPt, bestTan
}

// sampleCatmullRom subdivides a polyline with centripetal-like Catmull-Rom smoothing.
func sampleCatmullRom(ctrl []vec.Vec2, segSteps int) []vec.Vec2 {
	if len(ctrl) <= 2 || segSteps <= 1 {
		out := make([]vec.Vec2, len(ctrl))
		copy(out, ctrl)
		return out
	}
	out := make([]vec.Vec2, 0, (len(ctrl)-1)*segSteps+1)
	for i := 0; i+1 < len(ctrl); i++ {
		p0 := ctrl[maxInt(0, i-1)]
		p1 := ctrl[i]
		p2 := ctrl[i+1]
		p3 := ctrl[minInt(len(ctrl)-1, i+2)]
		for s := 0; s < segSteps; s++ {
			t := float64(s) / float64(segSteps)
			t2 := t * t
			t3 := t2 * t
			x := 0.5 * ((2 * p1.X) +
				(-p0.X+p2.X)*t +
				(2*p0.X-5*p1.X+4*p2.X-p3.X)*t2 +
				(-p0.X+3*p1.X-3*p2.X+p3.X)*t3)
			y := 0.5 * ((2 * p1.Y) +
				(-p0.Y+p2.Y)*t +
				(2*p0.Y-5*p1.Y+4*p2.Y-p3.Y)*t2 +
				(-p0.Y+3*p1.Y-3*p2.Y+p3.Y)*t3)
			out = append(out, vec.V2(x, y))
		}
	}
	out = append(out, ctrl[len(ctrl)-1])
	return out
}

// polyAreaSigned returns twice the signed area divided by 2 (positive for CCW in Y-down/Y-up consistent coords).
func polyAreaSigned(poly []vec.Vec2) float64 {
	n := len(poly)
	if n < 3 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		a := poly[i]
		b := poly[(i+1)%n]
		sum += a.X*b.Y - b.X*a.Y
	}
	return 0.5 * sum
}

func polyCentroid(poly []vec.Vec2) vec.Vec2 {
	n := len(poly)
	if n == 0 {
		return vec.Vec2{}
	}
	area2 := 0.0
	cx, cy := 0.0, 0.0
	for i := 0; i < n; i++ {
		a := poly[i]
		b := poly[(i+1)%n]
		cr := a.X*b.Y - b.X*a.Y
		area2 += cr
		cx += (a.X + b.X) * cr
		cy += (a.Y + b.Y) * cr
	}
	if math.Abs(area2) < 1e-6 {
		var s vec.Vec2
		for _, p := range poly {
			s = s.Add(p)
		}
		return s.Scale(1.0 / float64(n))
	}
	inv := 1.0 / (3.0 * area2)
	return vec.V2(cx*inv, cy*inv)
}

// pointInPoly tests point-in-polygon via ray casting (works for both convex and slightly non-convex polygons).
func pointInPoly(p vec.Vec2, poly []vec.Vec2) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	inside := false
	j := n - 1
	for i := 0; i < n; i++ {
		pi, pj := poly[i], poly[j]
		if ((pi.Y > p.Y) != (pj.Y > p.Y)) &&
			(p.X < (pj.X-pi.X)*(p.Y-pi.Y)/(pj.Y-pi.Y+1e-18)+pi.X) {
			inside = !inside
		}
		j = i
	}
	return inside
}

// polyIsConvex returns true if all cross products around the polygon share the same non-zero sign.
func polyIsConvex(poly []vec.Vec2) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	sign := 0.0
	for i := 0; i < n; i++ {
		a := poly[i]
		b := poly[(i+1)%n]
		c := poly[(i+2)%n]
		ab := b.Sub(a)
		bc := c.Sub(b)
		cr := ab.Cross(bc)
		if math.Abs(cr) < 1e-5 {
			continue
		}
		if sign == 0 {
			sign = cr
		} else if sign*cr < 0 {
			return false
		}
	}
	return sign != 0
}

// obb2D represents an oriented rectangular building footprint for exact inter-building clearance checks.
type obb2D struct {
	Center vec.Vec2
	HalfW  float64
	HalfH  float64
	Angle  float64
}

func (b obb2D) Corners() [4]vec.Vec2 {
	c, s := math.Cos(b.Angle), math.Sin(b.Angle)
	ux, uy := c*b.HalfW, s*b.HalfW
	vx, vy := -s*b.HalfH, c*b.HalfH
	return [4]vec.Vec2{
		vec.V2(b.Center.X-ux-vx, b.Center.Y-uy-vy),
		vec.V2(b.Center.X+ux-vx, b.Center.Y+uy-vy),
		vec.V2(b.Center.X+ux+vx, b.Center.Y+uy+vy),
		vec.V2(b.Center.X-ux+vx, b.Center.Y-uy+vy),
	}
}

func (b obb2D) Poly() []vec.Vec2 {
	cs := b.Corners()
	return []vec.Vec2{cs[0], cs[1], cs[2], cs[3]}
}

func (b obb2D) BoundingRadius() float64 {
	return math.Hypot(b.HalfW, b.HalfH)
}

// obbSignedDistPoint returns the signed distance from p to OBB b (negative if inside).
func (b obb2D) SignedDistPoint(p vec.Vec2) float64 {
	rel := p.Sub(b.Center)
	c, s := math.Cos(-b.Angle), math.Sin(-b.Angle)
	lx := rel.X*c - rel.Y*s
	ly := rel.X*s + rel.Y*c
	dx := math.Abs(lx) - b.HalfW
	dy := math.Abs(ly) - b.HalfH
	if dx <= 0 && dy <= 0 {
		return math.Max(dx, dy)
	}
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
}

// obbEdgeGap returns the exact minimum Euclidean edge-to-edge distance between two OBBs (0 if overlapping).
func obbEdgeGap(a, b obb2D) float64 {
	// Quick SAT overlap test + exact corner-to-edge distance when disjoint.
	ac := a.Corners()
	bc := b.Corners()
	axes := [4]vec.Vec2{
		vec.V2(math.Cos(a.Angle), math.Sin(a.Angle)),
		vec.V2(-math.Sin(a.Angle), math.Cos(a.Angle)),
		vec.V2(math.Cos(b.Angle), math.Sin(b.Angle)),
		vec.V2(-math.Sin(b.Angle), math.Cos(b.Angle)),
	}
	separated := false
	for _, ax := range axes {
		minA, maxA := 1e18, -1e18
		for _, p := range ac {
			v := p.Dot(ax)
			if v < minA {
				minA = v
			}
			if v > maxA {
				maxA = v
			}
		}
		minB, maxB := 1e18, -1e18
		for _, p := range bc {
			v := p.Dot(ax)
			if v < minB {
				minB = v
			}
			if v > maxB {
				maxB = v
			}
		}
		if maxA < minB || maxB < minA {
			separated = true
			break
		}
	}
	if !separated {
		return 0
	}
	best := 1e18
	for i := 0; i < 4; i++ {
		if d := b.SignedDistPoint(ac[i]); d < best {
			best = d
		}
		if d := a.SignedDistPoint(bc[i]); d < best {
			best = d
		}
	}
	if best < 0 {
		return 0
	}
	return best
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
