package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
)

type zMacroBlock struct {
	id             int
	gx0, gx1       int // macro-grid col span [gx0..gx1] inclusive
	gy0, gy1       int // macro-grid row span [gy0..gy1] inclusive
	c0, c1         int // sketch cell col span [c0..c1] inclusive (in full-map coords)
	r0, r1         int // sketch cell row span [r0..r1] inclusive (in full-map coords)
	isHQ           bool
	hqPlayer       int // 0, 1, or -1
	isCenterPrize  bool
	twinID         int
	baseLevel      uint8
	markerC        int
	markerR        int
}

type zBlockAdj struct {
	a, b     int
	horiz    bool // true if shared border is horizontal (y = const), false if vertical (x = const)
	linePos  int  // shared sketch boundary coordinate (row of lower block or col of right block)
	segStart int  // inclusive start col (if horiz) or row (if vert)
	segEnd   int  // inclusive end col (if horiz) or row (if vert)
	gatePos  int  // chosen perpendicular crossing col (if horiz) or row (if vert)
	isPrimary bool
	useBridge bool
}

// generateZStyleSketch implements the Territories-First (Z-inspired) procedural sketch builder
// while retaining multi-terrace organic hills and curved two-tier roads, and supporting both
// strict symmetries (rot180, mirror-x, mirror-y), none, and hybrid (rot180 outer ring + 10-50%
// balanced asymmetric central prize compound).
func generateZStyleSketch(p GenerateParams) (*mapfmt.Sketch, error) {
	fullCols := p.Width / p.CellSize
	fullRows := p.Height / p.CellSize

	isHalfX := p.Symmetry == mapfmt.SymmetryMirrorX || p.Symmetry == mapfmt.SymmetryRot180
	isHalfY := p.Symmetry == mapfmt.SymmetryMirrorY
	isHybrid := p.Symmetry == mapfmt.SymmetryHybrid

	if isHalfX && fullCols%2 != 0 {
		return nil, fmt.Errorf("symmetry %s requires even columns (got %d)", p.Symmetry, fullCols)
	}
	if isHalfY && fullRows%2 != 0 {
		return nil, fmt.Errorf("symmetry %s requires even rows (got %d)", p.Symmetry, fullRows)
	}
	if isHybrid && (fullCols < 12 || fullRows < 12) {
		return nil, fmt.Errorf("symmetry hybrid requires at least 12x12 sketch cells (got %dx%d)", fullCols, fullRows)
	}

	// Deterministic splitmix64 RNG.
	rngState := uint64(p.Seed)*0x9e3779b97f4a7c15 ^ 0x6a09e667f3bcc909
	nextRand := func() float64 {
		rngState += 0x9e3779b97f4a7c15
		z := rngState
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z = z ^ (z >> 31)
		return float64(z>>11) / float64(uint64(1)<<53)
	}
	randInt := func(n int) int {
		if n <= 1 {
			return 0
		}
		return int(nextRand() * float64(n))
	}

	// Build on full map dimensions [fullCols x fullRows] first so all block borders, bridges,
	// cliffs, and hybrid center boundaries are crystal clear; extract authored half at the end
	// for mirror-x / mirror-y / rot180 so Sketch.Expand() stays 100% bit-exact!
	heights := make([]uint8, fullCols*fullRows)
	features := make([]byte, fullCols*fullRows)
	for i := range features {
		features[i] = '.'
	}

	symCell := func(c, r int) (int, int) {
		switch p.Symmetry {
		case mapfmt.SymmetryMirrorX:
			return fullCols - 1 - c, r
		case mapfmt.SymmetryMirrorY:
			return c, fullRows - 1 - r
		case mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
			return fullCols - 1 - c, fullRows - 1 - r
		default:
			return c, r
		}
	}

	// Determine hybrid asymmetric CenterBox [cc0..cc1-1] x [cr0..cr1-1] and distinct central zone count
	// (from 1 zone up to 50% of total zones) so the combined symmetry is unmistakable from the zone layout alone!
	maxCenterZones := maxInt(1, p.SectorCount/2)
	kCenterZones := 0
	centerFrac := p.CenterFraction
	var cc0, cc1, cr0, cr1 int
	if isHybrid {
		minCellDim := 4
		if p.CellSize <= 16 {
			minCellDim = 5
		}
		outerMargin := 5
		if p.CellSize <= 16 {
			outerMargin = 6
		}
		if p.CenterZones > 0 {
			kCenterZones = clampInt(p.CenterZones, 1, maxCenterZones)
		} else if centerFrac > 0 {
			f := clampFloat(centerFrac, 0.10, 0.50)
			kCenterZones = clampInt(int(math.Round(1.0+float64(maxCenterZones-1)*(f-0.10)/0.40)), 1, maxCenterZones)
		} else {
			kCenterZones = 1 + randInt(maxCenterZones) // 1 .. 50% of total zones!
		}

		var spanFrac float64
		if centerFrac > 0 {
			spanFrac = clampFloat(centerFrac, 0.16, 0.52)
		} else {
			t := 0.0
			if maxCenterZones > 1 {
				t = float64(kCenterZones-1) / float64(maxCenterZones-1)
			}
			spanFrac = clampFloat(0.24+0.26*t+(nextRand()-0.5)*0.03, 0.22, 0.50)
		}
		// Ensure CenterBox is large enough to comfortably fit kCenterZones distinct flag pads.
		minHalf := maxInt(3, (minCellDim+1)/2)
		if kCenterZones >= 2 {
			needArea := kCenterZones * minCellDim * minCellDim
			side := int(math.Ceil(math.Sqrt(float64(needArea))))
			if (side+1)/2 > minHalf {
				minHalf = (side + 1) / 2
			}
		}
		maxHalfC := maxInt(3, fullCols/2-outerMargin)
		maxHalfR := maxInt(3, fullRows/2-outerMargin)
		hw := clampInt(maxInt(minHalf, int(math.Round(float64(fullCols)*spanFrac*0.5))), 3, maxHalfC)
		hh := clampInt(maxInt(minHalf, int(math.Round(float64(fullRows)*spanFrac*0.5))), 3, maxHalfR)
		cc0 = fullCols/2 - hw
		cc1 = fullCols - cc0
		cr0 = fullRows/2 - hh
		cr1 = fullRows - cr0

		maxFit := maxInt(1, ((cc1-cc0)/minCellDim)*((cr1-cr0)/minCellDim))
		if kCenterZones > maxFit {
			kCenterZones = maxFit
		}
	}
	inCenterBox := func(c, r int) bool {
		return isHybrid && c >= cc0 && c < cc1 && r >= cr0 && r < cr1
	}

	// 1. Place HQ 0 randomly along the full map edge (and HQ 1 at the symmetric opposite edge).
	margin := 2
	if p.CellSize <= 16 {
		margin = 3
	}
	seamMargin := 2
	if p.CellSize <= 16 {
		seamMargin = 3
	}
	halfCols := fullCols / 2
	halfRows := fullRows / 2
	edgeDepth := maxInt(1, minInt(2, halfCols/8))
	if isHalfY {
		edgeDepth = maxInt(1, minInt(2, halfRows/8))
	}

	var hq0C, hq0R, hq1C, hq1R int
	switch p.Symmetry {
	case mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
		westMinR := margin
		westMaxR := maxInt(westMinR, fullRows-1-margin)
		westLen := westMaxR - westMinR + 1
		nsMinC := margin + 1
		nsMaxC := halfCols - 1 - maxInt(seamMargin, 2)
		nsLen := 0
		if nsMaxC >= nsMinC {
			nsLen = nsMaxC - nsMinC + 1
		}
		pick := randInt(maxInt(1, westLen+2*nsLen))
		switch {
		case pick < westLen:
			hq0C = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, halfCols-1-seamMargin))
			hq0R = westMinR + pick
		case pick < westLen+nsLen:
			hq0C = nsMinC + (pick - westLen)
			hq0R = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, fullRows/3))
		default:
			hq0C = nsMinC + (pick - westLen - nsLen)
			hq0R = clampInt(fullRows-1-margin-randInt(edgeDepth), maxInt(margin, (2*fullRows)/3), fullRows-1-margin)
		}
		if isHybrid && inCenterBox(hq0C, hq0R) {
			hq0C = margin
		}
		hq1C, hq1R = fullCols-1-hq0C, fullRows-1-hq0R
	case mapfmt.SymmetryMirrorX:
		minR, maxR := margin, maxInt(margin, fullRows-1-margin)
		hq0C = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, halfCols/3))
		hq0R = minR + randInt(maxR-minR+1)
		hq1C, hq1R = fullCols-1-hq0C, hq0R
	case mapfmt.SymmetryMirrorY:
		minC, maxC := margin, maxInt(margin, fullCols-1-margin)
		hq0C = minC + randInt(maxC-minC+1)
		hq0R = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, halfRows/3))
		hq1C, hq1R = hq0C, fullRows-1-hq0R
	default: // SymmetryNone (asymmetric Z-style corner/edge placement)
		westLen := maxInt(1, (fullRows-1-margin)-margin+1)
		northLen := maxInt(1, (fullCols-1-margin)-(margin+1)+1)
		pick := randInt(westLen + northLen)
		if pick < westLen {
			hq0C = clampInt(margin+randInt(edgeDepth), margin, fullCols/4)
			hq0R = margin + pick
		} else {
			hq0C = margin + 1 + (pick - westLen)
			hq0R = clampInt(margin+randInt(edgeDepth), margin, fullRows/4)
		}
		hq1C = clampInt(fullCols-1-hq0C+(randInt(3)-1), fullCols/2+2, fullCols-1-margin)
		hq1R = clampInt(fullRows-1-hq0R+(randInt(3)-1), margin, fullRows-1-margin)
	}

	// 2. Territories-First Macro-Grid + Merged 2x1 / 1x2 / 2x2 Blocks (Z style!).
	var blocks []zMacroBlock
	var xLines, yLines []int
	if isHybrid {
		blocks = buildHybridPinwheelBlocks(
			fullCols, fullRows, p.SectorCount, kCenterZones, p.CellSize,
			[2]int{hq0C, hq0R}, [2]int{hq1C, hq1R},
			cc0, cc1, cr0, cr1,
			nextRand, randInt,
		)
	} else {
		blocks, xLines, yLines = buildZMacroBlocks(
			fullCols, fullRows, p.SectorCount, p.Symmetry,
			[2]int{hq0C, hq0R}, [2]int{hq1C, hq1R},
			false, &cc0, &cc1, &cr0, &cr1,
			nextRand, randInt,
		)
	}

	// Map each sketch cell (c, r) to its owning macro territory block ID.
	cellBlock := make([]int, fullCols*fullRows)
	for i := range cellBlock {
		cellBlock[i] = -1
	}
	for bi := range blocks {
		b := &blocks[bi]
		for r := b.r0; r <= b.r1; r++ {
			for c := b.c0; c <= b.c1; c++ {
				cellBlock[r*fullCols+c] = b.id
			}
		}
	}

	// 3. Multi-Terrace Organic Topography Sculpted Around Territory Dividers!
	maxLvl := p.Terraces - 1
	scale := 1.0 / math.Max(10.0, float64(minInt(fullCols, fullRows))*0.44)
	warpScale := scale * 0.78
	warpStr := 2.6 + 2.2*p.Roughness
	seedOffX := (nextRand() - 0.5) * 200.0
	seedOffY := (nextRand() - 0.5) * 200.0
	archetype := randInt(3)
	curveSign := 1.0
	if nextRand() < 0.5 {
		curveSign = -1.0
	}
	phaseShift := (nextRand() - 0.5) * 1.4
	centerHighCitadel := nextRand() < 0.65 // in hybrid mode: elevated central citadel vs sunken arena

	evalOrganicField := func(c, r int, asym bool) float64 {
		sc, sr := c, r
		if !asym {
			switch p.Symmetry {
			case mapfmt.SymmetryMirrorX:
				if sc >= halfCols {
					sc = fullCols - 1 - sc
				}
			case mapfmt.SymmetryMirrorY:
				if sr >= halfRows {
					sr = fullRows - 1 - sr
				}
			case mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
				if sc >= halfCols {
					sc = fullCols - 1 - sc
					sr = fullRows - 1 - sr
				}
			}
		}
		offX, offY := seedOffX, seedOffY
		seedShift := int64(0)
		if asym {
			offX += 73.7
			offY -= 51.9
			seedShift = 4409
		}
		fx, fy := float64(sc)+offX, float64(sr)+offY
		wx := FBM2D(fx*warpScale, fy*warpScale, p.Seed+101+seedShift, 3) * warpStr
		wy := FBM2D(fx*warpScale+41.3, fy*warpScale-29.1, p.Seed+211+seedShift, 3) * warpStr
		n := FBM2D((fx+wx)*scale, (fy+wy)*scale, p.Seed+307+seedShift, 4)

		var u, v float64
		if isHalfY {
			u = clampFloat((float64(sr)+wy*0.6)/float64(maxInt(1, halfRows-1)), 0, 1)
			v = clampFloat((float64(sc)+wx*0.6)/float64(maxInt(1, fullCols-1)), 0, 1)
		} else {
			denomC := maxInt(1, halfCols-1)
			if p.Symmetry == mapfmt.SymmetryNone || asym {
				denomC = maxInt(1, fullCols-1)
			}
			u = clampFloat((float64(sc)+wx*0.6)/float64(denomC), 0, 1)
			v = clampFloat((float64(sr)+wy*0.6)/float64(maxInt(1, fullRows-1)), 0, 1)
		}

		var macro float64
		switch archetype {
		case 0:
			arcV := 0.50 + curveSign*0.09*math.Sin(u*math.Pi+phaseShift)
			crescent := smoothstep01(0.18, 0.44, math.Abs(v-arcV)) * 0.26
			valleyDip := math.Exp(-math.Pow((u-0.78)/0.26, 2)-math.Pow((v-arcV)/0.30, 2)) * 0.22
			macro = crescent - valleyDip
		case 1:
			mesa1 := math.Exp(-math.Pow((u-0.55)/0.25, 2)-math.Pow((v-0.24)/0.20, 2)) * 0.32
			mesa2 := math.Exp(-math.Pow((u-0.52)/0.25, 2)-math.Pow((v-0.76)/0.20, 2)) * 0.30
			basin := math.Exp(-math.Pow((u-0.84)/0.24, 2)) * 0.22
			macro = mesa1 + mesa2 - basin
		default:
			radial := math.Hypot((u-0.80)*0.95, (v-0.50)*1.20)
			macro = smoothstep01(0.26, 0.85, radial)*0.28 - 0.12
		}
		return clampFloat(0.36+0.44*n+macro, 0, 1)
	}

	rawField := make([]float64, fullCols*fullRows)
	for r := 0; r < fullRows; r++ {
		for c := 0; c < fullCols; c++ {
			vSym := evalOrganicField(c, r, false)
			val := vSym
			if inCenterBox(c, r) {
				vAsym := evalOrganicField(c, r, true)
				if centerHighCitadel {
					vAsym = clampFloat(vAsym+0.22, 0, 1)
				} else {
					vAsym = clampFloat(vAsym-0.14, 0, 1)
				}
				// Smooth blend near CenterBox rim, strongly asymmetric inside!
				dRim := minInt(minInt(c-cc0, cc1-1-c), minInt(r-cr0, cr1-1-r))
				blend := clampFloat(float64(dRim+1)/2.5, 0.45, 1.0)
				val = vSym*(1.0-blend) + vAsym*blend
			}
			rawField[r*fullCols+c] = val
		}
	}

	// Compute a characteristic base terrace level per territory block so cliff steps naturally
	// align with territory borders, while retaining organic sub-terraces inside large blocks!
	for bi := range blocks {
		b := &blocks[bi]
		sum := 0.0
		cnt := 0
		for r := b.r0; r <= b.r1; r++ {
			for c := b.c0; c <= b.c1; c++ {
				sum += rawField[r*fullCols+c]
				cnt++
			}
		}
		mean := sum / float64(maxInt(1, cnt))
		lvl := clampInt(int(math.Floor(mean*float64(p.Terraces))), 0, maxLvl)
		if b.isHQ {
			lvl = maxInt(minInt(2, maxLvl), lvl)
		}
		if b.isCenterPrize && maxLvl >= 2 {
			if centerHighCitadel {
				lvl = maxInt(2, lvl)
			} else {
				lvl = minInt(1, lvl)
			}
		}
		b.baseLevel = uint8(lvl)
	}
	// Enforce twin block baseLevel equality on symmetric outer blocks.
	for bi := range blocks {
		b := &blocks[bi]
		if !b.isCenterPrize && b.twinID >= 0 && b.twinID < bi {
			b.baseLevel = blocks[b.twinID].baseLevel
		}
	}

	for r := 0; r < fullRows; r++ {
		for c := 0; c < fullCols; c++ {
			idx := r*fullCols + c
			bid := cellBlock[idx]
			if bid < 0 {
				continue
			}
			b := &blocks[bid]
			// Within 1 cell of a block border, lock to the block's baseLevel so terrace cliffs
			// sit crisp and tight right on the rectilinear territory borders! Inside block interiors,
			// allow multi-terrace organic relief (+-1 level).
			onRim := c <= b.c0+1 || c >= b.c1-1 || r <= b.r0+1 || r >= b.r1-1
			if onRim {
				heights[idx] = b.baseLevel
			} else {
				fLvl := clampInt(int(math.Floor(rawField[idx]*float64(p.Terraces))), 0, maxLvl)
				diff := clampInt(fLvl-int(b.baseLevel), -1, 1)
				heights[idx] = uint8(clampInt(int(b.baseLevel)+diff, 0, maxLvl))
			}
		}
	}

	// Enforce strict symmetry outside CenterBox before sculpting border moats & gates.
	enforceOuterSym := func() {
		if p.Symmetry == mapfmt.SymmetryNone {
			return
		}
		for r := 0; r < fullRows; r++ {
			for c := 0; c < fullCols; c++ {
				if inCenterBox(c, r) {
					continue
				}
				sc, sr := symCell(c, r)
				if inCenterBox(sc, sr) {
					continue
				}
				if r*fullCols+c < sr*fullCols+sc {
					heights[sr*fullCols+sc] = heights[r*fullCols+c]
					features[sr*fullCols+sc] = features[r*fullCols+c]
				}
			}
		}
	}
	enforceOuterSym()

	// Cap adjacent terrace jumps to <= 2 levels everywhere so ramps remain smooth and clean.
	for pass := 0; pass < 3; pass++ {
		for r := 0; r < fullRows; r++ {
			for c := 0; c < fullCols; c++ {
				h0 := int(heights[r*fullCols+c])
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nc, nr := c+d[0], r+d[1]
					if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
						hn := int(heights[nr*fullCols+nc])
						if h0-hn > 2 {
							heights[r*fullCols+c] = uint8(hn + 2)
							h0 = hn + 2
						}
					}
				}
			}
		}
		enforceOuterSym()
	}

	// 4. Build Territory Adjacency Graph & Designate Perpendicular Border Crossing Gates!
	adjs := collectZBlockAdjacencies(blocks, xLines, yLines, fullCols, fullRows, p.Symmetry, inCenterBox, randInt)

	// Gate keep-dry mask so border water moats & cliff walls always leave wide XL road passes at gates!
	gateDryMask := make([]bool, fullCols*fullRows)
	gateRad := 2
	if p.CellSize <= 16 {
		gateRad = 3
	}
	markGateDry := func(gc, gr, rad int) {
		for dr := -rad; dr <= rad; dr++ {
			for dc := -rad; dc <= rad; dc++ {
				nc, nr := gc+dc, gr+dr
				if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
					gateDryMask[nr*fullCols+nc] = true
				}
			}
		}
	}
	for i := range adjs {
		a := &adjs[i]
		if !a.isPrimary {
			continue
		}
		if a.horiz {
			markGateDry(a.gatePos, a.linePos, gateRad)
		} else {
			markGateDry(a.linePos, a.gatePos, gateRad)
		}
	}

	// 5. Carve Z-Style Water/Lava Moats & Corner Bays Along Territory Borders (plus organic Asymmetric Center Moat)!
	hazardChar := byte('~')
	if p.Biome == "volcanic" {
		hazardChar = 'L'
	}
	if p.WaterCoverage > 0.01 {
		carveZBorderMoatsAndBays(
			heights, features, gateDryMask, blocks, adjs,
			fullCols, fullRows, p, hazardChar, margin,
			inCenterBox, cc0, cc1, cr0, cr1,
			symCell, enforceOuterSym, nextRand, randInt,
		)
	}

	// 6. Place HQs, Territory Flags, Factories, Abandoned Vehicles, and Hybrid Central Prize!
	padRad := 1
	flattenPadSketch := func(cx, cy, rad int, targetH uint8) {
		for dr := -rad; dr <= rad; dr++ {
			for dc := -rad; dc <= rad; dc++ {
				nc, nr := cx+dc, cy+dr
				if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
					heights[nr*fullCols+nc] = targetH
					if features[nr*fullCols+nc] == '~' || features[nr*fullCols+nc] == 'L' || features[nr*fullCols+nc] == 'D' || features[nr*fullCols+nc] == 'B' {
						features[nr*fullCols+nc] = '.'
					}
				}
			}
		}
		clearR := rad + 1
		if p.CellSize <= 16 {
			clearR = rad + 2
		}
		for dr := -clearR; dr <= clearR; dr++ {
			for dc := -clearR; dc <= clearR; dc++ {
				nc, nr := cx+dc, cy+dr
				if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
					f := features[nr*fullCols+nc]
					if f == '~' || f == 'L' || f == 'D' || f == 'B' {
						features[nr*fullCols+nc] = '.'
					}
				}
			}
		}
	}

	var markers []mapfmt.SketchMarker

	// Finalize HQs
	hqH := maxUint8(minUint8(2, uint8(maxLvl)), heights[hq0R*fullCols+hq0C])
	flattenPadSketch(hq0C, hq0R, padRad+1, hqH)
	flattenPadSketch(hq1C, hq1R, padRad+1, hqH)
	for bi := range blocks {
		if blocks[bi].hqPlayer == 0 {
			blocks[bi].markerC, blocks[bi].markerR = hq0C, hq0R
		} else if blocks[bi].hqPlayer == 1 {
			blocks[bi].markerC, blocks[bi].markerR = hq1C, hq1R
		}
	}
	markers = append(markers,
		mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hq0C, Row: hq0R},
		mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hq1C, Row: hq1R},
	)

	// Place 1 Flag near the dry interior center of every non-HQ territory block!
	var flagBlockIDs []int
	var prizeBlockIDs []int
	placedBlock := make([]bool, len(blocks))
	for bi := range blocks {
		if blocks[bi].isHQ {
			placedBlock[bi] = true
		}
	}

	pickBlockFlagCell := func(b *zMacroBlock, balanceToHQs bool) (int, int) {
		inM := 1
		if b.c1-b.c0 >= 5 {
			inM = 2
		}
		cMin := maxInt(margin, b.c0+inM)
		cMax := minInt(fullCols-1-margin, b.c1-inM)
		if cMin > cMax {
			cMin = clampInt((b.c0+b.c1)/2, margin, fullCols-1-margin)
			cMax = cMin
		}
		rMin := maxInt(margin, b.r0+inM)
		rMax := minInt(fullRows-1-margin, b.r1-inM)
		if rMin > rMax {
			rMin = clampInt((b.r0+b.r1)/2, margin, fullRows-1-margin)
			rMax = rMin
		}
		if isHalfX && b.c1 < halfCols {
			cMax = minInt(cMax, halfCols-seamMargin)
			if cMin > cMax {
				cMin = maxInt(margin, cMax)
			}
		}
		if isHalfY && b.r1 < halfRows {
			rMax = minInt(rMax, halfRows-seamMargin)
			if rMin > rMax {
				rMin = maxInt(margin, rMax)
			}
		}

		midC := 0.5 * float64(b.c0+b.c1)
		midR := 0.5 * float64(b.r0+b.r1)
		bestC, bestR := -1, -1
		bestScore := -1e9

		for pass := 0; pass < 2 && bestC < 0; pass++ {
			loC, hiC, loR, hiR := cMin, cMax, rMin, rMax
			if pass == 1 {
				loC = maxInt(margin, b.c0)
				hiC = minInt(fullCols-1-margin, b.c1)
				loR = maxInt(margin, b.r0)
				hiR = minInt(fullRows-1-margin, b.r1)
			}
			for r := loR; r <= hiR; r++ {
				for c := loC; c <= hiC; c++ {
					f := features[r*fullCols+c]
					if f == '~' || f == 'L' || f == 'D' || f == 'B' {
						continue
					}
					nearHaz := false
					for dr := -1; dr <= 1; dr++ {
						for dc := -1; dc <= 1; dc++ {
							nc, nr := c+dc, r+dr
							if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
								nf := features[nr*fullCols+nc]
								if nf == '~' || nf == 'L' {
									nearHaz = true
								}
							}
						}
					}
					sc := -0.65 * math.Hypot(float64(c)-midC, float64(r)-midR)
					if nearHaz {
						sc -= 4.0
					}
					if balanceToHQs {
						// Penalize any distance asymmetry between HQ 0 and HQ 1 so central prize flags are fair!
						d0 := math.Hypot(float64(c-hq0C), float64(r-hq0R))
						d1 := math.Hypot(float64(c-hq1C), float64(r-hq1R))
						sc -= 1.8 * math.Abs(d0-d1)
						// Slight off-center offset encouragement so hybrid center isn't trivially exact (fullCols/2, fullRows/2)
						if c == halfCols && r == halfRows {
							sc -= 0.8
						}
					}
					sc += nextRand() * 0.35
					if sc > bestScore {
						bestScore = sc
						bestC, bestR = c, r
					}
				}
			}
		}
		if bestC < 0 {
			bestC = clampInt((b.c0+b.c1)/2, margin, fullCols-1-margin)
			bestR = clampInt((b.r0+b.r1)/2, margin, fullRows-1-margin)
		}
		return bestC, bestR
	}

	for bi := range blocks {
		if placedBlock[bi] {
			continue
		}
		b := &blocks[bi]
		if b.isCenterPrize {
			fc, fr := pickBlockFlagCell(b, true)
			b.markerC, b.markerR = fc, fr
			flattenPadSketch(fc, fr, padRad, b.baseLevel)
			placedBlock[bi] = true
			flagBlockIDs = append(flagBlockIDs, bi)
			prizeBlockIDs = append(prizeBlockIDs, bi)
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFlag, Col: fc, Row: fr})
			continue
		}
		fc, fr := pickBlockFlagCell(b, false)
		b.markerC, b.markerR = fc, fr
		flattenPadSketch(fc, fr, padRad, b.baseLevel)
		placedBlock[bi] = true
		flagBlockIDs = append(flagBlockIDs, bi)
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFlag, Col: fc, Row: fr})

		if p.Symmetry != mapfmt.SymmetryNone && b.twinID >= 0 && b.twinID != bi && !placedBlock[b.twinID] {
			tb := &blocks[b.twinID]
			tc, tr := symCell(fc, fr)
			tb.markerC, tb.markerR = tc, tr
			flattenPadSketch(tc, tr, padRad, tb.baseLevel)
			placedBlock[b.twinID] = true
			flagBlockIDs = append(flagBlockIDs, b.twinID)
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFlag, Col: tc, Row: tr})
		}
	}

	// 7. Place Factories (including the Contested Central Prize Factory in hybrid mode!).
	var facCells [][2]int
	var facBlockOwners []int
	tryPlaceFactoryInBlock := func(bi int, subtype string, balanceHQs bool) ([2]int, bool) {
		b := &blocks[bi]
		flC, flR := b.markerC, b.markerR
		off := 2
		cands := [8][2]int{
			{off, 0}, {-off, 0}, {0, off}, {0, -off},
			{1, 1}, {-1, 1}, {1, -1}, {-1, -1},
		}
		bestPt := [2]int{-1, -1}
		bestSc := -1e9
		for _, d := range cands {
			nc, nr := flC+d[0], flR+d[1]
			if nc < margin || nc > fullCols-1-margin || nr < margin || nr > fullRows-1-margin {
				continue
			}
			if isHalfX && b.c1 < halfCols && nc > halfCols-seamMargin {
				continue
			}
			if isHalfY && b.r1 < halfRows && nr > halfRows-seamMargin {
				continue
			}
			// Keep factory inside the same territory block (or within 1 cell of its interior) and closer to fl than any other flag/HQ!
			if nc < b.c0 || nc > b.c1 || nr < b.r0 || nr > b.r1 {
				continue
			}
			dSelf := math.Hypot(float64(nc-flC), float64(nr-flR))
			closest := true
			for oj := range blocks {
				if oj == bi {
					continue
				}
				if math.Hypot(float64(nc-blocks[oj].markerC), float64(nr-blocks[oj].markerR)) <= dSelf+0.9 {
					closest = false
					break
				}
			}
			if !closest {
				continue
			}
			sc := -0.3 * math.Hypot(float64(nc)-0.5*float64(b.c0+b.c1), float64(nr)-0.5*float64(b.r0+b.r1))
			if features[nr*fullCols+nc] == '~' || features[nr*fullCols+nc] == 'L' {
				sc -= 3.0
			}
			if balanceHQs {
				d0 := math.Hypot(float64(nc-hq0C), float64(nr-hq0R))
				d1 := math.Hypot(float64(nc-hq1C), float64(nr-hq1R))
				sc -= 2.0 * math.Abs(d0-d1)
			}
			if sc > bestSc {
				bestSc = sc
				bestPt = [2]int{nc, nr}
			}
		}
		if bestPt[0] < 0 {
			return bestPt, false
		}
		flattenPadSketch(bestPt[0], bestPt[1], padRad, heights[flR*fullCols+flC])
		facCells = append(facCells, bestPt)
		facBlockOwners = append(facBlockOwners, bi)
		markers = append(markers, mapfmt.SketchMarker{
			Kind:    mapfmt.MarkerFactory,
			Subtype: subtype,
			Col:     bestPt[0],
			Row:     bestPt[1],
		})
		return bestPt, true
	}

	targetFac := p.FactoryCount
	usedForFac := make([]bool, len(blocks))

	// In hybrid mode, put a contested Prize Factory right inside the Central Prize block first!
	if isHybrid && len(prizeBlockIDs) > 0 && targetFac >= 1 {
		pbi := prizeBlockIDs[0]
		prizeSub := ""
		if nextRand() < 0.35 {
			prizeSub = "robot"
		}
		if _, ok := tryPlaceFactoryInBlock(pbi, prizeSub, true); ok {
			usedForFac[pbi] = true
		}
	}

	// Place remaining factories symmetrically across well-spaced outer flag blocks.
	pairIndex := 0
	for len(facCells) < targetFac {
		needTwin := p.Symmetry != mapfmt.SymmetryNone && len(facCells)+2 <= targetFac
		bestBI := -1
		bestSpread := -1e9
		for _, bi := range flagBlockIDs {
			b := &blocks[bi]
			if usedForFac[bi] {
				continue
			}
			if b.isCenterPrize && needTwin {
				continue
			}
			if !b.isCenterPrize && p.Symmetry != mapfmt.SymmetryNone {
				if b.twinID < 0 || b.twinID == bi || usedForFac[b.twinID] {
					continue
				}
				if len(facCells)+2 > targetFac {
					continue
				}
				// Canonical half selection
				if isHalfX && b.c0 >= halfCols {
					continue
				}
				if isHalfY && b.r0 >= halfRows {
					continue
				}
				if isHybrid && bi > b.twinID {
					continue
				}
			}
			dHQ := math.Min(
				math.Hypot(float64(b.markerC-hq0C), float64(b.markerR-hq0R)),
				math.Hypot(float64(b.markerC-hq1C), float64(b.markerR-hq1R)),
			)
			minFacD := dHQ
			for _, fc := range facCells {
				if d := math.Hypot(float64(b.markerC-fc[0]), float64(b.markerR-fc[1])); d < minFacD {
					minFacD = d
				}
			}
			sc := minFacD + 0.35*dHQ + nextRand()*0.4
			if sc > bestSpread {
				bestSpread = sc
				bestBI = bi
			}
		}
		if bestBI < 0 {
			break
		}
		usedForFac[bestBI] = true
		sub := ""
		if targetFac >= 4 && pairIndex%2 == 1 {
			sub = "robot"
		}
		pairIndex++
		if pt, ok := tryPlaceFactoryInBlock(bestBI, sub, false); ok {
			b := &blocks[bestBI]
			if !b.isCenterPrize && p.Symmetry != mapfmt.SymmetryNone && b.twinID >= 0 && b.twinID != bestBI {
				usedForFac[b.twinID] = true
				tc, tr := symCell(pt[0], pt[1])
				tb := &blocks[b.twinID]
				flattenPadSketch(tc, tr, padRad, heights[tb.markerR*fullCols+tb.markerC])
				facCells = append(facCells, [2]int{tc, tr})
				facBlockOwners = append(facBlockOwners, b.twinID)
				markers = append(markers, mapfmt.SketchMarker{
					Kind:    mapfmt.MarkerFactory,
					Subtype: sub,
					Col:     tc,
					Row:     tr,
				})
			}
		}
	}

	// 8. Place Abandoned Vehicles (with High-Tier Central Prize Vehicles in hybrid mode!).
	var vehCells [][2]int
	tooCloseToMarker := func(c, r int, minDist float64) bool {
		for _, m := range markers {
			if math.Hypot(float64(c-m.Col), float64(r-m.Row)) < minDist {
				return true
			}
		}
		return false
	}

	if isHybrid {
		prizeUnits := []string{"heavy_tank", "missile_launcher", "long_range_artillery"}
		prizeCount := 1
		if (cc1-cc0)*(cr1-cr0) >= 64 && p.VehicleCount >= 4 {
			prizeCount = 2
		}
		pStart := randInt(len(prizeUnits))
		for pi := 0; pi < prizeCount; pi++ {
			bestC, bestR := -1, -1
			bestSc := -1e9
			for r := maxInt(margin, cr0+1); r < minInt(fullRows-margin, cr1-1); r++ {
				for c := maxInt(margin, cc0+1); c < minInt(fullCols-margin, cc1-1); c++ {
					f := features[r*fullCols+c]
					if f == '~' || f == 'L' || f == 'D' || f == 'B' || tooCloseToMarker(c, r, 2.4) {
						continue
					}
					d0 := math.Hypot(float64(c-hq0C), float64(r-hq0R))
					d1 := math.Hypot(float64(c-hq1C), float64(r-hq1R))
					sc := -2.2*math.Abs(d0-d1) + nextRand()*0.8
					if sc > bestSc {
						bestSc = sc
						bestC, bestR = c, r
					}
				}
			}
			if bestC >= 0 {
				flattenPadSketch(bestC, bestR, padRad, heights[bestR*fullCols+bestC])
				vehCells = append(vehCells, [2]int{bestC, bestR})
				markers = append(markers, mapfmt.SketchMarker{
					Kind:    mapfmt.MarkerVehicle,
					Subtype: prizeUnits[(pStart+pi)%len(prizeUnits)],
					Col:     bestC,
					Row:     bestR,
				})
			}
		}
	}

	vehTypes := []string{"scout_buggy", "light_tank", "medium_tank", "artillery"}
	if p.Preset == "large" || p.Preset == "huge" {
		vehTypes = append(vehTypes, "heavy_tank")
	}
	vIdx0 := randInt(len(vehTypes))
	for len(vehCells) < p.VehicleCount {
		needSymPair := p.Symmetry != mapfmt.SymmetryNone && len(vehCells)+2 <= p.VehicleCount
		if p.Symmetry != mapfmt.SymmetryNone && !isHybrid && len(vehCells)+2 > p.VehicleCount {
			break
		}
		bestC, bestR := -1, -1
		bestSc := -1e9
		for trial := 0; trial < 80; trial++ {
			maxC := fullCols - 1 - margin
			maxR := fullRows - 1 - margin
			if isHalfX {
				maxC = halfCols - seamMargin
			} else if isHalfY {
				maxR = halfRows - seamMargin
			}
			c := margin + randInt(maxInt(1, maxC-margin+1))
			r := margin + randInt(maxInt(1, maxR-margin+1))
			if isHybrid && needSymPair && inCenterBox(c, r) {
				continue
			}
			if isHybrid && !needSymPair && !inCenterBox(c, r) {
				continue
			}
			f := features[r*fullCols+c]
			if f == '~' || f == 'L' || f == 'D' || f == 'B' || tooCloseToMarker(c, r, 3.2) {
				continue
			}
			if needSymPair {
				tc, tr := symCell(c, r)
				if math.Hypot(float64(c-tc), float64(r-tr)) < 3.5 || tooCloseToMarker(tc, tr, 3.2) {
					continue
				}
			}
			sc := math.Min(
				math.Hypot(float64(c-hq0C), float64(r-hq0R)),
				math.Hypot(float64(c-hq1C), float64(r-hq1R)),
			) + nextRand()*1.5
			if sc > bestSc {
				bestSc = sc
				bestC, bestR = c, r
			}
		}
		if bestC < 0 {
			break
		}
		uType := vehTypes[(vIdx0+len(vehCells))%len(vehTypes)]
		flattenPadSketch(bestC, bestR, padRad, heights[bestR*fullCols+bestC])
		vehCells = append(vehCells, [2]int{bestC, bestR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerVehicle, Subtype: uType, Col: bestC, Row: bestR})
		if needSymPair {
			tc, tr := symCell(bestC, bestR)
			flattenPadSketch(tc, tr, padRad, heights[tr*fullCols+tc])
			vehCells = append(vehCells, [2]int{tc, tr})
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerVehicle, Subtype: uType, Col: tc, Row: tr})
		}
	}

	// 9. Route Curved Organic Two-Tier Road Network ('=' & 'd') Across Perpendicular Border Gates!
	backboneMask := make([]bool, fullCols*fullRows)
	isMarkerCell := make([]bool, fullCols*fullRows)
	isMarkerPad := make([]bool, fullCols*fullRows)
	for _, m := range markers {
		flattenPadSketch(m.Col, m.Row, padRad, heights[m.Row*fullCols+m.Col])
		isMarkerCell[m.Row*fullCols+m.Col] = true
		backboneMask[m.Row*fullCols+m.Col] = true
		for dr := -1; dr <= 1; dr++ {
			for dc := -1; dc <= 1; dc++ {
				nc, nr := m.Col+dc, m.Row+dr
				if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
					isMarkerPad[nr*fullCols+nc] = true
				}
			}
		}
	}

	carveZRoadNetwork(
		heights, features, backboneMask, isMarkerCell, isMarkerPad,
		blocks, adjs, facCells, facBlockOwners, vehCells,
		fullCols, fullRows, margin, p,
		inCenterBox, symCell, enforceOuterSym,
	)

	// Re-assert flat marker pads and cap any dry cliff steps adjacent to marker pads or roads
	// so XL units (radius 5.5) NEVER hit a pinched corridor on small (16u) or multi-terrace maps!
	for _, m := range markers {
		flattenPadSketch(m.Col, m.Row, padRad, heights[m.Row*fullCols+m.Col])
	}
	ensureXLBackboneClearance(heights, features, backboneMask, isMarkerPad, fullCols, fullRows, p.CellSize <= 16)
	enforceOuterSym()

	// 10. Populate Z-style Tactical Landmarks (Central Prize Ruins/Plaza, Chokepoint Walls & Traps,
	// Forest Belts, Wetlands, Scorched Margins, Rocks/Boulders, and Multi-Terrace Rolling Hills 'h').
	populateZLandmarksAndBiomes(
		heights, features, backboneMask, isMarkerCell,
		fullCols, fullRows, maxLvl, scale, seedOffX, seedOffY, p,
		isHybrid, inCenterBox, cc0, cc1, cr0, cr1,
		symCell, enforceOuterSym, nextRand, randInt,
	)

	// 11. Convert to authored half-sketch for mirror-x / mirror-y / rot180 (so Sketch.Expand() works
	// bit-identically), or return full sketch directly for hybrid / none!
	outCols, outRows := fullCols, fullRows
	if isHalfX {
		outCols = halfCols
	} else if isHalfY {
		outRows = halfRows
	}

	outH := make([]uint8, outCols*outRows)
	outF := make([]byte, outCols*outRows)
	for r := 0; r < outRows; r++ {
		for c := 0; c < outCols; c++ {
			outH[r*outCols+c] = heights[r*fullCols+c]
			outF[r*outCols+c] = features[r*fullCols+c]
		}
	}

	var outMarkers []mapfmt.SketchMarker
	for _, m := range markers {
		if m.Col < outCols && m.Row < outRows {
			outMarkers = append(outMarkers, m)
		}
	}
	sort.Slice(outMarkers, func(i, j int) bool {
		if outMarkers[i].Kind != outMarkers[j].Kind {
			return outMarkers[i].Kind < outMarkers[j].Kind
		}
		if outMarkers[i].Col != outMarkers[j].Col {
			return outMarkers[i].Col < outMarkers[j].Col
		}
		return outMarkers[i].Row < outMarkers[j].Row
	})

	var outCenterBox [4]int
	if isHybrid {
		outCenterBox = [4]int{cc0, cr0, cc1, cr1}
	}

	return &mapfmt.Sketch{
		Width:     p.Width,
		Height:    p.Height,
		CellSize:  p.CellSize,
		Biome:     p.Biome,
		Symmetry:  p.Symmetry,
		CenterBox: outCenterBox,
		Cols:      outCols,
		Rows:      outRows,
		Heights:   outH,
		Features:  outF,
		Markers:   outMarkers,
		Rules: &mapfmt.MapRules{
			WinConditions: []mapfmt.WinConditionSpec{
				{Mode: mapfmt.WinHQDestroy},
				{Mode: mapfmt.WinDomination, HoldSec: 60},
			},
		},
	}, nil
}

