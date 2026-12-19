package terrain_test

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestNavGridClearanceWadingComponentsAndDynamicUpdate(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Build a 128x64 test map split N-S by a water river:
	//   - North half (y < 32): shallow ford of depth 0.95u (passable for M/L/XL, blocked for S!)
	//   - South half (y >= 32): deep river of depth 2.6u (blocked for ALL classes)
	const W, H = 128, 64
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "nav_test",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	waterID, _ := gd.Surfaces.SurfaceID("water")
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 4.0
			bankT := 1.0 - vec.Smoothstep(8.0, 18.0, absF(float64(x)-64.0))
			if bankT > 0 {
				deepT := vec.Smoothstep(28.0, 34.0, float64(y))
				bed := vec.Lerp(1.05, -0.6, deepT) // north: 0.95u shallow ford; south: 2.6u deep river
				h = vec.Lerp(4.0, bed, bankT)
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx, wy := cx*2+1, cy*2+1
			if pkg.Heights[wy*W+wx] < 2.0 {
				pkg.Surfaces[cy*sw+cx] = waterID
			}
		}
	}

	// Add a static rock outcrop blocking the middle of the shallow ford (64, 15)
	rock := terrain.ObstacleFootprint{Pos: vec.V2(64, 15), Radius: 10.0}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, []terrain.ObstacleFootprint{rock})

	ciS := terrain.ClassIndex(data.SizeS)
	ciL := terrain.ClassIndex(data.SizeL)

	westX, westY := ng.WorldToCell(vec.V2(24, 16))
	eastX, eastY := ng.WorldToCell(vec.V2(104, 16))

	// 1. Light tank (S) cannot cross either the 0.95u ford or the deep south channel
	if ng.SameComponent(ciS, westX, westY, eastX, eastY) {
		t.Fatalf("expected class S to be split across 0.95u river (wadeDepth 0.75)")
	}
	// 2. Heavy tank (L) is initially blocked at the ford by the huge rock outcrop (radius 10 across y=5..25)
	if ng.SameComponent(ciL, westX, westY, eastX, eastY) {
		t.Fatalf("expected class L to be blocked across ford while rock outcrop is intact")
	}

	// 3. Destroy the rock outcrop -> local UpdateStaticObstacles must immediately open the ford for L!
	ng.UpdateStaticObstacles(50, 2, 78, 28, nil)
	if !ng.SameComponent(ciL, westX, westY, eastX, eastY) {
		t.Fatalf("expected class L to connect across 0.95u ford once rock outcrop is destroyed")
	}
	// S must STILL be unable to cross the 0.95u ford
	if ng.SameComponent(ciS, westX, westY, eastX, eastY) {
		t.Fatalf("expected class S to remain unable to cross 0.95u ford even after rock removal")
	}

	// 4. NearestInComponent snaps a click inside deep water to the west bank in S's component
	westComp := ng.ComponentAt(ciS, westX, westY)
	sx, sy, ok := ng.NearestInComponent(ciS, vec.V2(64, 48), westComp, 24)
	if !ok {
		t.Fatalf("expected NearestInComponent to snap deep-water click onto reachable west shore")
	}
	snapPos := ng.CellCenter(sx, sy)
	if snapPos.X >= 58 {
		t.Fatalf("expected snapped west-component shoreline cell to be west of river (<58), got %.1f", snapPos.X)
	}
}

