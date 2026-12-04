package sim

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// BuildPathMazeGauntlet constructs a 448x448 cliff-carved 11x11 labyrinth (-scene path_maze) with
// many tight turns, narrow ~19u canyon corridors, variable rough terrain (grass, mud, rubble, rock,
// shallow puddles), and light braided shortcuts. A smaller 6-vehicle crew spawns deep inside the
// center of the maze and must solve its way out to the farthest map corner (chosen by BFS maze
// graph distance) without hand-holding interim waypoints.
func BuildPathMazeGauntlet(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, []PathGauntletGroup, error) {
	const (
		gridN     = 11 // 11x11 logical maze cells -> many winding turns
		cellPitch = 38 // world units per logical cell
		margin    = 15
		W         = gridN*cellPitch + margin*2 // 448 (clean multiple of 32)
		H         = gridN*cellPitch + margin*2 // 448
	)
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 1.9
	cliffH := waterLevel + 10.6

	// Deterministic LCG for maze carving & terrain variety
	rng := uint64(seed*6364136223846793005 + 1442695040888963407)
	nextU := func() uint64 {
		rng = rng*6364136223846793005 + 1442695040888963407
		return rng >> 16
	}
	nextF := func() float64 {
		return float64(nextU()&0xFFFFFF) / float64(0x1000000)
	}

	// Carve a spanning-tree labyrinth using iterative randomized DFS starting at center (5,5)
	// openDir bits: 0=N, 1=E, 2=S, 3=W
	var open [gridN][gridN]uint8
	var visited [gridN][gridN]bool
	type cell struct{ x, y int }
	dx := [4]int{0, 1, 0, -1}
	dy := [4]int{-1, 0, 1, 0}
	opp := [4]uint8{2, 3, 0, 1}

	startCell := cell{gridN / 2, gridN / 2}
	stack := []cell{startCell}
	visited[startCell.y][startCell.x] = true
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		var dirs [4]int
		nDirs := 0
		for d := 0; d < 4; d++ {
			nx, ny := cur.x+dx[d], cur.y+dy[d]
			if nx >= 0 && nx < gridN && ny >= 0 && ny < gridN && !visited[ny][nx] {
				dirs[nDirs] = d
				nDirs++
			}
		}
		if nDirs == 0 {
			stack = stack[:len(stack)-1]
			continue
		}
		pick := dirs[int(nextU())%nDirs]
		nx, ny := cur.x+dx[pick], cur.y+dy[pick]
		open[cur.y][cur.x] |= 1 << uint(pick)
		open[ny][nx] |= 1 << opp[pick]
		visited[ny][nx] = true
		stack = append(stack, cell{nx, ny})
	}

	// Braid ~7% of walls (a few tactical alternate branches so witty robots can choose smart routes
	// without collapsing the labyrinth into a trivial straight shot).
	for gy := 0; gy < gridN; gy++ {
		for gx := 0; gx < gridN; gx++ {
			if gx+1 < gridN && (open[gy][gx]&(1<<1)) == 0 && nextF() < 0.07 {
				open[gy][gx] |= 1 << 1
				open[gy][gx+1] |= 1 << 3
			}
			if gy+1 < gridN && (open[gy][gx]&(1<<2)) == 0 && nextF() < 0.07 {
				open[gy][gx] |= 1 << 2
				open[gy+1][gx] |= 1 << 0
			}
		}
	}

	// BFS from center cell to find the deepest/longest-path map corner so the escape guarantees many turns!
	var dist [gridN][gridN]int
	for gy := 0; gy < gridN; gy++ {
		for gx := 0; gx < gridN; gx++ {
			dist[gy][gx] = -1
		}
	}
	dist[startCell.y][startCell.x] = 0
	q := []cell{startCell}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		for d := 0; d < 4; d++ {
			if open[cur.y][cur.x]&(1<<uint(d)) == 0 {
				continue
			}
			nx, ny := cur.x+dx[d], cur.y+dy[d]
			if dist[ny][nx] < 0 {
				dist[ny][nx] = dist[cur.y][cur.x] + 1
				q = append(q, cell{nx, ny})
			}
		}
	}
	corners := [4]cell{{0, 0}, {gridN - 1, 0}, {0, gridN - 1}, {gridN - 1, gridN - 1}}
	bestCorner := corners[0]
	for _, c := range corners[1:] {
		if dist[c.y][c.x] > dist[bestCorner.y][bestCorner.x] {
			bestCorner = c
		}
	}

	cellWorldCenter := func(gx, gy int) vec.Vec2 {
		return vec.V2(
			float64(margin)+float64(gx)*cellPitch+cellPitch*0.5,
			float64(margin)+float64(gy)*cellPitch+cellPitch*0.5,
		)
	}

	// Collect all carved corridor segments (center-to-center) for smooth distance-field cliff carving
	type seg struct{ a, b vec.Vec2 }
	var corridors []seg
	for gy := 0; gy < gridN; gy++ {
		for gx := 0; gx < gridN; gx++ {
			c := cellWorldCenter(gx, gy)
			if open[gy][gx]&(1<<1) != 0 {
				corridors = append(corridors, seg{c, cellWorldCenter(gx+1, gy)})
			}
			if open[gy][gx]&(1<<2) != 0 {
				corridors = append(corridors, seg{c, cellWorldCenter(gx, gy+1)})
			}
		}
	}

	segDist := func(p, a, b vec.Vec2) float64 {
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			return p.Dist(a)
		}
		t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
		return p.Dist(a.Add(ab.Scale(t)))
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_path_maze",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	mudID, _ := gd.Surfaces.SurfaceID("mud")
	rockIDSurf, _ := gd.Surfaces.SurfaceID("rock")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")

	centerPt := cellWorldCenter(startCell.x, startCell.y)
	exitCorner := cellWorldCenter(bestCorner.x, bestCorner.y)

	// Shallow wadable puddles in a few off-center rooms for terrain variety (depth ~0.40u, safe for all classes)
	puddles := []vec.Vec2{
		cellWorldCenter(2, 2),
		cellWorldCenter(8, 3),
		cellWorldCenter(3, 8),
		cellWorldCenter(7, 7),
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		for x := 0; x < W; x++ {
			fx := float64(x)
			p := vec.V2(fx, fy)

			// Distance to nearest carved maze corridor (plus slightly wider chambers at center & exit corner)
			minD := 1e9
			for _, s := range corridors {
				if d := segDist(p, s.a, s.b); d < minD {
					minD = d
				}
			}
			corrHalfW := 9.6 // ~19u clear corridor floor -> tight narrow canyon feel while fitting heavy tanks cleanly
			if p.Dist(centerPt) < 17.5 || p.Dist(exitCorner) < 17.0 {
				dRoom := math.Min(p.Dist(centerPt), p.Dist(exitCorner)) - 4.2
				if dRoom < minD {
					minD = dRoom
				}
			}

			// Variable bumpy canyon floor + gentle elevation waves across the maze
			floorVar := 0.72*math.Sin(fx*0.024+0.4)*math.Cos(fy*0.022-0.3) +
				0.30*math.Sin((fx+fy)*0.052) +
				0.15*math.Cos(fx*0.105-fy*0.088)
			floorH := baseH + floorVar

			// Shallow gentle-banked puddles (max depth 0.36u, gentle slope <= 0.30, safe for all classes)
			for _, pud := range puddles {
				if dp := p.Dist(pud); dp < 15.0 {
					pm := 1.0 - vec.Smoothstep(3.5, 14.5, dp)
					floorH = vec.Lerp(floorH, waterLevel-0.36, pm)
				}
			}

			// Steep canyon cliff walls rising smoothly over 3.2u from floorH to cliffH
			wallMask := vec.Smoothstep(corrHalfW-1.2, corrHalfW+2.0, minD)
			topVar := 0.45 * math.Sin(fx*0.04+fy*0.03)
			h := vec.Lerp(floorH, cliffH+topVar, wallMask)
			pkg.Heights[y*W+x] = float32(h)
		}
	}

	// Paint variable canyon surfaces with domain-warped organic mud, rubble, and rocky scree zones
	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			if hv < waterLevel {
				pkg.Surfaces[idx] = waterID
			} else if hv < waterLevel+0.7 {
				pkg.Surfaces[idx] = sandID
			} else if hv > baseH+3.5 {
				pkg.Surfaces[idx] = rockIDSurf
			} else {
				u := wx + 28.0*math.Sin(wy*0.027+0.6)
				v := wy + 28.0*math.Cos(wx*0.025-0.4)
				patch := math.Sin(u*0.028+0.9)*math.Cos(v*0.026-0.5) + 0.45*math.Sin((u-v)*0.044)
				if patch > 0.52 {
					pkg.Surfaces[idx] = rubbleID
				} else if patch < -0.54 {
					pkg.Surfaces[idx] = mudID
				} else if math.Abs(patch) < 0.14 {
					pkg.Surfaces[idx] = rockIDSurf
				}
			}
		}
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	spawnPassable := func(typeKey string, team int, p vec.Vec2, ang float64) uint32 {
		uDef := gd.Units.Units[typeKey]
		ci := terrain.ClassIndex(uDef.Class)
		if cx, cy, ok := w.nav.NearestPassable(ci, p, 12); ok {
			p = w.nav.CellCenter(cx, cy)
		}
		return w.SpawnUnit(typeKey, team, p, ang, false)
	}

	// Smaller 6-vehicle crew deep inside the central maze chamber (1 Heavy, 2 Medium, 3 Light)
	crewIDs := []uint32{
		spawnPassable("heavy_tank", 0, centerPt.Add(vec.V2(0, -4)), -math.Pi*0.5),
		spawnPassable("medium_tank", 0, centerPt.Add(vec.V2(-5.5, 2)), -math.Pi*0.5),
		spawnPassable("medium_tank", 0, centerPt.Add(vec.V2(5.5, 2)), -math.Pi*0.5),
		spawnPassable("light_tank", 0, centerPt.Add(vec.V2(-6.5, 8.5)), -math.Pi*0.5),
		spawnPassable("light_tank", 0, centerPt.Add(vec.V2(0, 8.5)), -math.Pi*0.5),
		spawnPassable("light_tank", 0, centerPt.Add(vec.V2(6.5, 8.5)), -math.Pi*0.5),
	}

	// Single epic escape order: zero interim waypoints, HPA* must solve the entire 11x11 cliff
	// labyrinth from deep inside the center out to the farthest corner!
	w.Enqueue(Command{
		Kind:    CmdMove,
		Player:  0,
		UnitIDs: crewIDs,
		Target:  exitCorner,
		Queue:   false,
	})

	groups := []PathGauntletGroup{
		{Name: "MazeCrew_6Units_CenterToCorner", UnitIDs: crewIDs, Waypoints: []vec.Vec2{centerPt, exitCorner}, AllowRadius: 22.0},
	}
	return w, SandboxCamHint{X: float64(W) * 0.5, Y: float64(H) * 0.5, Zoom: 430}, groups, nil
}