func buildZMacroBlocks(
	fullCols, fullRows, targetSectors int,
	sym mapfmt.Symmetry,
	hq0, hq1 [2]int,
	isHybrid bool,
	cc0, cc1, cr0, cr1 *int,
	nextRand func() float64,
	randInt func(int) int,
) ([]zMacroBlock, []int, []int) {
	isHalfX := sym == mapfmt.SymmetryMirrorX || sym == mapfmt.SymmetryRot180
	isHalfY := sym == mapfmt.SymmetryMirrorY

	// Pick macro-grid dimensions slightly larger than targetSectors so 1..3 merged 2x1/1x2/2x2
	// rectangular blocks appear naturally (just like Z maps!), while keeping exact half-seams when needed.
	bestGC, bestGR := 4, 3
	bestCost := 1e9
	wantCells := targetSectors + maxInt(2, targetSectors/4)
	for gc := 2; gc <= 8; gc++ {
		if isHalfX && gc%2 != 0 {
			continue
		}
		if fullCols/gc < 5 {
			continue
		}
		for gr := 2; gr <= 8; gr++ {
			if isHalfY && gr%2 != 0 {
				continue
			}
			if fullRows/gr < 5 {
				continue
			}
			tot := gc * gr
			if tot < targetSectors {
				continue
			}
			if (isHalfX || isHalfY) && (tot-targetSectors)%2 != 0 {
				continue
			}
			cw := float64(fullCols) / float64(gc)
			ch := float64(fullRows) / float64(gr)
			aspect := math.Abs(math.Log(cw / ch))
			diff := math.Abs(float64(tot - wantCells))
			cost := diff*1.2 + aspect*3.5
			if cost < bestCost {
				bestCost = cost
				bestGC, bestGR = gc, gr
			}
		}
	}

	// Build shared rectilinear grid lines xLines[0..bestGC], yLines[0..bestGR] with subtle +-1 jitter.
	xLines := make([]int, bestGC+1)
	yLines := make([]int, bestGR+1)
	for i := 0; i <= bestGC; i++ {
		xLines[i] = int(math.Round(float64(fullCols) * float64(i) / float64(bestGC)))
	}
	for j := 0; j <= bestGR; j++ {
		yLines[j] = int(math.Round(float64(fullRows) * float64(j) / float64(bestGR)))
	}
	if isHalfX {
		xLines[bestGC/2] = fullCols / 2
	}
	if isHalfY {
		yLines[bestGR/2] = fullRows / 2
	}

	// Subtle symmetric +-1 cell line jitter so rectangular blocks have natural variety while 4-way '+' corners stay exact.
	if fullCols/bestGC >= 7 {
		limit := bestGC - 1
		if isHalfX || sym == mapfmt.SymmetryRot180 || isHybrid {
			limit = (bestGC - 1) / 2
		}
		for i := 1; i <= limit; i++ {
			if isHalfX && i == bestGC/2 {
				continue
			}
			jit := randInt(3) - 1
			xLines[i] += jit
			if isHalfX || sym == mapfmt.SymmetryRot180 || isHybrid {
				mi := bestGC - i
				if mi != i {
					xLines[mi] = fullCols - xLines[i]
				}
			}
		}
	}
	if fullRows/bestGR >= 7 {
		limit := bestGR - 1
		if isHalfY || sym == mapfmt.SymmetryRot180 || isHybrid {
			limit = (bestGR - 1) / 2
		}
		for j := 1; j <= limit; j++ {
			if isHalfY && j == bestGR/2 {
				continue
			}
			jit := randInt(3) - 1
			yLines[j] += jit
			if isHalfY || sym == mapfmt.SymmetryRot180 || isHybrid {
				mj := bestGR - j
				if mj != j {
					yLines[mj] = fullRows - yLines[j]
				}
			}
		}
	}

	// Snap hybrid CenterBox to macro-grid lines if close so prize territory borders align cleanly!
	if isHybrid {
		for _, xl := range xLines[1:bestGC] {
			if xl >= 3 && xl <= fullCols/2-2 && absInt(xl-*cc0) <= 2 {
				*cc0 = xl
				*cc1 = fullCols - xl
				break
			}
		}
		for _, yl := range yLines[1:bestGR] {
			if yl >= 3 && yl <= fullRows/2-2 && absInt(yl-*cr0) <= 2 {
				*cr0 = yl
				*cr1 = fullRows - yl
				break
			}
		}
	}

	// Macro-cell ownership table [bestGR * bestGC] -> group ID
	owner := make([]int, bestGC*bestGR)
	for i := range owner {
		owner[i] = i
	}
	macroTwin := func(gx, gy int) (int, int) {
		switch sym {
		case mapfmt.SymmetryMirrorX:
			return bestGC - 1 - gx, gy
		case mapfmt.SymmetryMirrorY:
			return gx, bestGR - 1 - gy
		case mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
			return bestGC - 1 - gx, bestGR - 1 - gy
		default:
			return gx, gy
		}
	}
	inCenterMacro := func(gx, gy int) bool {
		if !isHybrid {
			return false
		}
		mx := (xLines[gx] + xLines[gx+1]) / 2
		my := (yLines[gy] + yLines[gy+1]) / 2
		return mx >= *cc0 && mx < *cc1 && my >= *cr0 && my < *cr1
	}

	findMacroContaining := func(c, r int) (int, int) {
		gx, gy := 0, 0
		for i := 0; i < bestGC; i++ {
			if c >= xLines[i] && c < xLines[i+1] {
				gx = i
				break
			}
		}
		for j := 0; j < bestGR; j++ {
			if r >= yLines[j] && r < yLines[j+1] {
				gy = j
				break
			}
		}
		return gx, gy
	}
	hq0GX, hq0GY := findMacroContaining(hq0[0], hq0[1])
	hq1GX, hq1GY := findMacroContaining(hq1[0], hq1[1])

	curCount := bestGC * bestGR

	// Helper merging two rectangular groups if their union forms an exact axis-aligned rectangle (2x1, 1x2, or 2x2)
	// without merging HQ 0 and HQ 1 together or crossing a strict half-sketch seam!
	tryMergeRect := func(gA, gB int) bool {
		if gA == gB {
			return false
		}
		hq0Grp := owner[hq0GY*bestGC+hq0GX]
		hq1Grp := owner[hq1GY*bestGC+hq1GX]
		if (gA == hq0Grp && gB == hq1Grp) || (gA == hq1Grp && gB == hq0Grp) {
			return false
		}
		minX, maxX := bestGC, -1
		minY, maxY := bestGR, -1
		cnt := 0
		for gy := 0; gy < bestGR; gy++ {
			for gx := 0; gx < bestGC; gx++ {
				o := owner[gy*bestGC+gx]
				if o == gA || o == gB {
					cnt++
					if gx < minX {
						minX = gx
					}
					if gx > maxX {
						maxX = gx
					}
					if gy < minY {
						minY = gy
					}
					if gy > maxY {
						maxY = gy
					}
				}
			}
		}
		wRect := maxX - minX + 1
		hRect := maxY - minY + 1
		if wRect*hRect != cnt || wRect > 2 || hRect > 2 {
			return false
		}
		if isHalfX && minX < bestGC/2 && maxX >= bestGC/2 {
			return false
		}
		if isHalfY && minY < bestGR/2 && maxY >= bestGR/2 {
			return false
		}
		for i := range owner {
			if owner[i] == gB {
				owner[i] = gA
			}
		}
		curCount--
		return true
	}

	// A. In hybrid mode, merge 2 (or 4) central macro-cells into an asymmetric Central Prize Citadel first!
	if isHybrid && curCount > targetSectors {
		var centerCells [][2]int
		for gy := 0; gy < bestGR; gy++ {
			for gx := 0; gx < bestGC; gx++ {
				if inCenterMacro(gx, gy) {
					centerCells = append(centerCells, [2]int{gx, gy})
				}
			}
		}
		// Pick an asymmetric merge direction (horizontal vs vertical) inside CenterBox!
		preferHoriz := nextRand() < 0.5
		dirs := [2][2]int{{1, 0}, {0, 1}}
		if !preferHoriz {
			dirs = [2][2]int{{0, 1}, {1, 0}}
		}
		for _, cc := range centerCells {
			if curCount <= targetSectors {
				break
			}
			for _, d := range dirs {
				nx, ny := cc[0]+d[0], cc[1]+d[1]
				if nx < bestGC && ny < bestGR && inCenterMacro(nx, ny) {
					gA := owner[cc[1]*bestGC+cc[0]]
					gB := owner[ny*bestGC+nx]
					if tryMergeRect(gA, gB) {
						break
					}
				}
			}
		}
	}

	// B. Merge HQ 0 (and twin HQ 1) with an adjacent perimeter cell into a Z-style 2x1 / 1x2 Fort compound if room!
	if curCount-2 >= targetSectors || (sym == mapfmt.SymmetryNone && curCount-1 >= targetSectors) {
		for _, d := range [4][2]int{{0, 1}, {0, -1}, {1, 0}, {-1, 0}} {
			nx, ny := hq0GX+d[0], hq0GY+d[1]
			if nx < 0 || nx >= bestGC || ny < 0 || ny >= bestGR || inCenterMacro(nx, ny) {
				continue
			}
			// Prefer merging along the map perimeter!
			onPerim := nx == 0 || nx == bestGC-1 || ny == 0 || ny == bestGR-1
			if !onPerim {
				continue
			}
			g0 := owner[hq0GY*bestGC+hq0GX]
			gN := owner[ny*bestGC+nx]
			if sym != mapfmt.SymmetryNone {
				tx0, ty0 := macroTwin(hq0GX, hq0GY)
				txn, tyn := macroTwin(nx, ny)
				gt0 := owner[ty0*bestGC+tx0]
				gtn := owner[tyn*bestGC+txn]
				if g0 == gt0 || gN == gtn || g0 == gtn || gN == gt0 {
					continue
				}
				// Save snapshot in case twin fails
				snap := append([]int(nil), owner...)
				snapCnt := curCount
				if tryMergeRect(g0, gN) && tryMergeRect(owner[ty0*bestGC+tx0], owner[tyn*bestGC+txn]) {
					break
				}
				owner = snap
				curCount = snapCnt
			} else {
				if tryMergeRect(g0, gN) {
					break
				}
			}
		}
	}

	// C. Merge remaining random adjacent rectangular pairs symmetrically until curCount reaches targetSectors!
	for attempt := 0; attempt < 80 && curCount > targetSectors; attempt++ {
		gx := randInt(bestGC)
		gy := randInt(bestGR)
		d := [2]int{1, 0}
		if nextRand() < 0.5 {
			d = [2]int{0, 1}
		}
		nx, ny := gx+d[0], gy+d[1]
		if nx >= bestGC || ny >= bestGR {
			continue
		}
		if isHybrid && (inCenterMacro(gx, gy) != inCenterMacro(nx, ny)) {
			continue
		}
		gA := owner[gy*bestGC+gx]
		gB := owner[ny*bestGC+nx]
		if gA == gB {
			continue
		}
		if sym == mapfmt.SymmetryNone || (isHybrid && inCenterMacro(gx, gy) && inCenterMacro(nx, ny)) {
			tryMergeRect(gA, gB)
			continue
		}
		if curCount-2 < targetSectors {
			break
		}
		tx1, ty1 := macroTwin(gx, gy)
		tx2, ty2 := macroTwin(nx, ny)
		snap := append([]int(nil), owner...)
		snapCnt := curCount
		if tryMergeRect(gA, gB) {
			gtA := owner[ty1*bestGC+tx1]
			gtB := owner[ty2*bestGC+tx2]
			if gtA != gtB && tryMergeRect(gtA, gtB) {
				continue
			}
		}
		owner = snap
		curCount = snapCnt
	}

	// Materialize distinct contiguous rectangular zMacroBlocks.
	groupToIdx := make(map[int]int)
	var blocks []zMacroBlock
	hq0Grp := owner[hq0GY*bestGC+hq0GX]
	hq1Grp := owner[hq1GY*bestGC+hq1GX]

	for gy := 0; gy < bestGR; gy++ {
		for gx := 0; gx < bestGC; gx++ {
			g := owner[gy*bestGC+gx]
			idx, ok := groupToIdx[g]
			if !ok {
				idx = len(blocks)
				groupToIdx[g] = idx
				blocks = append(blocks, zMacroBlock{
					id:            idx,
					gx0:           gx,
					gx1:           gx,
					gy0:           gy,
					gy1:           gy,
					hqPlayer:      -1,
					isCenterPrize: inCenterMacro(gx, gy),
					twinID:        -1,
				})
			} else {
				b := &blocks[idx]
				if gx < b.gx0 {
					b.gx0 = gx
				}
				if gx > b.gx1 {
					b.gx1 = gx
				}
				if gy < b.gy0 {
					b.gy0 = gy
				}
				if gy > b.gy1 {
					b.gy1 = gy
				}
				if inCenterMacro(gx, gy) {
					b.isCenterPrize = true
				}
			}
		}
	}

	for bi := range blocks {
		b := &blocks[bi]
		b.c0 = xLines[b.gx0]
		b.c1 = xLines[b.gx1+1] - 1
		b.r0 = yLines[b.gy0]
		b.r1 = yLines[b.gy1+1] - 1
		g := owner[b.gy0*bestGC+b.gx0]
		if g == hq0Grp {
			b.isHQ = true
			b.hqPlayer = 0
			b.isCenterPrize = false
		} else if g == hq1Grp {
			b.isHQ = true
			b.hqPlayer = 1
			b.isCenterPrize = false
		}
	}

	// Ensure at least 1 central prize block is flagged in hybrid mode!
	if isHybrid {
		hasPrize := false
		for bi := range blocks {
			if blocks[bi].isCenterPrize && !blocks[bi].isHQ {
				hasPrize = true
				break
			}
		}
		if !hasPrize {
			bestBI := -1
			bestD := 1e9
			for bi := range blocks {
				if blocks[bi].isHQ {
					continue
				}
				mc := 0.5 * float64(blocks[bi].c0+blocks[bi].c1)
				mr := 0.5 * float64(blocks[bi].r0+blocks[bi].r1)
				d := math.Hypot(mc-float64(fullCols)*0.5, mr-float64(fullRows)*0.5)
				if d < bestD {
					bestD = d
					bestBI = bi
				}
			}
			if bestBI >= 0 {
				blocks[bestBI].isCenterPrize = true
			}
		}
	}

	// Populate twinID for symmetric outer blocks.
	if sym != mapfmt.SymmetryNone {
		for bi := range blocks {
			b := &blocks[bi]
			if b.isCenterPrize {
				b.twinID = bi
				continue
			}
			tx0, ty0 := macroTwin(b.gx1, b.gy1)
			tx1, ty1 := macroTwin(b.gx0, b.gy0)
			if tx0 > tx1 {
				tx0, tx1 = tx1, tx0
			}
			if ty0 > ty1 {
				ty0, ty1 = ty1, ty0
			}
			for oj := range blocks {
				ob := &blocks[oj]
				if ob.gx0 == tx0 && ob.gx1 == tx1 && ob.gy0 == ty0 && ob.gy1 == ty1 {
					b.twinID = oj
					break
				}
			}
		}
	}

	return blocks, xLines, yLines
}