func TestNavGridWheeledAndAllUnitMobilityProfiles(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Verify unit-to-nav-class mapping for every mobility archetype in units.json.
	expectNav := map[string]int{
		"grunt_robot":          terrain.NavXS,
		"rocket_robot":         terrain.NavXS,
		"sniper_robot":         terrain.NavXS,
		"light_tank":           terrain.NavS,
		"medium_tank":          terrain.NavM,
		"artillery":            terrain.NavS,
		"heavy_tank":           terrain.NavL,
		"long_range_artillery": terrain.NavM,
		"missile_launcher":     terrain.NavM,
		"scout_buggy":          terrain.NavSWheeled,
	}
	for key, wantCI := range expectNav {
		uDef, ok := gd.Units.Units[key]
		if !ok {
			t.Fatalf("missing unit %q in units.json", key)
		}
		if got := terrain.UnitNavClass(uDef); got != wantCI {
			t.Fatalf("UnitNavClass(%q) = %d, want %d", key, got, wantCI)
		}
	}

	// Build a 128x96 map:
	//   - Left region (x < 40): flat dry test strips for road, mud, marsh, sand
	//   - Middle N-S river (x=64) with 3 depth bands:
	//       y in [8..28]:  depth 0.36u (all classes pass, including scout_buggy 0.55)
	//       y in [36..58]: depth 0.58u (light_tank 0.75 & missile_launcher 0.70 pass; scout_buggy 0.55 blocked!)
	//       y in [66..88]: depth 0.76u (medium_tank 0.95 & heavy_tank 1.05 pass; scout_buggy, light_tank, missile_launcher blocked!)
	const W, H = 128, 96
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "wheeled_nav_test",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	waterID, _ := gd.Surfaces.SurfaceID("water")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	mudID, _ := gd.Surfaces.SurfaceID("mud")
	marshID, _ := gd.Surfaces.SurfaceID("marsh")
	sandID, _ := gd.Surfaces.SurfaceID("sand")

	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 4.0
			bankT := 1.0 - vec.Smoothstep(6.0, 14.0, absF(float64(x)-64.0))
			if bankT > 0 {
				var depth float64
				switch {
				case y < 32:
					depth = 0.36
				case y < 62:
					depth = 0.58
				default:
					depth = 0.76
				}
				bed := 2.0 - depth
				h = vec.Lerp(4.0, bed, bankT)
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx, wy := cx*2+1, cy*2+1
			if pkg.Heights[wy*W+wx] < 2.0 {
				pkg.Surfaces[cy*sw+cx] = waterID
				continue
			}
			if wx >= 8 && wx <= 36 {
				switch {
				case wy >= 8 && wy < 24:
					pkg.Surfaces[cy*sw+cx] = roadID
				case wy >= 28 && wy < 44:
					pkg.Surfaces[cy*sw+cx] = mudID
				case wy >= 48 && wy < 64:
					pkg.Surfaces[cy*sw+cx] = marshID
				case wy >= 68 && wy < 84:
					pkg.Surfaces[cy*sw+cx] = sandID
				}
			}
		}
	}

	ter := terrain.New(pkg, gd)
	treeDef := gd.Obstacles.Obstacles["tree"]
	treeMask := terrain.ClassMaskForObstacle(treeDef.CrushClasses, treeDef.PassClasses)
	treeObs := terrain.ObstacleFootprint{
		Pos:            vec.V2(104, 48),
		Radius:         1.5,
		BlockClassMask: treeMask,
	}
	ng := terrain.NewNavGrid(ter, []terrain.ObstacleFootprint{treeObs})

	// 1. ActiveClasses: 0..4 plus wheeled S (scout_buggy) are active; wheeled M & L (no units) are inactive.
	if !ng.ActiveClasses[terrain.NavSWheeled] {
		t.Fatalf("expected NavSWheeled to be active")
	}
	if ng.ActiveClasses[terrain.NavMWheeled] || ng.ActiveClasses[terrain.NavLWheeled] {
		t.Fatalf("expected NavMWheeled and NavLWheeled to remain inactive while only scout_buggy is wheeled")
	}

	// 2. Surface MoveCost differentiates foot, tracks (shared across S/M/L/XL), and wheels accurately.
	checkCost := func(name string, pos vec.Vec2, ci int) float64 {
		cx, cy := ng.WorldToCell(pos)
		c := ng.MoveCost(ci, cx, cy)
		if c <= 0 {
			t.Fatalf("%s cost for ci=%d must be > 0, got %v", name, ci, c)
		}
		return c
	}
	marshPt := vec.V2(22, 56)
	cMarshXS := checkCost("marsh", marshPt, terrain.NavXS)
	cMarshS := checkCost("marsh", marshPt, terrain.NavS)
	cMarshL := checkCost("marsh", marshPt, terrain.NavL)
	cMarshSW := checkCost("marsh", marshPt, terrain.NavSWheeled)
	cMarshLW := checkCost("marsh", marshPt, terrain.NavLWheeled)
	if !(cMarshXS < cMarshS && cMarshL < cMarshSW) {
		t.Fatalf("expected marsh MoveCost foot < tracks < wheels, got XS=%.3f S=%.3f L=%.3f SW=%.3f",
			cMarshXS, cMarshS, cMarshL, cMarshSW)
	}
	if absF(cMarshS-cMarshL) > 1e-6 {
		t.Fatalf("expected tracked S and tracked L to share marsh surface cost, got %.3f vs %.3f", cMarshS, cMarshL)
	}
	if absF(cMarshSW-cMarshLW) > 1e-6 {
		t.Fatalf("expected wheeled S and wheeled L to share marsh surface cost, got %.3f vs %.3f", cMarshSW, cMarshLW)
	}

	mudPt := vec.V2(22, 36)
	if ng.MoveCost(terrain.NavSWheeled, 11, 18) <= ng.MoveCost(terrain.NavS, 11, 18) {
		t.Fatalf("expected wheeled S mud cost > tracked S mud cost")
	}
	_ = mudPt
	sandPt := vec.V2(22, 76)
	sx, sy := ng.WorldToCell(sandPt)
	if ng.MoveCost(terrain.NavSWheeled, sx, sy) <= ng.MoveCost(terrain.NavS, sx, sy) {
		t.Fatalf("expected wheeled S sand cost > tracked S sand cost")
	}
	roadPt := vec.V2(22, 16)
	rx, ry := ng.WorldToCell(roadPt)
	cRoadXS := ng.MoveCost(terrain.NavXS, rx, ry)
	cRoadS := ng.MoveCost(terrain.NavS, rx, ry)
	cRoadSW := ng.MoveCost(terrain.NavSWheeled, rx, ry)
	if !(cRoadSW < cRoadS && cRoadS < cRoadXS) {
		t.Fatalf("expected vehicle road preference MoveCost wheels < tracks < foot, got SW=%.3f S=%.3f XS=%.3f",
			cRoadSW, cRoadS, cRoadXS)
	}

	// 3. Per-class wading depths block wheeled units from tracked-only fords.
	shallowX, shallowY := ng.WorldToCell(vec.V2(64, 18)) // 0.36u
	midX, midY := ng.WorldToCell(vec.V2(64, 48))         // 0.58u
	deepX, deepY := ng.WorldToCell(vec.V2(64, 78))       // 0.76u

	if !ng.Passable(terrain.NavSWheeled, shallowX, shallowY) {
		t.Fatalf("expected scout_buggy (NavSWheeled, wade 0.55) to pass 0.36u shallow ford")
	}
	if ng.Passable(terrain.NavSWheeled, midX, midY) {
		t.Fatalf("expected scout_buggy (NavSWheeled, wade 0.55) to be blocked by 0.58u ford")
	}
	if !ng.Passable(terrain.NavS, midX, midY) {
		t.Fatalf("expected light_tank (NavS, wade 0.75) to pass 0.58u ford")
	}
	if ng.Passable(terrain.NavS, deepX, deepY) {
		t.Fatalf("expected light_tank (NavS, wade 0.75) to be blocked by 0.76u ford")
	}
	if !ng.Passable(terrain.NavL, deepX, deepY) {
		t.Fatalf("expected tracked heavy/MLRS (NavL, wade >=1.05) to pass 0.76u ford")
	}

	// 4. Tree crushing: tracked L/XL crush, foot XS weaves, wheeled L (missile_launcher) is BLOCKED.
	tx, ty := ng.WorldToCell(vec.V2(104, 48))
	if !ng.Passable(terrain.NavXS, tx, ty) {
		t.Fatalf("expected NavXS robot to pass through tree")
	}
	if !ng.Passable(terrain.NavL, tx, ty) {
		t.Fatalf("expected tracked NavL to crush through tree")
	}
	if ng.Passable(terrain.NavLWheeled, tx, ty) {
		t.Fatalf("expected wheeled NavLWheeled (missile_launcher) to be blocked by tree")
	}

	// 5. Heavy wreck detouring: NavLWheeled detours wrecks and rejects LOS across them; tracked NavL can push through.
	ng.SetWreckFootprints([]terrain.WreckFootprint{{Pos: vec.V2(104, 18), Radius: 2.0, Mass: 85.0}})
	wx, wy := ng.WorldToCell(vec.V2(104, 18))
	if ng.MoveCost(terrain.NavLWheeled, wx, wy) <= ng.MoveCost(terrain.NavL, wx, wy)+5.0 {
		t.Fatalf("expected NavLWheeled to pay strong wreck detour penalty vs tracked NavL (got %.2f vs %.2f)",
			ng.MoveCost(terrain.NavLWheeled, wx, wy), ng.MoveCost(terrain.NavL, wx, wy))
	}
	if ng.HasLineOfSight(terrain.NavLWheeled, vec.V2(94, 18), vec.V2(114, 18)) {
		t.Fatalf("expected NavLWheeled HasLineOfSight to reject straight chord across heavy wreck")
	}
	if !ng.HasLineOfSight(terrain.NavL, vec.V2(94, 18), vec.V2(114, 18)) {
		t.Fatalf("expected tracked NavL HasLineOfSight to allow pushing through wreck")
	}
}