// BuildPathHugeGauntlet constructs a full 2048x2048 maximum-size proving ground (-scene path_huge)
// with natural "normal" RTS terrain: rolling hills, 4 elevated cliff plateaus with ramps, a sweeping
// central river with bridges and fords, 2 lakes, 2 small urban building outposts, ~40 static rocks,
// loose boulders, wrecks, and parked guards. A 10-vehicle mixed crew must travel across all 4 corners.
func BuildPathHugeGauntlet(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, []PathGauntletGroup, error) {
	const W, H = 2048, 2048
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 3.2
	highH := waterLevel + 12.0

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_path_huge",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	mudID, _ := gd.Surfaces.SurfaceID("mud")
	rockIDSurf, _ := gd.Surfaces.SurfaceID("rock")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")

	warpedBlob := func(fx, fy, cx, cy, rx, ry, rotDeg, warpAmp float64) float64 {
		rad := rotDeg * math.Pi / 180.0
		c, s := math.Cos(rad), math.Sin(rad)
		dx, dy := fx-cx, fy-cy
		lx := dx*c + dy*s
		ly := -dx*s + dy*c
		w1 := warpAmp * (math.Sin(fx*0.011+fy*0.008)*0.6 + math.Cos(fx*0.019-fy*0.015)*0.4)
		w2 := warpAmp * (math.Cos(fx*0.009-fy*0.013)*0.6 + math.Sin(fx*0.017+fy*0.021)*0.4)
		d := math.Hypot((lx+w1)/rx, (ly+w2)/ry)
		return 1.0 - vec.Smoothstep(0.86, 1.04, d)
	}

	segDist := func(p, a, b vec.Vec2) float64 {
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			return p.Dist(a)
		}
		t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
		return p.Dist(a.Add(ab.Scale(t)))
	}

	angledRamp := func(fx, fy float64, lowEnd, highEnd vec.Vec2, halfW float64) (float64, float64) {
		ab := highEnd.Sub(lowEnd)
		abLen := ab.Len()
		dir := ab.Scale(1.0 / abLen)
		perp := dir.Perp()
		rel := vec.V2(fx, fy).Sub(lowEnd)
		along := rel.Dot(dir)
		across := math.Abs(rel.Dot(perp))
		if along < -12 || along > abLen+12 || across > halfW+8 {
			return baseH, 0
		}
		latMask := 1.0 - vec.Smoothstep(halfW-4.0, halfW+6.0, across)
		t := vec.Smoothstep(0, abLen*0.76, along)
		endMask := vec.Smoothstep(-10, 4, along) * (1.0 - vec.Smoothstep(abLen-4, abLen+10, along))
		return vec.Lerp(baseH, highH, t), latMask * endMask
	}

	// Sweeping diagonal river curving from N-NW (x~780, y=0) through center (1024,1024) to S-SE (x~1260, y=2048)
	riverCenterX := func(fy float64) float64 {
		t := (fy - 1024.0) / 1024.0
		return 1024.0 + 220.0*t + 110.0*math.Sin(fy*0.0048)
	}

	// 4 natural cliff plateaus with carved ramps
	ramps := []struct {
		low, high vec.Vec2
		halfW     float64
	}{
		// South-Central Plateau (1480, 1520)
		{vec.V2(1320, 1580), vec.V2(1460, 1520), 22.0},
		{vec.V2(1640, 1460), vec.V2(1500, 1520), 22.0},
		// East Ridge (1720, 960)
		{vec.V2(1720, 1140), vec.V2(1720, 980), 22.0},
		{vec.V2(1720, 780), vec.V2(1720, 940), 22.0},
		// North-West Plateau (580, 520)
		{vec.V2(740, 460), vec.V2(600, 520), 22.0},
		{vec.V2(420, 580), vec.V2(560, 520), 22.0},
	}

	// 2 wide dry road bridges across the sweeping river (near the South and North perimeter routes!)
	southBridgeY := 1840.0
	sbx := riverCenterX(southBridgeY)
	southBridgeA, southBridgeB := vec.V2(sbx-64, southBridgeY+8), vec.V2(sbx+64, southBridgeY-8)

	northBridgeY := 220.0
	nbx := riverCenterX(northBridgeY)
	northBridgeA, northBridgeB := vec.V2(nbx-64, northBridgeY-6), vec.V2(nbx+64, northBridgeY+6)

	// Perimeter & diagonal highway segments (visual + speed-bonus roads linking all 4 corners + central river ford)
	cornerSW := vec.V2(140, 1900)
	cornerSE := vec.V2(1900, 1900)
	cornerNE := vec.V2(1900, 140)
	cornerNW := vec.V2(140, 140)
	centerFord := vec.V2(riverCenterX(1024), 1024)
	highways := [][2]vec.Vec2{
		{cornerSW, southBridgeA},
		{southBridgeA, southBridgeB},
		{southBridgeB, cornerSE},
		{cornerSE, vec.V2(1480, 1340)},
		{vec.V2(1480, 1340), centerFord},
		{centerFord, vec.V2(740, 680)},
		{vec.V2(740, 680), cornerNW},
		{cornerNW, northBridgeA},
		{northBridgeA, northBridgeB},
		{northBridgeB, cornerNE},
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		rcx := riverCenterX(fy)
		for x := 0; x < W; x++ {
			fx := float64(x)
			p := vec.V2(fx, fy)

			// 1. Natural rolling macro-terrain (gentle natural hills, slopes <= 0.16)
			undul := 1.15*math.Sin(fx*0.0062+0.3)*math.Cos(fy*0.0058-0.4) +
				0.60*math.Sin((fx+fy)*0.011) +
				0.22*math.Cos(fx*0.027-fy*0.024)
			h := baseH + undul

			// 2. Natural cliff plateaus / ridges (placed well off the 4 corner pads)
			pSC := warpedBlob(fx, fy, 1480, 1520, 130, 95, -18, 22.0)
			pER := warpedBlob(fx, fy, 1720, 960, 88, 145, 8, 20.0)
			pNW := warpedBlob(fx, fy, 580, 520, 125, 92, 22, 22.0)
			pWC := warpedBlob(fx, fy, 420, 1260, 115, 95, -14, 24.0)
			mesaMask := math.Max(math.Max(pSC, pER), math.Max(pNW, pWC))
			if mesaMask > 0 {
				h = math.Max(h, vec.Lerp(baseH, highH+0.4*math.Sin(fx*0.015+fy*0.015), mesaMask))
			}

			// 3. Carve smooth ramps through the traversable plateaus
			for _, rm := range ramps {
				rh, rmMask := angledRamp(fx, fy, rm.low, rm.high, rm.halfW)
				if rmMask > 0 {
					h = vec.Lerp(h, rh, rmMask)
				}
			}

			// 4. Sweeping Central River (deep 2.6u channel + 2 dry bridges + 1 universal shallow crossing + 1 Heavy ford)
			rDist := math.Abs(fx - rcx)
			if rDist < 42.0 {
				chanMask := 1.0 - vec.Smoothstep(12.0, 38.0, rDist)
				h = vec.Lerp(h, baseH, chanMask*0.85)
				bedH := waterLevel - 2.60
				// Universal sandy shallow crossing near center y=980..1080 (depth 0.45u)
				fordCenter := vec.Smoothstep(960, 985, fy) * (1.0 - vec.Smoothstep(1065, 1090, fy))
				bedH = vec.Lerp(bedH, waterLevel-0.45, fordCenter)
				// Heavy-only shallow ford near South crossing y=1910..1970 (depth 1.08u)
				fordSouth := vec.Smoothstep(1895, 1915, fy) * (1.0 - vec.Smoothstep(1965, 1985, fy))
				bedH = vec.Lerp(bedH, waterLevel-1.08, fordSouth)

				dBS := segDist(p, southBridgeA, southBridgeB)
				dBN := segDist(p, northBridgeA, northBridgeB)
				bridgeMask := math.Max(
					1.0-vec.Smoothstep(14.0, 22.0, dBS),
					1.0-vec.Smoothstep(14.0, 22.0, dBN),
				)
				h = vec.Lerp(h, bedH, chanMask*(1.0-bridgeMask))
			}

			// 5. Two scenic deep lakes (away from main highway corners)
			dLake1 := math.Hypot((fx-620)/85.0, (fy-1620)/62.0)
			if dLake1 < 1.35 {
				h = vec.Lerp(h, waterLevel-2.50, 1.0-vec.Smoothstep(0.68, 1.30, dLake1))
			}
			dLake2 := math.Hypot((fx-1420)/78.0, (fy-460)/58.0)
			if dLake2 < 1.35 {
				h = vec.Lerp(h, waterLevel-2.50, 1.0-vec.Smoothstep(0.68, 1.30, dLake2))
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	// Paint natural surfaces (water, sandy shores, highways, rocky highlands, rubble & mud patches)
	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			p := vec.V2(wx, wy)

			if hv < waterLevel {
				pkg.Surfaces[idx] = waterID
			} else if hv < waterLevel+0.85 {
				pkg.Surfaces[idx] = sandID
			} else {
				onRoad := false
				for _, hw := range highways {
					if segDist(p, hw[0], hw[1]) < 14.0 {
						onRoad = true
						break
					}
				}
				if onRoad {
					pkg.Surfaces[idx] = roadID
				} else if hv > baseH+3.5 {
					pkg.Surfaces[idx] = rockIDSurf
				} else {
					// Domain-warped organic multi-octave mud & rubble zones (natural RTS landscape, no regular grid)
					u := wx + 135.0*math.Sin(wy*0.0042+0.6) + 55.0*math.Cos(wx*0.0091-wy*0.0067)
					v := wy + 135.0*math.Cos(wx*0.0039-0.5) + 55.0*math.Sin(wy*0.0087+wx*0.0058)
					patch := 0.58*math.Sin(u*0.0068+0.7)*math.Cos(v*0.0061-0.4) +
						0.34*math.Sin((u-v)*0.0095+1.1) +
						0.22*math.Cos((u+v)*0.015-0.8)
					if patch > 0.62 {
						pkg.Surfaces[idx] = rubbleID
					} else if patch < -0.66 && hv < baseH+1.1 {
						pkg.Surfaces[idx] = mudID
					}
				}
			}
		}
	}

	// Helper lookups for procedural rock & building placement
	clampI := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	heightAtRaw := func(x, y float64) float64 {
		return float64(pkg.Heights[clampI(int(math.Round(y)), 0, H-1)*W+clampI(int(math.Round(x)), 0, W-1)])
	}
	slopeAtRaw := func(x, y float64) float64 {
		ix := clampI(int(math.Round(x)), 1, W-2)
		iy := clampI(int(math.Round(y)), 1, H-2)
		gx := (float64(pkg.Heights[iy*W+ix+1]) - float64(pkg.Heights[iy*W+ix-1])) * 0.5
		gy := (float64(pkg.Heights[(iy+1)*W+ix]) - float64(pkg.Heights[(iy-1)*W+ix])) * 0.5
		return math.Hypot(gx, gy)
	}

	rng := uint64(seed*6364136223846793005 + 1442695040888963407)
	nextF := func() float64 {
		rng = rng*6364136223846793005 + 1442695040888963407
		return float64((rng>>16)&0xFFFFFF) / float64(0x1000000)
	}

	keepClear := []vec.Vec2{
		cornerSW, cornerSE, cornerNE, cornerNW,
		centerFord,
		southBridgeA, southBridgeB, northBridgeA, northBridgeB,
		southBridgeA.Lerp(southBridgeB, 0.5),
		northBridgeA.Lerp(northBridgeB, 0.5),
	}
	for _, rm := range ramps {
		keepClear = append(keepClear, rm.low, rm.high, rm.low.Lerp(rm.high, 0.5))
	}

	obsID := 1
	var placedObs []vec.Vec2
	canPlace := func(pos vec.Vec2, minAnchor, minObs float64) bool {
		if pos.X < 64 || pos.X > W-64 || pos.Y < 64 || pos.Y > H-64 {
			return false
		}
		if heightAtRaw(pos.X, pos.Y) < waterLevel+1.0 || slopeAtRaw(pos.X, pos.Y) > 0.22 {
			return false
		}
		for _, kc := range keepClear {
			if pos.Dist(kc) < minAnchor {
				return false
			}
		}
		for _, po := range placedObs {
			if pos.Dist(po) < minObs {
				return false
			}
		}
		return true
	}

	// Four small urban outpost towns (rectangular concrete buildings flanking the 4-corner & cross-map routes)
	townCenters := []vec.Vec2{vec.V2(1660, 1820), vec.V2(1240, 1140), vec.V2(840, 860), vec.V2(520, 180)}
	for _, tc := range townCenters {
		for gy := -1; gy <= 1; gy++ {
			for gx := -1; gx <= 1; gx++ {
				cx := tc.X + float64(gx)*48.0 + (nextF()-0.5)*6.0
				cy := tc.Y + float64(gy)*48.0 + (nextF()-0.5)*6.0
				hw := 9.0 + nextF()*5.0
				hh := 7.0 + nextF()*5.0
				rad := math.Hypot(hw, hh)
				pos := vec.V2(cx, cy)
				if !canPlace(pos, rad+28.0, rad+18.0) {
					continue
				}
				// Never block a main highway centerline
				blockedRoad := false
				for _, hwSeg := range highways {
					if segDist(pos, hwSeg[0], hwSeg[1]) < rad+14.0 {
						blockedRoad = true
						break
					}
				}
				if blockedRoad {
					continue
				}
				poly := []vec.Vec2{
					vec.V2(cx-hw, cy-hh),
					vec.V2(cx+hw, cy-hh),
					vec.V2(cx+hw, cy+hh),
					vec.V2(cx-hw, cy+hh),
				}
				pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
					ID: obsID, Type: "building", Pos: pos, Scale: rad, Height: 6.5 + nextF()*6.0, Polygon: poly,
				})
				placedObs = append(placedObs, pos)
				obsID++
			}
		}
	}

	// ~45 static fractured rock outcrops scattered organically across all 4 quadrants & along perimeter approaches
	rockCount := 0
	for attempt := 0; attempt < 900 && rockCount < 45; attempt++ {
		var pos vec.Vec2
		if attempt%2 == 0 {
			// Half near the 4-corner highway legs so units actively weave around rocks
			segIdx := attempt % len(highways)
			a, b := highways[segIdx][0], highways[segIdx][1]
			pos = a.Lerp(b, 0.1+nextF()*0.8).Add(vec.V2((nextF()-0.5)*140, (nextF()-0.5)*140))
		} else {
			pos = vec.V2(80+nextF()*float64(W-160), 80+nextF()*float64(H-160))
		}
		if !canPlace(pos, 32.0, 30.0) {
			continue
		}
		r := 3.4 + nextF()*2.0
		const sides = 7
		poly := make([]vec.Vec2, sides)
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2.0 * math.Pi / float64(sides))
			rad := r * (0.84 + 0.22*math.Sin(float64(k*3+obsID)))
			poly[k] = pos.Add(vec.FromAngle(ang).Scale(rad))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID: obsID, Type: "rock", Pos: pos, Scale: r, Height: r * 1.25, Polygon: poly,
		})
		placedObs = append(placedObs, pos)
		obsID++
		rockCount++
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Scatter 16 loose boulders & 10 wrecks along the macro terrain
	for i := 0; i < 16; i++ {
		segIdx := i % len(highways)
		pos := highways[segIdx][0].Lerp(highways[segIdx][1], 0.15+nextF()*0.70).Add(vec.V2((nextF()-0.5)*90, (nextF()-0.5)*90))
		if canPlace(pos, 30.0, 22.0) {
			r := 2.0 + nextF()*0.5
			w.SpawnBoulder(pos, r, r*1.15)
			placedObs = append(placedObs, pos)
		}
	}
	wreckKeys := [3]string{"light_tank", "medium_tank", "heavy_tank"}
	for i := 0; i < 10; i++ {
		segIdx := i % len(highways)
		pos := highways[segIdx][0].Lerp(highways[segIdx][1], 0.2+nextF()*0.6).Add(vec.V2((nextF()-0.5)*80, (nextF()-0.5)*80))
		if canPlace(pos, 30.0, 22.0) {
			w.SpawnUnit(wreckKeys[i%3], -1, pos, nextF()*2*math.Pi, true)
			placedObs = append(placedObs, pos)
		}
	}
	w.refreshDynamicNavCosts()

	spawnPassable := func(typeKey string, team int, p vec.Vec2, ang float64) uint32 {
		uDef := gd.Units.Units[typeKey]
		ci := terrain.ClassIndex(uDef.Class)
		if cx, cy, ok := w.nav.NearestPassable(ci, p, 16); ok {
			p = w.nav.CellCenter(cx, cy)
		}
		return w.SpawnUnit(typeKey, team, p, ang, false)
	}

	// 10-vehicle mixed Blue expedition crew starting right at SW corner, touring all 4 corners
	// via SW -> SE -> (cross-map diagonal over central ford) -> NW -> NE!
	crewIDs := []uint32{
		spawnPassable("heavy_tank", 0, vec.V2(158, 1894), 0),
		spawnPassable("heavy_tank", 0, vec.V2(158, 1908), 0),
		spawnPassable("medium_tank", 0, vec.V2(142, 1888), 0),
		spawnPassable("medium_tank", 0, vec.V2(142, 1900), 0),
		spawnPassable("medium_tank", 0, vec.V2(142, 1912), 0),
		spawnPassable("light_tank", 0, vec.V2(126, 1882), 0),
		spawnPassable("light_tank", 0, vec.V2(126, 1892), 0),
		spawnPassable("light_tank", 0, vec.V2(126, 1902), 0),
		spawnPassable("light_tank", 0, vec.V2(126, 1912), 0),
		spawnPassable("light_tank", 0, vec.V2(126, 1922), 0),
	}

	// Explicit 4-corner cross-map tour: starts at SW -> SE -> NW -> NE
	moveOrders := []vec.Vec2{cornerSE, cornerNW, cornerNE}
	for k, wp := range moveOrders {
		w.Enqueue(Command{
			Kind:    CmdMove,
			Player:  0,
			UnitIDs: crewIDs,
			Target:  wp,
			Queue:   k > 0,
		})
	}

	groups := []PathGauntletGroup{
		{Name: "Huge2048_10Units_4Corners", UnitIDs: crewIDs, Waypoints: []vec.Vec2{cornerSW, cornerSE, cornerNW, cornerNE}, AllowRadius: 36.0},
	}
	return w, SandboxCamHint{X: 1024, Y: 1024, Zoom: 1850}, groups, nil
}