func collectZBlockAdjacencies(
	blocks []zMacroBlock,
	xLines, yLines []int,
	fullCols, fullRows int,
	sym mapfmt.Symmetry,
	inCenterBox func(c, r int) bool,
	randInt func(int) int,
) []zBlockAdj {
	_ = xLines
	_ = yLines
	var adjs []zBlockAdj

	for i := 0; i < len(blocks); i++ {
		bi := &blocks[i]
		for j := i + 1; j < len(blocks); j++ {
			bj := &blocks[j]
			// Shared horizontal border: bi directly above bj, or bj directly above bi.
			if bi.r1+1 == bj.r0 || bj.r1+1 == bi.r0 {
				s0 := maxInt(bi.c0, bj.c0)
				s1 := minInt(bi.c1, bj.c1)
				if s1-s0 >= 3 {
					lineR := bj.r0
					if bj.r1+1 == bi.r0 {
						lineR = bi.r0
					}
					mid := (s0 + s1) / 2
					span := maxInt(1, (s1-s0-2)/2)
					gate := clampInt(mid+(randInt(2*span+1)-span), s0+2, s1-2)
					if s1-s0 < 4 {
						gate = mid
					}
					adjs = append(adjs, zBlockAdj{
						a: i, b: j, horiz: true, linePos: lineR,
						segStart: s0, segEnd: s1, gatePos: gate,
					})
				}
			}
			// Shared vertical border: bi directly left of bj, or bj directly left of bi.
			if bi.c1+1 == bj.c0 || bj.c1+1 == bi.c0 {
				s0 := maxInt(bi.r0, bj.r0)
				s1 := minInt(bi.r1, bj.r1)
				if s1-s0 >= 3 {
					lineC := bj.c0
					if bj.c1+1 == bi.c0 {
						lineC = bi.c0
					}
					mid := (s0 + s1) / 2
					span := maxInt(1, (s1-s0-2)/2)
					gate := clampInt(mid+(randInt(2*span+1)-span), s0+2, s1-2)
					if s1-s0 < 4 {
						gate = mid
					}
					adjs = append(adjs, zBlockAdj{
						a: i, b: j, horiz: false, linePos: lineC,
						segStart: s0, segEnd: s1, gatePos: gate,
					})
				}
			}
		}
	}

	// Symmetrize gatePos on outer twin adjacencies!
	symGate := func(a *zBlockAdj) (int, int) {
		var gc, gr int
		if a.horiz {
			gc, gr = a.gatePos, a.linePos
		} else {
			gc, gr = a.linePos, a.gatePos
		}
		switch sym {
		case mapfmt.SymmetryMirrorX:
			return fullCols - 1 - gc, gr
		case mapfmt.SymmetryMirrorY:
			return gc, fullRows - 1 - gr
		case mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
			return fullCols - 1 - gc, fullRows - 1 - gr
		default:
			return gc, gr
		}
	}

	findTwinAdj := func(idx int) int {
		if sym == mapfmt.SymmetryNone {
			return -1
		}
		a := &adjs[idx]
		cA, cB := blocks[a.a].isCenterPrize, blocks[a.b].isCenterPrize
		if cA && cB {
			return -1
		}
		if cA != cB {
			// Outer-to-center boundary across ∂CenterBox: match twin outer block O' on opposite side of ∂CenterBox!
			outerID := a.a
			if cA {
				outerID = a.b
			}
			twinOuter := blocks[outerID].twinID
			if twinOuter < 0 {
				return -1
			}
			gc, gr := symGate(a)
			wantCoord := gc
			if !a.horiz {
				wantCoord = gr
			}
			bestJ := -1
			bestD := 1 << 30
			for j := range adjs {
				o := &adjs[j]
				if o.horiz != a.horiz {
					continue
				}
				ocA, ocB := blocks[o.a].isCenterPrize, blocks[o.b].isCenterPrize
				if ocA == ocB {
					continue
				}
				if o.a != twinOuter && o.b != twinOuter {
					continue
				}
				var d int
				if wantCoord < o.segStart {
					d = o.segStart - wantCoord
				} else if wantCoord > o.segEnd {
					d = wantCoord - o.segEnd
				}
				if d < bestD {
					bestD = d
					bestJ = j
				}
			}
			return bestJ
		}
		ta, tb := blocks[a.a].twinID, blocks[a.b].twinID
		if ta < 0 || tb < 0 {
			return -1
		}
		if ta > tb {
			ta, tb = tb, ta
		}
		for j := range adjs {
			o := &adjs[j]
			oa, ob := o.a, o.b
			if oa > ob {
				oa, ob = ob, oa
			}
			if oa == ta && ob == tb && o.horiz == a.horiz {
				return j
			}
		}
		return -1
	}

	if sym != mapfmt.SymmetryNone {
		for i := range adjs {
			a := &adjs[i]
			if blocks[a.a].isCenterPrize && blocks[a.b].isCenterPrize {
				continue
			}
			ti := findTwinAdj(i)
			if ti > i {
				gc, gr := symGate(a)
				if adjs[ti].horiz {
					adjs[ti].gatePos = clampInt(gc, adjs[ti].segStart+1, adjs[ti].segEnd-1)
				} else {
					adjs[ti].gatePos = clampInt(gr, adjs[ti].segStart+1, adjs[ti].segEnd-1)
				}
			} else if ti == i {
				// Self-twin border crossing the symmetry midline
				if sym == mapfmt.SymmetryRot180 {
					a.gatePos = (a.segStart + a.segEnd) / 2
				}
			}
		}
	}

	// Mark a connected spanning tree of primary gates (+ symmetric twins + 2 extra flanking gates)
	// so every single territory block is 100% connected via wide dry XL gates!
	parent := make([]int, len(blocks))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(x, y int) bool {
		rx, ry := find(x), find(y)
		if rx == ry {
			return false
		}
		parent[ry] = rx
		return true
	}

	// Prefer low-elevation-difference borders first for natural valley highways.
	order := make([]int, len(adjs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		ai, aj := adjs[order[i]], adjs[order[j]]
		di := absInt(int(blocks[ai.a].baseLevel) - int(blocks[ai.b].baseLevel))
		dj := absInt(int(blocks[aj.a].baseLevel) - int(blocks[aj.b].baseLevel))
		if di != dj {
			return di < dj
		}
		return (ai.segEnd - ai.segStart) > (aj.segEnd - aj.segStart)
	})

	for _, idx := range order {
		a := &adjs[idx]
		if union(a.a, a.b) {
			a.isPrimary = true
			if ti := findTwinAdj(idx); ti >= 0 {
				adjs[ti].isPrimary = true
				union(adjs[ti].a, adjs[ti].b)
			}
		}
	}

	// Add ~35% of remaining borders as secondary tactical gates (some eligible for Z bridges!).
	extraQuota := maxInt(2, len(adjs)/3)
	added := 0
	for _, idx := range order {
		if added >= extraQuota {
			break
		}
		if adjs[idx].isPrimary {
			continue
		}
		var gc, gr int
		if adjs[idx].horiz {
			gc, gr = adjs[idx].gatePos, adjs[idx].linePos
		} else {
			gc, gr = adjs[idx].linePos, adjs[idx].gatePos
		}
		_ = inCenterBox(gc, gr)
		adjs[idx].isPrimary = true
		added++
		if ti := findTwinAdj(idx); ti >= 0 && !adjs[ti].isPrimary {
			adjs[ti].isPrimary = true
			added++
		}
	}

	return adjs
}