func TestNavGridCatchesOnePixelCliffStep(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	// Reproduce a sharp 1-pixel vertical step (9.52 -> 10.47, dh=0.95 > MaxSlope 0.65)
	// where integer central-difference SlopeAt averages to ~0.50 while bilinear SlopeAt(31.5, y) is 0.95.
	const W, H = 64, 64
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "one_pixel_step",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if x <= 31 {
				pkg.Heights[y*W+x] = 9.52
			} else {
				pkg.Heights[y*W+x] = 10.47
			}
		}
	}

	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)

	if len(ter.CliffSegments) == 0 {
		t.Fatalf("expected traceCliffsAt to detect 1-pixel 0.95u vertical ledge")
	}
	cx, cy := ng.WorldToCell(vec.V2(31.0, 32.0))
	idx := cy*ng.Cols + cx
	if !ng.BaseBlocked[idx] {
		t.Fatalf("expected NavGrid.BaseBlocked to flag 1-pixel 0.95u vertical ledge (CellSlope=%.2f)", ng.CellSlope[idx])
	}
	if ng.SameComponent(terrain.NavL, 8, 16, 24, 16) {
		t.Fatalf("expected NavL to be split across full-height 1-pixel 0.95u cliff step")
	}
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestLocomotionSwampLavaSlopeAndShallowRiverbed(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	const W, H = 96, 96
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "locomotion_rules",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for i := range pkg.Heights {
		pkg.Heights[i] = 4.0
	}
	swampID, _ := gd.Surfaces.SurfaceID("swamp")
	lavaID, _ := gd.Surfaces.SurfaceID("lava")
	gravelID, _ := gd.Surfaces.SurfaceID("gravel_road")
	mudID, _ := gd.Surfaces.SurfaceID("mud")

	// Paint swamp patch at x=[8..24], y=[8..24]; lava patch at x=[32..48], y=[8..24].
	// Paint shallow ford (depth 0.35u -> h=1.65) with gravel_road at x=[8..24], y=[36..52]
	// and mud at x=[32..48], y=[36..52].
	// Build two ramps at y=[64..88]:
	//   - x=[8..28]: slope 0.58 (> wheels 0.55*0.92, <= tracks 0.70*0.92)
	//   - x=[48..68]: slope 0.74 (> tracks 0.70*0.92, <= foot 0.88*0.92)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if y >= 34 && y <= 54 && ((x >= 6 && x <= 26) || (x >= 30 && x <= 50)) {
				pkg.Heights[y*W+x] = 1.65
			}
			if y >= 64 && y <= 88 {
				if x >= 8 && x <= 28 {
					pkg.Heights[y*W+x] = float32(4.0 + float64(x-8)*0.58)
				} else if x > 28 && x < 48 {
					pkg.Heights[y*W+x] = float32(4.0 + 20.0*0.58)
				} else if x >= 48 && x <= 68 {
					pkg.Heights[y*W+x] = float32(4.0 + 20.0*0.58 + float64(x-48)*0.74)
				} else if x > 68 {
					pkg.Heights[y*W+x] = float32(4.0 + 20.0*0.58 + 20.0*0.74)
				}
			}
		}
	}
	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			idx := cy*sw + cx
			switch {
			case wy >= 8 && wy <= 24 && wx >= 8 && wx <= 24:
				pkg.Surfaces[idx] = swampID
			case wy >= 8 && wy <= 24 && wx >= 32 && wx <= 48:
				pkg.Surfaces[idx] = lavaID
			case wy >= 34 && wy <= 54 && wx >= 6 && wx <= 26:
				pkg.Surfaces[idx] = gravelID
			case wy >= 34 && wy <= 54 && wx >= 30 && wx <= 50:
				pkg.Surfaces[idx] = mudID
			}
		}
	}

	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)

	// 1. Swamp blocks wheels (speed=0) while allowing foot & tracks.
	swX, swY := ng.WorldToCell(vec.V2(16, 16))
	if ng.Passable(terrain.NavSWheeled, swX, swY) {
		t.Fatalf("expected swamp (wheels=0) to block wheeled units")
	}
	if !ng.Passable(terrain.NavXS, swX, swY) || !ng.Passable(terrain.NavS, swX, swY) {
		t.Fatalf("expected swamp to remain passable for foot and tracked units")
	}

	// 2. Lava is passable (>0 speed) for all locomotions, carries heavy DPS cost, and blocks safe LOS shortcutting.
	lvX, lvY := ng.WorldToCell(vec.V2(40, 16))
	if !ng.Passable(terrain.NavXS, lvX, lvY) || !ng.Passable(terrain.NavSWheeled, lvX, lvY) || !ng.Passable(terrain.NavS, lvX, lvY) {
		t.Fatalf("expected lava to be passable for foot, wheels, and tracks")
	}
	if c := ng.MoveCost(terrain.NavS, lvX, lvY); c < 30.0 {
		t.Fatalf("expected lava MoveCost to include heavy DPS avoidance (>30), got %.2f", c)
	}
	if ng.HasLineOfSight(terrain.NavS, vec.V2(28, 16), vec.V2(56, 16)) {
		t.Fatalf("expected HasLineOfSight not to string-pull safe paths straight across lava")
	}

	// 3. Shallow riverbed combines underlying terrain speed with water depth: gravel ford beats mud ford.
	gfX, gfY := ng.WorldToCell(vec.V2(16, 44))
	mfX, mfY := ng.WorldToCell(vec.V2(40, 44))
	if ng.MoveCost(terrain.NavS, gfX, gfY) >= ng.MoveCost(terrain.NavS, mfX, mfY) {
		t.Fatalf("expected shallow gravel_road ford cost < shallow mud ford cost (%.2f vs %.2f)",
			ng.MoveCost(terrain.NavS, gfX, gfY), ng.MoveCost(terrain.NavS, mfX, mfY))
	}

	// 4. Locomotion slope limits: 0.58 ramp blocks wheels, passes tracks & foot; 0.74 ramp blocks tracks, passes foot.
	r1X, r1Y := ng.WorldToCell(vec.V2(18, 76))
	if ng.Passable(terrain.NavSWheeled, r1X, r1Y) {
		t.Fatalf("expected 0.58 slope ramp to block wheels (maxSlope 0.55)")
	}
	if !ng.Passable(terrain.NavS, r1X, r1Y) || !ng.Passable(terrain.NavXS, r1X, r1Y) {
		t.Fatalf("expected 0.58 slope ramp to pass tracks (0.70) and foot (0.88)")
	}
	r2X, r2Y := ng.WorldToCell(vec.V2(58, 76))
	if ng.Passable(terrain.NavS, r2X, r2Y) || ng.Passable(terrain.NavSWheeled, r2X, r2Y) {
		t.Fatalf("expected 0.74 slope ramp to block tracks (0.70) and wheels (0.55)")
	}
	if !ng.Passable(terrain.NavXS, r2X, r2Y) {
		t.Fatalf("expected 0.74 slope ramp to pass foot (0.88)")
	}
}
