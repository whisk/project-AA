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