func carveZBorderMoatsAndBays(
	heights []uint8,
	features []byte,
	gateDryMask []bool,
	blocks []zMacroBlock,
	adjs []zBlockAdj,
	fullCols, fullRows int,
	p GenerateParams,
	hazardChar byte,
	margin int,
	inCenterBox func(c, r int) bool,
	cc0, cc1, cr0, cr1 int,
	symCell func(c, r int) (int, int),
	enforceOuterSym func(),
	nextRand func() float64,
	randInt func(int) int,
) {
	maxWater := int(float64(fullCols*fullRows) * math.Min(0.22, p.WaterCoverage*1.35+0.03))
	if maxWater < 6 {
		return
	}
	waterCnt := 0

	canCarve := func(c, r int) bool {
		if c < margin || c >= fullCols-margin || r < margin || r >= fullRows-margin {
			return false
		}
		idx := r*fullCols + c
		if gateDryMask[idx] || heights[idx] >= 2 {
			return false
		}
		return true
	}

	paintHaz := func(c, r int, syncSym bool) {
		if waterCnt >= maxWater || !canCarve(c, r) {
			return
		}
		idx := r*fullCols + c
		if features[idx] != hazardChar {
			features[idx] = hazardChar
			heights[idx] = 0
			waterCnt++
		}
		if syncSym && p.Symmetry != mapfmt.SymmetryNone && !inCenterBox(c, r) {
			sc, sr := symCell(c, r)
			if !inCenterBox(sc, sr) && canCarve(sc, sr) {
				sIdx := sr*fullCols + sc
				if features[sIdx] != hazardChar {
					features[sIdx] = hazardChar
					heights[sIdx] = 0
					waterCnt++
				}
			}
		}
	}

	// 1. Carve Z-style moats & channels directly along lowland territory border segments (outside gate passes!).
	bridgesPlaced := 0
	for i := range adjs {
		if waterCnt >= maxWater {
			break
		}
		a := &adjs[i]
		bA, bB := &blocks[a.a], &blocks[a.b]
		if bA.baseLevel >= 2 && bB.baseLevel >= 2 {
			continue
		}
		// Skip half of borders randomly so some territory borders are dry/cliff passes and others are water moats.
		if nextRand() < 0.32 {
			continue
		}
		widen := p.CellSize <= 16 || nextRand() < 0.45
		for s := a.segStart; s <= a.segEnd; s++ {
			var c, r int
			if a.horiz {
				c, r = s, a.linePos
			} else {
				c, r = a.linePos, s
			}
			paintHaz(c, r, true)
			if widen {
				if a.horiz {
					paintHaz(c, r-1, true)
				} else {
					paintHaz(c-1, r, true)
				}
			}
		}

		// Widen 4-corner territory intersections into natural Z-style corner lakes/bays!
		if nextRand() < 0.55 {
			var bc, br int
			if a.horiz {
				bc, br = a.segStart, a.linePos
				if nextRand() < 0.5 {
					bc = a.segEnd
				}
			} else {
				bc, br = a.linePos, a.segStart
				if nextRand() < 0.5 {
					br = a.segEnd
				}
			}
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					paintHaz(bc+dc, br+dr, true)
				}
			}
		}

		// Optionally span a non-primary 1-cell lowland border moat with a wide destructible 'D' bridge (on cell >= 32)!
		if !a.isPrimary && p.CellSize >= 32 && bridgesPlaced < 4 && bA.baseLevel == 0 && bB.baseLevel == 0 {
			mid := (a.segStart + a.segEnd) / 2
			var bc, br int
			var dry1, dry2 bool
			if a.horiz {
				bc, br = mid, a.linePos
				dry1 = br-1 >= margin && features[(br-1)*fullCols+bc] == '.' && heights[(br-1)*fullCols+bc] == 0
				dry2 = br+1 < fullRows-margin && features[(br+1)*fullCols+bc] == '.' && heights[(br+1)*fullCols+bc] == 0
			} else {
				bc, br = a.linePos, mid
				dry1 = bc-1 >= margin && features[br*fullCols+(bc-1)] == '.' && heights[br*fullCols+(bc-1)] == 0
				dry2 = bc+1 < fullCols-margin && features[br*fullCols+(bc+1)] == '.' && heights[br*fullCols+(bc+1)] == 0
			}
			if dry1 && dry2 && canCarve(bc, br) {
				features[br*fullCols+bc] = 'D'
				heights[br*fullCols+bc] = 0
				a.useBridge = true
				a.gatePos = mid
				bridgesPlaced++
				if p.Symmetry != mapfmt.SymmetryNone && !inCenterBox(bc, br) {
					sc, sr := symCell(bc, br)
					if !inCenterBox(sc, sr) && sc >= margin && sc < fullCols-margin && sr >= margin && sr < fullRows-margin {
						features[sr*fullCols+sc] = 'D'
						heights[sr*fullCols+sc] = 0
						bridgesPlaced++
					}
				}
			}
		}
	}

	// 2. In hybrid mode, add an asymmetric L-shaped or crescent moat feature inside CenterBox so the
	// central prize arena has distinctly non-rot180 tactical geography!
	if p.Symmetry == mapfmt.SymmetryHybrid && cc1-cc0 >= 6 && cr1-cr0 >= 6 {
		sideC := cc0 + 1
		if randInt(2) == 1 {
			sideC = cc1 - 2
		}
		span0 := cr0 + 1
		span1 := minInt(cr1-2, cr0+(cr1-cr0)/2+1)
		for r := span0; r <= span1; r++ {
			paintHaz(sideC, r, false)
		}
	}

	// 3. Guarantee at least a compact valley pond/fissure when WaterCoverage >= 0.08 so biome shoreline
	// surfaces (water/lava, sand, marsh, scorched) always appear even on high-ground seeds.
	if waterCnt < 6 && p.WaterCoverage >= 0.08 {
		for trial := 0; trial < 40 && waterCnt < 6; trial++ {
			c := margin + 1 + randInt(maxInt(1, fullCols-2*(margin+1)))
			r := margin + 1 + randInt(maxInt(1, fullRows-2*(margin+1)))
			if gateDryMask[r*fullCols+c] {
				continue
			}
			heights[r*fullCols+c] = 0
			paintHaz(c, r, true)
			paintHaz(c+1, r, true)
			paintHaz(c, r+1, true)
		}
	}

	enforceOuterSym()
}