// BallisticsSceneIDs exposes the key actor unit IDs inside BuildBallisticsScene for automated testing.
type BallisticsSceneIDs struct {
	HillShooterBlue uint32
	HillCoveredRed  uint32
	HighGroundBlue  uint32
	LowGroundRed    uint32
}

// BuildBallisticsScene creates the Milestone 4 long-range weapons & ballistics proving ground
// (-scene ballistics) on a 320x256 battlefield with 3 clear side-by-side lanes:
//   - North lane (y~48): tall hill ridge between two medium tanks 60u apart (direct high-velocity shots hit the hillside; covered tank stays safe)
//   - Center lane (y~128): Blue medium tank on +14u cliff plateau (91.9u range) outranging an identical Red medium tank 84u away in the valley (76u range), bracketing and zeroing in across consecutive shots
//   - South lane (y~204): live 6v6 mixed-squad long-range firefight across rocky cover
func BuildBallisticsScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, BallisticsSceneIDs, error) {
	const W, H = 320, 256
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 2.5

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_ballistics",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	rockIDSurf, _ := gd.Surfaces.SurfaceID("rock")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")
	roadID, _ := gd.Surfaces.SurfaceID("road")

	rectMask := func(x, y, x0, y0, x1, y1, edge float64) float64 {
		mx := vec.Smoothstep(x0-edge, x0+edge, x) * (1.0 - vec.Smoothstep(x1-edge, x1+edge, x))
		my := vec.Smoothstep(y0-edge, y0+edge, y) * (1.0 - vec.Smoothstep(y1-edge, y1+edge, y))
		return mx * my
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		for x := 0; x < W; x++ {
			fx := float64(x)
			h := baseH

			// Lane 1 (North): steep rounded hill ridge at (160, 48) blocking direct high-velocity LOF
			hillD := math.Hypot((fx-160.0)/10.5, (fy-48.0)/18.0)
			if hillD < 1.25 {
				h = math.Max(h, baseH+10.5*(1.0-vec.Smoothstep(0.22, 1.20, hillD)))
			}

			// Lane 2 (Center): flat-topped +14u high-ground cliff plateau on the west side (x=24..88, y=100..156)
			plat := rectMask(fx, fy, 26, 102, 88, 154, 2.4)
			h = math.Max(h, vec.Lerp(baseH, baseH+14.0, plat))

			// Gentle natural undulation in the South long-range firefight valley
			if fy > 168 {
				h += 0.45 * math.Sin(fx*0.045) * math.Cos(fy*0.055)
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			if hv > baseH+2.6 && hv < baseH+13.2 {
				pkg.Surfaces[idx] = rockIDSurf
			} else if math.Abs(wy-128.0) < 6.0 && wx > 96 && wx < 200 {
				pkg.Surfaces[idx] = roadID
			} else if wy > 180 && wy < 230 && math.Abs(wx-160.0) < 38.0 {
				pkg.Surfaces[idx] = rubbleID
			}
		}
	}

	// Cover rocks flanking the South long-range firefight valley
	coverRocks := []struct {
		pos vec.Vec2
		r   float64
	}{
		{vec.V2(160, 184), 4.0},
		{vec.V2(160, 224), 4.2},
		{vec.V2(138, 204), 3.4},
		{vec.V2(182, 204), 3.4},
	}
	for i, cr := range coverRocks {
		const sides = 7
		poly := make([]vec.Vec2, sides)
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2.0 * math.Pi / float64(sides))
			rad := cr.r * (0.85 + 0.20*math.Sin(float64(k*3+i)))
			poly[k] = cr.pos.Add(vec.FromAngle(ang).Scale(rad))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID:      i + 1,
			Type:    "rock",
			Pos:     cr.pos,
			Scale:   cr.r,
			Height:  cr.r * 1.25,
			Polygon: poly,
		})
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	var ids BallisticsSceneIDs

	// Lane 1 (North): Blue & Red Medium Tanks 60u apart (inside 76u range) with a 10.5u hill directly between them.
	// Blue receives a genuine CmdAttackGround order toward the Red tank's position (zero scripted hooks!):
	// shells slam harmlessly into the hill, and giving Blue any player order immediately replaces it.
	ids.HillShooterBlue = w.SpawnUnit("medium_tank", 0, vec.V2(130, 48), 0, false)
	ids.HillCoveredRed = w.SpawnUnit("medium_tank", 1, vec.V2(190, 48), math.Pi, false)
	w.Enqueue(Command{Kind: CmdAttackGround, Player: 0, UnitIDs: []uint32{ids.HillShooterBlue}, Target: vec.V2(190, 48)})
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 1, UnitIDs: []uint32{ids.HillCoveredRed}})

	// Lane 2 (Center): Elevated Blue Medium Tank (+14u -> 91.96u range) vs Valley Red Medium Tank (76u range) at 84.0u distance
	ids.HighGroundBlue = w.SpawnUnit("medium_tank", 0, vec.V2(84, 128), 0, false)
	ids.LowGroundRed = w.SpawnUnit("medium_tank", 1, vec.V2(168, 128), math.Pi, false)
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 0, UnitIDs: []uint32{ids.HighGroundBlue}})
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 1, UnitIDs: []uint32{ids.LowGroundRed}})

	// Lane 3 (South): Live combined-arms firefight (tanks + long-range high-arc artillery) across cover rocks
	blueSquad := []uint32{
		w.SpawnUnit("heavy_tank", 0, vec.V2(82, 204), 0, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(72, 192), 0, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(72, 216), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(62, 186), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(62, 204), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(62, 222), 0, false),
		w.SpawnUnit("artillery", 0, vec.V2(46, 204), 0, false),
	}
	redSquad := []uint32{
		w.SpawnUnit("heavy_tank", 1, vec.V2(238, 204), math.Pi, false),
		w.SpawnUnit("medium_tank", 1, vec.V2(248, 192), math.Pi, false),
		w.SpawnUnit("medium_tank", 1, vec.V2(248, 216), math.Pi, false),
		w.SpawnUnit("light_tank", 1, vec.V2(258, 186), math.Pi, false),
		w.SpawnUnit("light_tank", 1, vec.V2(258, 204), math.Pi, false),
		w.SpawnUnit("light_tank", 1, vec.V2(258, 222), math.Pi, false),
		w.SpawnUnit("artillery", 1, vec.V2(274, 204), math.Pi, false),
	}
	w.Enqueue(Command{Kind: CmdAttackMove, Player: 0, UnitIDs: blueSquad, Target: vec.V2(205, 204)})
	w.Enqueue(Command{Kind: CmdAttackMove, Player: 1, UnitIDs: redSquad, Target: vec.V2(115, 204)})

	return w, SandboxCamHint{X: 160, Y: 130, Zoom: 196}, ids, nil
}
