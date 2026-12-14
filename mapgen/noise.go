package mapgen

import "math"

// splitmix64 produces deterministic 64-bit hashes from integer coordinates and a seed.
func hash2D(x, y int64, seed int64) uint64 {
	h := uint64(seed) ^ (uint64(x) * 0x9e3779b97f4a7c15) ^ (uint64(y) * 0xbf58476d1ce4e5b9)
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	return h ^ (h >> 31)
}

func hashFloat(x, y int64, seed int64) float64 {
	// Map top 53 bits to [-1, 1]
	u := hash2D(x, y, seed) >> 11
	return (float64(u)/float64(uint64(1)<<53))*2.0 - 1.0
}

func fade(t float64) float64 {
	return t * t * t * (t*(t*6-15) + 10)
}

func fadeDeriv(t float64) float64 {
	return 30.0 * t * t * (t*(t-2.0) + 1.0)
}

// ValueNoise2D returns smooth deterministic noise in [-1, 1].
func ValueNoise2D(x, y float64, seed int64) float64 {
	xi := int64(math.Floor(x))
	yi := int64(math.Floor(y))
	xf := x - float64(xi)
	yf := y - float64(yi)

	u := fade(xf)
	v := fade(yf)

	n00 := hashFloat(xi, yi, seed)
	n10 := hashFloat(xi+1, yi, seed)
	n01 := hashFloat(xi, yi+1, seed)
	n11 := hashFloat(xi+1, yi+1, seed)

	nx0 := n00 + (n10-n00)*u
	nx1 := n01 + (n11-n01)*u
	return nx0 + (nx1-nx0)*v
}

// ValueNoiseGrad2D returns smooth deterministic value noise in [-1, 1] together with
// its exact analytical partial derivatives (dn/dx, dn/dy).
func ValueNoiseGrad2D(x, y float64, seed int64) (val, dx, dy float64) {
	xi := int64(math.Floor(x))
	yi := int64(math.Floor(y))
	xf := x - float64(xi)
	yf := y - float64(yi)

	u := fade(xf)
	v := fade(yf)
	du := fadeDeriv(xf)
	dv := fadeDeriv(yf)

	a := hashFloat(xi, yi, seed)
	b := hashFloat(xi+1, yi, seed)
	c := hashFloat(xi, yi+1, seed)
	d := hashFloat(xi+1, yi+1, seed)

	k0 := a
	k1 := b - a
	k2 := c - a
	k3 := a - b - c + d

	val = k0 + k1*u + k2*v + k3*u*v
	dx = du * (k1 + k3*v)
	dy = dv * (k2 + k3*u)
	return val, dx, dy
}

// UberFBM2D evaluates Quilez/de Carpentier analytical-derivative "uber-noise":
// high-frequency octaves are damped by accumulated gradient magnitude 1/(1 + gradDamp*|grad|^2),
// producing crisp alpine ridge crests and smooth swept valley slopes in O(octaves).
// ridgeBlend in [0, 1] blends smooth value noise (0) with sharp 1-|n| billow ridges (1).
func UberFBM2D(x, y float64, seed int64, octaves int, ridgeBlend, gradDamp float64) (val, gx, gy float64) {
	if octaves <= 0 {
		return 0, 0, 0
	}
	var sum, norm float64
	var dSumX, dSumY float64
	amp := 1.0
	freq := 1.0
	// Gentle octave rotation breaks cardinal grid alignment.
	const rotC, rotS = 0.8, 0.6
	px, py := x, y
	for i := 0; i < octaves; i++ {
		n, ndx, ndy := ValueNoiseGrad2D(px, py, seed+int64(i)*1013)
		if ridgeBlend > 0 {
			rn := 1.0 - math.Abs(n)
			rn = rn*rn*2.0 - 1.0 // map [0,1] -> [-1,1] with sharp ridge peaks
			sgn := 1.0
			if n < 0 {
				sgn = -1.0
			}
			// d(rn)/d(n) = -4 * (1 - |n|) * sign(n)
			drdn := -4.0 * (1.0 - math.Abs(n)) * sgn
			n = n*(1.0-ridgeBlend) + rn*ridgeBlend
			ndx = ndx*(1.0-ridgeBlend) + (drdn*ndx)*ridgeBlend
			ndy = ndy*(1.0-ridgeBlend) + (drdn*ndy)*ridgeBlend
		}
		dSumX += ndx * amp
		dSumY += ndy * amp
		g2 := dSumX*dSumX + dSumY*dSumY
		damp := 1.0 / (1.0 + gradDamp*g2)
		sum += n * amp * damp
		norm += amp
		amp *= 0.50
		freq *= 2.02
		// Rotate & scale coordinates for next octave
		nx := (px*rotC - py*rotS) * 2.02
		ny := (px*rotS + py*rotC) * 2.02
		px, py = nx, ny
	}
	if norm <= 0 {
		return 0, 0, 0
	}
	return sum / norm, dSumX / norm, dSumY / norm
}

// FBM2D returns fractal Brownian motion in roughly [-1, 1].
func FBM2D(x, y float64, seed int64, octaves int) float64 {
	var sum, amp, norm float64
	amp = 1.0
	freq := 1.0
	for i := 0; i < octaves; i++ {
		sum += ValueNoise2D(x*freq, y*freq, seed+int64(i)*1013) * amp
		norm += amp
		amp *= 0.5
		freq *= 2.03
	}
	if norm == 0 {
		return 0
	}
	return sum / norm
}