func carveZRoadNetwork(
	heights []uint8,
	features []byte,
	backboneMask, isMarkerCell, isMarkerPad []bool,
	blocks []zMacroBlock,
	adjs []zBlockAdj,
	facCells [][2]int,
	facBlockOwners []int,
	vehCells [][2]int,
	fullCols, fullRows, margin int,
	p GenerateParams,
	inCenterBox func(c, r int) bool,
	symCell func(c, r int) (int, int),
	enforceOuterSym func(),
) {
	widenSmall := p.CellSize <= 16
	isHybrid := p.Symmetry == mapfmt.SymmetryHybrid

	// Domain-aware path router: mode=0 (anywhere), mode=1 (outer ring only, avoid CenterBox),
	// mode=2 (inside CenterBox + 1-cell rim only, never overwrite outer ring!).
	routeConstrained := func(a, b [2]int, roadChar byte, mode int) {
		if a == b {
			return
		}
		path := routeZDomainPath(heights, features, backboneMask, fullCols, fullRows, a, b, margin, mode, inCenterBox)
		carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, fullCols, fullRows, path, roadChar, widenSmall)
	}

	isCanonOuter := func(pt [2]int) bool {
		sc, sr := symCell(pt[0], pt[1])
		return pt[1]*fullCols+pt[0] <= sr*fullCols+sc
	}

	// 1. Outer-ring Factories -> owning Flag (canonical outer first, then enforceOuterSym).
	for i, fc := range facCells {
		bi := facBlockOwners[i]
		if isHybrid && blocks[bi].isCenterPrize {
			continue
		}
		fl := [2]int{blocks[bi].markerC, blocks[bi].markerR}
		if isHybrid {
			if isCanonOuter(fl) {
				routeConstrained(fc, fl, '=', 1)
			}
		} else {
			routeConstrained(fc, fl, '=', 0)
		}
	}

	hasFactoryInBlock := make([]bool, len(blocks))
	for _, bi := range facBlockOwners {
		hasFactoryInBlock[bi] = true
	}

	var primaryAdjs []int
	var dirtAdjs []int
	for i := range adjs {
		a := &adjs[i]
		if !a.isPrimary && !a.useBridge {
			continue
		}
		bA, bB := &blocks[a.a], &blocks[a.b]
		important := bA.isHQ || bB.isHQ || bA.isCenterPrize || bB.isCenterPrize || hasFactoryInBlock[a.a] || hasFactoryInBlock[a.b]
		if important {
			primaryAdjs = append(primaryAdjs, i)
		} else {
			dirtAdjs = append(dirtAdjs, i)
		}
	}
	if len(dirtAdjs) == 0 && len(primaryAdjs) > 2 {
		// Pick an outer non-HQ adjacency for dirt_road if available.
		swapIdx := len(primaryAdjs) - 1
		for k := len(primaryAdjs) - 1; k >= 0; k-- {
			a := &adjs[primaryAdjs[k]]
			if !blocks[a.a].isHQ && !blocks[a.b].isHQ {
				swapIdx = k
				break
			}
		}
		picked := primaryAdjs[swapIdx]
		primaryAdjs = append(primaryAdjs[:swapIdx], primaryAdjs[swapIdx+1:]...)
		dirtAdjs = append(dirtAdjs, picked)
	}

	gateEndpoints := func(a *zBlockAdj) (gSideA, gSideB [2]int) {
		bA, bB := &blocks[a.a], &blocks[a.b]
		if a.horiz {
			northPt := [2]int{a.gatePos, clampInt(a.linePos-1, margin, fullRows-1-margin)}
			southPt := [2]int{a.gatePos, clampInt(a.linePos, margin, fullRows-1-margin)}
			if bA.r1 < bB.r0 {
				return northPt, southPt
			}
			return southPt, northPt
		}
		westPt := [2]int{clampInt(a.linePos-1, margin, fullCols-1-margin), a.gatePos}
		eastPt := [2]int{clampInt(a.linePos, margin, fullCols-1-margin), a.gatePos}
		if bA.c1 < bB.c0 {
			return westPt, eastPt
		}
		return eastPt, westPt
	}

	var centerEntryGates [][2]int

	carveGateLink := func(adjIdx int, roadChar byte, outerPhase bool) {
		a := &adjs[adjIdx]
		bA, bB := &blocks[a.a], &blocks[a.b]
		mA := [2]int{bA.markerC, bA.markerR}
		mB := [2]int{bB.markerC, bB.markerR}
		gSideA, gSideB := gateEndpoints(a)

		if isHybrid {
			cA, cB := bA.isCenterPrize, bB.isCenterPrize
			if outerPhase {
				if cA && cB {
					return // pure central link handled in center phase
				}
				if !cA && !cB {
					// Pure outer link: route canonical twin only; enforceOuterSym mirrors the twin!
					if !isCanonOuter(gSideA) {
						return
					}
					if a.useBridge {
						var bridgeCell [2]int
						if a.horiz {
							bridgeCell = [2]int{a.gatePos, a.linePos}
							gSideA = [2]int{a.gatePos, clampInt(a.linePos-1, margin, fullRows-1-margin)}
							gSideB = [2]int{a.gatePos, clampInt(a.linePos+1, margin, fullRows-1-margin)}
							if bA.r0 > bB.r1 {
								gSideA, gSideB = gSideB, gSideA
							}
						} else {
							bridgeCell = [2]int{a.linePos, a.gatePos}
							gSideA = [2]int{clampInt(a.linePos-1, margin, fullCols-1-margin), a.gatePos}
							gSideB = [2]int{clampInt(a.linePos+1, margin, fullCols-1-margin), a.gatePos}
							if bA.c0 > bB.c1 {
								gSideA, gSideB = gSideB, gSideA
							}
						}
						routeConstrained(mA, gSideA, roadChar, 1)
						routeConstrained(gSideB, mB, roadChar, 1)
						features[bridgeCell[1]*fullCols+bridgeCell[0]] = 'D'
						heights[bridgeCell[1]*fullCols+bridgeCell[0]] = 0
						backboneMask[bridgeCell[1]*fullCols+bridgeCell[0]] = true
						return
					}
					routeConstrained(mA, gSideA, roadChar, 1)
					carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, fullCols, fullRows, [][2]int{gSideA, gSideB}, roadChar, widenSmall)
					routeConstrained(gSideB, mB, roadChar, 1)
					return
				}
				// Outer-to-Center boundary gate: route the OUTER leg symmetrically right up to the CenterBox rim!
				outerM, outerG, innerG := mA, gSideA, gSideB
				if cA {
					outerM, outerG, innerG = mB, gSideB, gSideA
				}
				if isCanonOuter(outerG) {
					routeConstrained(outerM, outerG, '=', 1)
					carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, fullCols, fullRows, [][2]int{outerG, innerG}, '=', widenSmall)
					sc, sr := symCell(innerG[0], innerG[1])
					centerEntryGates = append(centerEntryGates, innerG, [2]int{sc, sr})
				}
				return
			}
			// Center phase (hybrid): route strictly inside CenterBox!
			if cA && cB {
				routeConstrained(mA, gSideA, roadChar, 2)
				carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, fullCols, fullRows, [][2]int{gSideA, gSideB}, roadChar, widenSmall)
				routeConstrained(gSideB, mB, roadChar, 2)
			} else if cA != cB {
				innerM, innerG := mB, gSideB
				if cA {
					innerM, innerG = mA, gSideA
				}
				routeConstrained(innerG, innerM, '=', 2)
			}
			return
		}

		// Standard (non-hybrid) road link.
		if a.useBridge {
			var bridgeCell [2]int
			if a.horiz {
				bridgeCell = [2]int{a.gatePos, a.linePos}
				gSideA = [2]int{a.gatePos, clampInt(a.linePos-1, margin, fullRows-1-margin)}
				gSideB = [2]int{a.gatePos, clampInt(a.linePos+1, margin, fullRows-1-margin)}
				if bA.r0 > bB.r1 {
					gSideA, gSideB = gSideB, gSideA
				}
			} else {
				bridgeCell = [2]int{a.linePos, a.gatePos}
				gSideA = [2]int{clampInt(a.linePos-1, margin, fullCols-1-margin), a.gatePos}
				gSideB = [2]int{clampInt(a.linePos+1, margin, fullCols-1-margin), a.gatePos}
				if bA.c0 > bB.c1 {
					gSideA, gSideB = gSideB, gSideA
				}
			}
			routeConstrained(mA, gSideA, roadChar, 0)
			routeConstrained(gSideB, mB, roadChar, 0)
			features[bridgeCell[1]*fullCols+bridgeCell[0]] = 'D'
			heights[bridgeCell[1]*fullCols+bridgeCell[0]] = 0
			backboneMask[bridgeCell[1]*fullCols+bridgeCell[0]] = true
			return
		}

		routeConstrained(mA, gSideA, roadChar, 0)
		carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, fullCols, fullRows, [][2]int{gSideA, gSideB}, roadChar, widenSmall)
		routeConstrained(gSideB, mB, roadChar, 0)
	}

	// Phase A: Outer / global roads
	for _, idx := range primaryAdjs {
		carveGateLink(idx, '=', true)
	}
	for _, idx := range dirtAdjs {
		carveGateLink(idx, 'd', true)
	}

	// Outer vehicles
	for _, vc := range vehCells {
		if isHybrid && inCenterBox(vc[0], vc[1]) {
			continue
		}
		if isHybrid && !isCanonOuter(vc) {
			continue
		}
		bestM := [2]int{blocks[0].markerC, blocks[0].markerR}
		bestD := 1e9
		for bi := range blocks {
			if isHybrid && blocks[bi].isCenterPrize {
				continue
			}
			d := math.Hypot(float64(vc[0]-blocks[bi].markerC), float64(vc[1]-blocks[bi].markerR))
			if d < bestD {
				bestD = d
				bestM = [2]int{blocks[bi].markerC, blocks[bi].markerR}
			}
		}
		mode := 0
		if isHybrid {
			mode = 1
		}
		routeConstrained(vc, bestM, 'd', mode)
	}

	// Mirror outer ring symmetrically BEFORE carving the asymmetric CenterBox interior!
	enforceOuterSym()
	// Sync backboneMask across outer symmetric twins after enforceOuterSym.
	for i, f := range features {
		if f == '=' || f == 'd' || f == '/' || f == 'D' {
			backboneMask[i] = true
		}
	}

	// Phase B (Hybrid only): Carve asymmetric CenterBox roads connecting all entry gates, prize flags,
	// prize factory, and prize vehicles strictly inside CenterBox (NEVER overwritten by enforceOuterSym!).
	if isHybrid {
		for i, fc := range facCells {
			bi := facBlockOwners[i]
			if blocks[bi].isCenterPrize {
				fl := [2]int{blocks[bi].markerC, blocks[bi].markerR}
				routeConstrained(fc, fl, '=', 2)
			}
		}
		for _, idx := range primaryAdjs {
			carveGateLink(idx, '=', false)
		}
		for _, idx := range dirtAdjs {
			carveGateLink(idx, 'd', false)
		}
		// Connect all centerEntryGates to the primary prize flag so both HQs have balanced highway access!
		var prizeAnchors [][2]int
		for bi := range blocks {
			if blocks[bi].isCenterPrize {
				prizeAnchors = append(prizeAnchors, [2]int{blocks[bi].markerC, blocks[bi].markerR})
			}
		}
		if len(prizeAnchors) > 0 {
			for _, eg := range centerEntryGates {
				bestP := prizeAnchors[0]
				bestD := 1e9
				for _, pa := range prizeAnchors {
					if d := math.Hypot(float64(eg[0]-pa[0]), float64(eg[1]-pa[1])); d < bestD {
						bestD = d
						bestP = pa
					}
				}
				routeConstrained(eg, bestP, '=', 2)
			}
			for k := 1; k < len(prizeAnchors); k++ {
				routeConstrained(prizeAnchors[0], prizeAnchors[k], '=', 2)
			}
			for _, vc := range vehCells {
				if inCenterBox(vc[0], vc[1]) {
					routeConstrained(vc, prizeAnchors[0], 'd', 2)
				}
			}
		}
	}

	// Global spanning connectivity safeguard: link any still-isolated marker component!
	compVis := make([]bool, fullCols*fullRows)
	hqStart := blocks[0].markerR*fullCols + blocks[0].markerC
	for bi := range blocks {
		if blocks[bi].hqPlayer == 0 {
			hqStart = blocks[bi].markerR*fullCols + blocks[bi].markerC
			break
		}
	}
	floodBackbone := func() {
		for i := range compVis {
			compVis[i] = false
		}
		q := []int{hqStart}
		compVis[hqStart] = true
		for head := 0; head < len(q); head++ {
			cur := q[head]
			cx, cy := cur%fullCols, cur/fullCols
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				nx, ny := cx+d[0], cy+d[1]
				if nx >= 0 && nx < fullCols && ny >= 0 && ny < fullRows {
					ni := ny*fullCols + nx
					f := features[ni]
					if !compVis[ni] && (backboneMask[ni] || f == '=' || f == 'd' || f == '/' || f == 'D') {
						compVis[ni] = true
						q = append(q, ni)
					}
				}
			}
		}
	}
	for round := 0; round < len(blocks)+2; round++ {
		floodBackbone()
		missing := -1
		for bi := range blocks {
			mi := blocks[bi].markerR*fullCols + blocks[bi].markerC
			if !compVis[mi] {
				missing = bi
				break
			}
		}
		if missing < 0 {
			break
		}
		target := [2]int{blocks[missing].markerC, blocks[missing].markerR}
		bestFrom := [2]int{hqStart % fullCols, hqStart / fullCols}
		bestD := 1e9
		for bi := range blocks {
			mi := blocks[bi].markerR*fullCols + blocks[bi].markerC
			if compVis[mi] {
				d := math.Hypot(float64(blocks[bi].markerC-target[0]), float64(blocks[bi].markerR-target[1]))
				if d < bestD {
					bestD = d
					bestFrom = [2]int{blocks[bi].markerC, blocks[bi].markerR}
				}
			}
		}
		if isHybrid && !inCenterBox(bestFrom[0], bestFrom[1]) && !inCenterBox(target[0], target[1]) {
			routeConstrained(bestFrom, target, '=', 1)
			sfC, sfR := symCell(bestFrom[0], bestFrom[1])
			stC, stR := symCell(target[0], target[1])
			routeConstrained([2]int{sfC, sfR}, [2]int{stC, stR}, '=', 1)
		} else {
			routeConstrained(bestFrom, target, '=', 0)
		}
	}

	hasDirt := false
	for _, f := range features {
		if f == 'd' {
			hasDirt = true
			break
		}
	}
	if !hasDirt && len(blocks) >= 3 {
		if isHybrid {
			// Place a symmetric outer dirt road link
			for i := 0; i < len(blocks); i++ {
				if blocks[i].isCenterPrize {
					continue
				}
				for j := i + 1; j < len(blocks); j++ {
					if blocks[j].isCenterPrize {
						continue
					}
					pA := [2]int{blocks[i].markerC, blocks[i].markerR}
					pB := [2]int{blocks[j].markerC, blocks[j].markerR}
					routeConstrained(pA, pB, 'd', 1)
					sA0, sA1 := symCell(pA[0], pA[1])
					sB0, sB1 := symCell(pB[0], pB[1])
					routeConstrained([2]int{sA0, sA1}, [2]int{sB0, sB1}, 'd', 1)
					hasDirt = true
					break
				}
				if hasDirt {
					break
				}
			}
		} else {
			routeConstrained(
				[2]int{blocks[1].markerC, blocks[1].markerR},
				[2]int{blocks[2].markerC, blocks[2].markerR},
				'd', 0,
			)
		}
	}

	if !isHybrid {
		enforceOuterSym()
	}
}

func routeZDomainPath(
	heights []uint8,
	features []byte,
	backbone []bool,
	cols, rows int,
	start, goal [2]int,
	margin, mode int,
	inCenterBox func(c, r int) bool,
) [][2]int {
	if mode == 0 {
		return routeSketchPath(heights, features, backbone, cols, rows, start, goal, margin, false)
	}
	n := cols * rows
	dist := make([]float64, n)
	prev := make([]int, n)
	for i := range dist {
		dist[i] = math.Inf(1)
		prev[i] = -1
	}
	sIdx := start[1]*cols + start[0]
	gIdx := goal[1]*cols + goal[0]
	dist[sIdx] = 0

	pq := make(typedMinHeap, 0, n/4)
	pq.push(dijkNode{idx: sIdx, dist: 0})
	dirs := [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}

	for len(pq) > 0 {
		cur := pq.pop()
		if cur.idx == gIdx {
			break
		}
		cx, cy := cur.idx%cols, cur.idx/cols
		h0 := int(heights[cur.idx])
		curG := dist[cur.idx]
		if cur.dist > curG+float64(absInt(cx-goal[0])+absInt(cy-goal[1]))+1e-6 {
			continue
		}
		for _, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= cols || ny < 0 || ny >= rows {
				continue
			}
			nIdx := ny*cols + nx
			step := 1.0
			f := features[nIdx]
			if f == '=' || f == 'd' {
				step = 0.16
			} else {
				if backbone[nIdx] {
					step = 0.85
				}
				if nIdx != gIdx {
					for _, nd := range dirs {
						ax, ay := nx+nd[0], ny+nd[1]
						if (ax == cx && ay == cy) || ax < 0 || ax >= cols || ay < 0 || ay >= rows {
							continue
						}
						af := features[ay*cols+ax]
						if af == '=' || af == 'd' {
							step += 3.4
							break
						}
					}
				}
			}
			if f == '~' || f == 'L' {
				step += 36.0
			}
			dh := absInt(int(heights[nIdx]) - h0)
			if dh == 1 {
				step += 3.5
			} else if dh >= 2 {
				step += 12.0 * float64(dh)
			}
			if nx < 1 || nx >= cols-1 || ny < 1 || ny >= rows-1 {
				step += 40.0
			}
			inC := inCenterBox(nx, ny)
			if mode == 1 && inC && nIdx != gIdx && nIdx != sIdx {
				step += 80.0
			} else if mode == 2 && !inC && nIdx != gIdx && nIdx != sIdx {
				step += 80.0
			}
			ng := curG + step
			if ng < dist[nIdx] {
				dist[nIdx] = ng
				prev[nIdx] = cur.idx
				heur := float64(absInt(nx-goal[0])+absInt(ny-goal[1])) * 0.80
				pq.push(dijkNode{idx: nIdx, dist: ng + heur})
			}
		}
	}
	if prev[gIdx] < 0 && sIdx != gIdx {
		return [][2]int{start, goal}
	}
	var rev [][2]int
	for cur := gIdx; cur >= 0; cur = prev[cur] {
		rev = append(rev, [2]int{cur % cols, cur / cols})
		if cur == sIdx {
			break
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// ensureXLBackboneClearance prevents multi-level cliff steps or water hazards from pinching
// any backbone road or marker pad below XL unit radius (5.5 world units), especially on cell-16 small maps.
func ensureXLBackboneClearance(heights []uint8, features []byte, backbone, isMarkerPad []bool, cols, rows int, widenSmall bool) {
	// 1. On small-cell maps (cellSize <= 16), ensure a full 1-cell lateral dry shoulder around every road/ramp cell.
	if widenSmall {
		for r := 1; r < rows-1; r++ {
			for c := 1; c < cols-1; c++ {
				idx := r*cols + c
				f := features[idx]
				if !backbone[idx] && f != '=' && f != 'd' && f != '/' {
					continue
				}
				h0 := heights[idx]
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nc, nr := c+d[0], r+d[1]
					ni := nr*cols + nc
					nf := features[ni]
					if nf == '~' || nf == 'L' {
						features[ni] = '.'
						if !isMarkerPad[ni] {
							heights[ni] = h0
						}
					} else if !isMarkerPad[ni] && absInt(int(heights[ni])-int(h0)) >= 1 && nf == '.' {
						heights[ni] = h0
					}
				}
			}
		}
	}

	// 2. Cap dry height jumps across the entire sketch to <= 2 levels, and <= 1 level directly adjacent to backbone cells
	//    (marking 1-level steps on backbone neighbors as '/' ramps if needed so cliff edges never choke roads!).
	for pass := 0; pass < 3; pass++ {
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				idx := r*cols + c
				if features[idx] == '~' || features[idx] == 'L' || features[idx] == 'D' || isMarkerPad[idx] {
					continue
				}
				h0 := int(heights[idx])
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nc, nr := c+d[0], r+d[1]
					if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
						continue
					}
					ni := nr*cols + nc
					if features[ni] == '~' || features[ni] == 'L' || features[ni] == 'D' {
						continue
					}
					hn := int(heights[ni])
					maxStep := 2
					if backbone[ni] || features[ni] == '=' || features[ni] == 'd' || features[ni] == '/' {
						maxStep = 1
					}
					if h0-hn > maxStep {
						heights[idx] = uint8(hn + maxStep)
						h0 = hn + maxStep
					} else if hn-h0 > maxStep && !isMarkerPad[ni] && !backbone[ni] {
						heights[ni] = uint8(h0 + maxStep)
					}
				}
			}
		}
	}
}

func populateZLandmarksAndBiomes(
	heights []uint8,
	features []byte,
	backboneMask, isMarkerCell []bool,
	fullCols, fullRows, maxLvl int,
	scale, seedOffX, seedOffY float64,
	p GenerateParams,
	isHybrid bool,
	inCenterBox func(c, r int) bool,
	cc0, cc1, cr0, cr1 int,
	symCell func(c, r int) (int, int),
	enforceOuterSym func(),
	nextRand func() float64,
	randInt func(int) int,
) {
	keepOut := make([]bool, fullCols*fullRows)
	for r := 0; r < fullRows; r++ {
		for c := 0; c < fullCols; c++ {
			idx := r*fullCols + c
			f := features[idx]
			if backboneMask[idx] || f == '=' || f == 'd' || f == '/' || f == 'D' || f == 'B' || isMarkerCell[idx] {
				rad := 1
				if isMarkerCell[idx] && p.CellSize <= 16 {
					rad = 2
				}
				for dr := -rad; dr <= rad; dr++ {
					for dc := -rad; dc <= rad; dc++ {
						nc, nr := c+dc, r+dr
						if nc >= 0 && nc < fullCols && nr >= 0 && nr < fullRows {
							keepOut[nr*fullCols+nc] = true
						}
					}
				}
			}
		}
	}

	canPlace := func(c, r int) bool {
		if c < 1 || c >= fullCols-1 || r < 1 || r >= fullRows-1 {
			return false
		}
		idx := r*fullCols + c
		return !keepOut[idx] && features[idx] == '.'
	}
	isFlat := func(c, r int) bool {
		h0 := heights[r*fullCols+c]
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nc, nr := c+d[0], r+d[1]
			if nc < 0 || nc >= fullCols || nr < 0 || nr >= fullRows {
				return false
			}
			nf := features[nr*fullCols+nc]
			if heights[nr*fullCols+nc] != h0 || nf == '~' || nf == 'L' || nf == 'D' {
				return false
			}
		}
		return true
	}
	paintFeature := func(c, r int, ch byte) {
		features[r*fullCols+c] = ch
		if p.Symmetry != mapfmt.SymmetryNone && !inCenterBox(c, r) {
			sc, sr := symCell(c, r)
			if !inCenterBox(sc, sr) && canPlace(sc, sr) {
				features[sr*fullCols+sc] = ch
			}
		}
	}

	// 1. Natural shoreline wetlands (M, m, s) & volcanic scorched lava rims (x).
	for r := 1; r < fullRows-1; r++ {
		for c := 1; c < fullCols-1; c++ {
			idx := r*fullCols + c
			if features[idx] != '.' || isMarkerCell[idx] {
				continue
			}
			nearW, nearL := false, false
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					nf := features[(r+dr)*fullCols+(c+dc)]
					if nf == '~' || nf == 'D' {
						nearW = true
					} else if nf == 'L' {
						nearL = true
					}
				}
			}
			if nearL {
				features[idx] = 'x'
				continue
			}
			if nearW && heights[idx] <= 1 {
				shN := FBM2D((float64(c)+seedOffX)*scale*1.9, (float64(r)+seedOffY)*scale*1.9, p.Seed+631, 2)
				switch p.Biome {
				case "temperate", "zstyle":
					if shN > 0.10 {
						features[idx] = 'M'
					} else if shN < -0.18 {
						features[idx] = 's'
					} else {
						features[idx] = 'm'
					}
				case "desert":
					if shN > 0.24 {
						features[idx] = 'M'
					} else {
						features[idx] = 's'
					}
				case "arctic":
					if shN > 0.34 {
						features[idx] = 'm'
					}
				}
			}
		}
	}

	// 2. In hybrid mode, dress the Asymmetric Central Prize Compound with ruined citadel buildings ('u'),
	//    poured concrete courtyard ('c'), and flanking defensive walls ('w')!
	if isHybrid {
		placedPrizeRuins := 0
		for r := maxInt(2, cr0); r < minInt(fullRows-2, cr1) && placedPrizeRuins < 3; r++ {
			for c := maxInt(2, cc0); c < minInt(fullCols-2, cc1) && placedPrizeRuins < 3; c++ {
				if canPlace(c, r) && isFlat(c, r) {
					if placedPrizeRuins == 0 {
						features[r*fullCols+c] = 'c'
					} else {
						features[r*fullCols+c] = 'u'
					}
					placedPrizeRuins++
				}
			}
		}
	}

	// 3. Outer Crossroads Ruined Towns ('u' + 'c'), Chokepoint Walls ('w'), and Anti-Tank Traps ('t').
	ruinTarget := clampInt(int(math.Round(float64(fullCols*fullRows)/600.0*p.ObstacleDensity))+1, 1, 3)
	for rz := 0; rz < ruinTarget; rz++ {
		for trial := 0; trial < 60; trial++ {
			c := 2 + randInt(maxInt(1, fullCols-4))
			r := 2 + randInt(maxInt(1, fullRows-4))
			if canPlace(c, r) && isFlat(c, r) {
				paintFeature(c, r, 'u')
				if canPlace(c+1, r) && isFlat(c+1, r) {
					paintFeature(c+1, r, 'c')
				}
				break
			}
		}
	}
	wallTarget := clampInt(int(math.Round(float64(fullCols*fullRows)/650.0*p.ObstacleDensity))+1, 1, 3)
	for wz := 0; wz < wallTarget; wz++ {
		for trial := 0; trial < 50; trial++ {
			c := 2 + randInt(maxInt(1, fullCols-4))
			r := 2 + randInt(maxInt(1, fullRows-4))
			if canPlace(c, r) && isFlat(c, r) {
				paintFeature(c, r, 'w')
				break
			}
		}
	}
	trapTarget := clampInt(int(math.Round(float64(fullCols*fullRows)/650.0*p.ObstacleDensity))+1, 1, 3)
	for tz := 0; tz < trapTarget; tz++ {
		for trial := 0; trial < 50; trial++ {
			c := 2 + randInt(maxInt(1, fullCols-4))
			r := 2 + randInt(maxInt(1, fullRows-4))
			if canPlace(c, r) && isFlat(c, r) {
				paintFeature(c, r, 't')
				break
			}
		}
	}

	// 4. Cohesive Curved Forest Belts ('f') tucked into territory corners & ridges (off roads).
	if p.ForestCoverage > 0.01 && p.Biome != "volcanic" {
		forestFreq := scale * 1.15
		forestThresh := 0.50 - p.ForestCoverage*1.80
		if p.Biome == "desert" {
			forestThresh += 0.34
		}
		fCount := 0
		for r := 1; r < fullRows-1; r++ {
			for c := 1; c < fullCols-1; c++ {
				if !canPlace(c, r) {
					continue
				}
				sc, sr := c, r
				if p.Symmetry != mapfmt.SymmetryNone && !inCenterBox(c, r) {
					tc, tr := symCell(c, r)
					if tr*fullCols+tc < r*fullCols+c {
						sc, sr = tc, tr
					}
				}
				mn := FBM2D((float64(sc)+seedOffX*1.1)*forestFreq, (float64(sr)+seedOffY*1.1)*forestFreq, p.Seed+701, 3)
				if mn > forestThresh {
					features[r*fullCols+c] = 'f'
					fCount++
				}
			}
		}
		if fCount < 6 && p.ForestCoverage > 0.05 && p.Biome != "desert" {
			for r := 2; r < fullRows-2 && fCount < 8; r++ {
				for c := 2; c < fullCols-2 && fCount < 8; c++ {
					if canPlace(c, r) {
						paintFeature(c, r, 'f')
						fCount += 2
					}
				}
			}
		}
	}

	// 5. Rocks ('r'), Boulders ('b'), Multi-Terrace Rolling Hills ('h'), and Biome Surface Hints.
	for r := 1; r < fullRows-1; r++ {
		for c := 1; c < fullCols-1; c++ {
			if !canPlace(c, r) {
				continue
			}
			if p.Symmetry != mapfmt.SymmetryNone && !inCenterBox(c, r) {
				tc, tr := symCell(c, r)
				if !inCenterBox(tc, tr) && tr*fullCols+tc < r*fullCols+c {
					continue
				}
			}
			idx := r*fullCols + c
			rockP := 0.028 * p.ObstacleDensity
			boulderP := 0.044 * p.ObstacleDensity
			if p.Biome == "desert" || p.Biome == "volcanic" {
				rockP *= 1.4
				boulderP *= 1.35
			}
			roll := nextRand()
			if isFlat(c, r) && roll < rockP {
				paintFeature(c, r, 'r')
				continue
			}
			if isFlat(c, r) && roll < boulderP {
				paintFeature(c, r, 'b')
				continue
			}
			hn := FBM2D(float64(c)*scale*1.7, float64(r)*scale*1.7, p.Seed+811, 2)
			if hn > 0.20 && heights[idx] >= 1 {
				paintFeature(c, r, 'h')
				continue
			}
			mn := FBM2D((float64(c)+seedOffX)*scale*1.3, (float64(r)+seedOffY)*scale*1.3, p.Seed+707, 3)
			switch p.Biome {
			case "temperate", "zstyle":
				if heights[idx] == 0 && mn > 0.22 {
					paintFeature(c, r, 'M')
				} else if heights[idx] == 0 && mn > 0.08 {
					paintFeature(c, r, 'm')
				} else if int(heights[idx]) >= maxLvl && maxLvl >= 3 && hn > 0.08 {
					paintFeature(c, r, 'n')
				}
			case "arctic":
				if heights[idx] == 0 && mn > 0.34 {
					paintFeature(c, r, 'm')
				}
			case "desert":
				if heights[idx] == 0 && mn < -0.22 {
					paintFeature(c, r, 's')
				}
			case "volcanic":
				if heights[idx] <= 1 && mn > 0.18 {
					paintFeature(c, r, 'x')
				}
			}
		}
	}

	enforceOuterSym()
}

// buildHybridPinwheelBlocks partitions the full map into:
//  1. An exact rot180-symmetric outer ring of kOuter territory blocks (via 4 pinwheel rectangles around CenterBox),
//  2. kCenterZones (1 to 50% of total zones) distinct, unmistakably asymmetric territory blocks strictly inside CenterBox.
func buildHybridPinwheelBlocks(
	fullCols, fullRows, targetSectors, kCenterZones, cellSize int,
	hq0, hq1 [2]int,
	cc0, cc1, cr0, cr1 int,
	nextRand func() float64,
	randInt func(int) int,
) []zMacroBlock {
	_ = hq1
	minOuter := maxInt(4, 2*((kCenterZones+1)/2)) // guarantees kCenterZones <= 50% of total zones!
	wantOuter := targetSectors - kCenterZones
	if wantOuter < minOuter {
		wantOuter = minOuter
	}
	if wantOuter%2 != 0 {
		// Round to even so outer blocks form exact rot180 pairs while keeping kCenter <= 50% of total.
		if wantOuter-1 >= minOuter && wantOuter-1 >= kCenterZones {
			wantOuter--
		} else {
			wantOuter++
		}
	}
	if wantOuter < kCenterZones {
		wantOuter = kCenterZones
		if wantOuter%2 != 0 {
			wantOuter++
		}
	}
	halfOuter := maxInt(2, wantOuter/2)

	// Pinwheel Strip A: [0 .. cc1-1] x [0 .. cr0-1]  (rot180 twin A': [cc0 .. fullCols-1] x [cr1 .. fullRows-1])
	// Pinwheel Strip B: [0 .. cc0-1] x [cr0 .. fullRows-1] (rot180 twin B': [cc1 .. fullCols-1] x [0 .. cr1-1])
	areaA := cc1 * cr0
	areaB := cc0 * (fullRows - cr0)
	mA := clampInt(int(math.Round(float64(halfOuter)*float64(areaA)/float64(maxInt(1, areaA+areaB)))), 1, halfOuter-1)
	mB := halfOuter - mA

	minDim := 4
	if cellSize <= 16 {
		minDim = 4
	}

	rectsA := splitRectBalanced(0, cc1-1, 0, cr0-1, mA, minDim, nextRand)
	rectsB := splitRectBalanced(0, cc0-1, cr0, fullRows-1, mB, minDim, nextRand)

	var blocks []zMacroBlock
	addOuterPair := func(rc [4]int) {
		id0 := len(blocks)
		id1 := id0 + 1
		t0 := fullCols - 1 - rc[1]
		t1 := fullCols - 1 - rc[0]
		tr0 := fullRows - 1 - rc[3]
		tr1 := fullRows - 1 - rc[2]
		blocks = append(blocks,
			zMacroBlock{
				id: id0, c0: rc[0], c1: rc[1], r0: rc[2], r1: rc[3],
				hqPlayer: -1, isCenterPrize: false, twinID: id1,
			},
			zMacroBlock{
				id: id1, c0: t0, c1: t1, r0: tr0, r1: tr1,
				hqPlayer: -1, isCenterPrize: false, twinID: id0,
			},
		)
	}
	for _, rc := range rectsA {
		addOuterPair(rc)
	}
	for _, rc := range rectsB {
		addOuterPair(rc)
	}

	// Assign HQ 0 to its containing outer block, and HQ 1 to that block's exact rot180 twin!
	hq0BI := -1
	bestHQDist := 1e18
	for bi := range blocks {
		b := &blocks[bi]
		if hq0[0] >= b.c0 && hq0[0] <= b.c1 && hq0[1] >= b.r0 && hq0[1] <= b.r1 {
			hq0BI = bi
			break
		}
		mc := 0.5 * float64(b.c0+b.c1)
		mr := 0.5 * float64(b.r0+b.r1)
		if d := math.Hypot(float64(hq0[0])-mc, float64(hq0[1])-mr); d < bestHQDist {
			bestHQDist = d
			hq0BI = bi
		}
	}
	if hq0BI >= 0 {
		blocks[hq0BI].isHQ = true
		blocks[hq0BI].hqPlayer = 0
		twinBI := blocks[hq0BI].twinID
		if twinBI >= 0 && twinBI != hq0BI {
			blocks[twinBI].isHQ = true
			blocks[twinBI].hqPlayer = 1
		}
	}

	// Subdivide CenterBox [cc0..cc1-1] x [cr0..cr1-1] into kCenterZones unmistakably asymmetric blocks!
	centerRects := splitRectAsymmetric(cc0, cc1-1, cr0, cr1-1, kCenterZones, minDim, nextRand, randInt)
	for _, rc := range centerRects {
		cid := len(blocks)
		blocks = append(blocks, zMacroBlock{
			id: cid, c0: rc[0], c1: rc[1], r0: rc[2], r1: rc[3],
			hqPlayer: -1, isCenterPrize: true, twinID: cid,
		})
	}

	return blocks
}

func splitRectBalanced(c0, c1, r0, r1, count, minDim int, nextRand func() float64) [][4]int {
	if count <= 1 {
		return [][4]int{{c0, c1, r0, r1}}
	}
	w := c1 - c0 + 1
	h := r1 - r0 + 1
	if w < 2*minDim && h < 2*minDim {
		return [][4]int{{c0, c1, r0, r1}}
	}
	k1 := count / 2
	k2 := count - k1
	baseFrac := float64(k1) / float64(count)
	jit := (nextRand() - 0.5) * 0.08
	frac := clampFloat(baseFrac+jit, 0.30, 0.70)

	splitHoriz := h > w
	if w >= 2*minDim && h < 2*minDim {
		splitHoriz = false
	} else if h >= 2*minDim && w < 2*minDim {
		splitHoriz = true
	}

	if !splitHoriz {
		cut := clampInt(c0+int(math.Round(float64(w)*frac)), c0+minDim, c1-minDim+1)
		if cut <= c0 || cut > c1 {
			return [][4]int{{c0, c1, r0, r1}}
		}
		left := splitRectBalanced(c0, cut-1, r0, r1, k1, minDim, nextRand)
		right := splitRectBalanced(cut, c1, r0, r1, k2, minDim, nextRand)
		return append(left, right...)
	}
	cut := clampInt(r0+int(math.Round(float64(h)*frac)), r0+minDim, r1-minDim+1)
	if cut <= r0 || cut > r1 {
		return [][4]int{{c0, c1, r0, r1}}
	}
	top := splitRectBalanced(c0, c1, r0, cut-1, k1, minDim, nextRand)
	bot := splitRectBalanced(c0, c1, cut, r1, k2, minDim, nextRand)
	return append(top, bot...)
}

// splitRectAsymmetric partitions CenterBox into `count` distinct rectangles using deliberately
// off-center ratios (36%/64%) and staggered perpendicular T-junctions so the central region is
// visibly asymmetric from its zone borders alone (never accidentally rot180-symmetric).
func splitRectAsymmetric(c0, c1, r0, r1, count, minDim int, nextRand func() float64, randInt func(int) int) [][4]int {
	var rec func(x0, x1, y0, y1, cnt, depth int, biasHigh bool, preferVert bool) [][4]int
	rec = func(x0, x1, y0, y1, cnt, depth int, biasHigh bool, preferVert bool) [][4]int {
		if cnt <= 1 {
			return [][4]int{{x0, x1, y0, y1}}
		}
		w := x1 - x0 + 1
		h := y1 - y0 + 1
		canV := w >= 2*minDim
		canH := h >= 2*minDim
		if !canV && !canH {
			return [][4]int{{x0, x1, y0, y1}}
		}

		// Prefer unequal counts (e.g. 4 -> 1+3 T-compound 50% of the time, or staggered 2+2!)
		k1 := cnt / 2
		if cnt == 4 && randInt(2) == 0 && (w >= 3*minDim || h >= 3*minDim) {
			k1 = 1
		} else if cnt == 6 && randInt(2) == 0 {
			k1 = 2
		}
		k2 := cnt - k1
		if biasHigh && k1 != k2 {
			k1, k2 = k2, k1
		}

		// Off-center cut fraction so divider never passes symmetrically through the center!
		var frac float64
		if k1 == k2 {
			if biasHigh {
				frac = 0.61 + nextRand()*0.05
			} else {
				frac = 0.34 + nextRand()*0.05
			}
		} else {
			frac = clampFloat(float64(k1)/float64(cnt)+(nextRand()-0.5)*0.06, 0.28, 0.72)
		}

		doVert := preferVert
		if w > h+minDim {
			doVert = true
		} else if h > w+minDim {
			doVert = false
		}
		if doVert && !canV {
			doVert = false
		} else if !doVert && !canH {
			doVert = true
		}

		if doVert {
			minLeft := minDim
			minRight := minDim
			cut := clampInt(x0+int(math.Round(float64(w)*frac)), x0+minLeft, x1-minRight+1)
			if cut == (x0+x1+1)/2 && cut+1 <= x1-minRight+1 {
				cut++ // nudge off exact center midline!
			} else if cut == (x0+x1+1)/2 && cut-1 >= x0+minLeft {
				cut--
			}
			// Children get OPPOSITE biasHigh and perpendicular axis preference -> staggered T-junctions!
			left := rec(x0, cut-1, y0, y1, k1, depth+1, false, !doVert)
			right := rec(cut, x1, y0, y1, k2, depth+1, true, (depth%2 == 1))
			return append(left, right...)
		}

		cut := clampInt(y0+int(math.Round(float64(h)*frac)), y0+minDim, y1-minDim+1)
		if cut == (y0+y1+1)/2 && cut+1 <= y1-minDim+1 {
			cut++
		} else if cut == (y0+y1+1)/2 && cut-1 >= y0+minDim {
			cut--
		}
		top := rec(x0, x1, y0, cut-1, k1, depth+1, false, !doVert)
		bot := rec(x0, x1, cut, y1, k2, depth+1, true, (depth%2 == 1))
		return append(top, bot...)
	}

	return rec(c0, c1, r0, r1, count, 0, randInt(2) == 1, randInt(2) == 1)
}
