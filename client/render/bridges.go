package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

type cachedBridgeMesh struct {
	mesh       rl.Mesh
	minX, minY float64
	maxX, maxY float64
}

// BridgeRenderer builds and caches procedural 3D meshes for segmented highway viaducts,
// rusted steel-truss country bridges, bank abutments, riverbed piers, and collapsed rebar spans.
// Meshes automatically rebuild when ter.BridgeVersion increments after a combat collapse.
type BridgeRenderer struct {
	lit         litShader
	lastVersion uint64
	lastTer     *terrain.Terrain
	meshes      []cachedBridgeMesh
}

// NewBridgeRenderer creates a BridgeRenderer sharing the scene's directional sun lighting.
func NewBridgeRenderer(sunDir vec.Vec3) *BridgeRenderer {
	return &BridgeRenderer{
		lit: newLitShader(sunDir),
	}
}

// BindTerrainCue binds the terrain's prebaked cliff-shadow texture.
func (br *BridgeRenderer) BindTerrainCue(tr *TerrainRenderer) {
	if br == nil || tr == nil {
		return
	}
	w, h := tr.WorldSize()
	br.lit.bindTerrainCue(tr.CueTexture(), w, h)
}

func (br *BridgeRenderer) unloadMeshes() {
	for i := range br.meshes {
		if br.meshes[i].mesh.VertexCount > 0 {
			rl.UnloadMesh(&br.meshes[i].mesh)
		}
	}
	br.meshes = nil
}

// Unload frees GPU bridge meshes and shader resources.
func (br *BridgeRenderer) Unload() {
	if br == nil {
		return
	}
	br.unloadMeshes()
	br.lit.unload()
}

func (br *BridgeRenderer) ensureSynced(ter *terrain.Terrain) {
	if ter == nil {
		if len(br.meshes) > 0 {
			br.unloadMeshes()
		}
		br.lastTer = nil
		return
	}
	if br.lastTer == ter && br.lastVersion == ter.BridgeVersion {
		return
	}
	br.unloadMeshes()
	br.lastTer = ter
	br.lastVersion = ter.BridgeVersion
	if len(ter.Bridges) == 0 {
		return
	}
	br.meshes = make([]cachedBridgeMesh, 0, len(ter.Bridges))
	for _, b := range ter.Bridges {
		if cm, ok := buildBridgeMesh(ter, b); ok {
			br.meshes = append(br.meshes, cm)
		}
	}
}

// DrawShadowPass renders visible 3D bridges into the directional shadow depth map so decks,
// trusses, and piers cast crisp shadows onto the flowing river water below.
func (br *BridgeRenderer) DrawShadowPass(sm *ShadowMap, ter *terrain.Terrain, minX, minY, maxX, maxY float64) {
	if br == nil || sm == nil || !sm.Valid() || ter == nil || len(ter.Bridges) == 0 {
		return
	}
	br.ensureSynced(ter)
	sm.SetSolidCasterCulling(true)
	mat := sm.DepthMaterial()
	ident := rl.MatrixIdentity()
	for i := range br.meshes {
		m := &br.meshes[i]
		if m.mesh.VertexCount == 0 || m.maxX < minX || m.minX > maxX || m.maxY < minY || m.minY > maxY {
			continue
		}
		rl.DrawMesh(m.mesh, mat, ident)
	}
	sm.SetSolidCasterCulling(false)
}

// Draw renders all visible 3D bridge meshes with directional lighting & real-time shadows.
func (br *BridgeRenderer) Draw(sm *ShadowMap, ter *terrain.Terrain, minX, minY, maxX, maxY float64) {
	if br == nil || ter == nil || len(ter.Bridges) == 0 {
		return
	}
	br.ensureSynced(ter)
	if len(br.meshes) == 0 {
		return
	}
	br.lit.bindShadow(sm)
	br.lit.setAlpha(1.0)
	br.lit.setPalette([3]float32{0.55, 0.55, 0.53}, [3]float32{0.39, 0.39, 0.37})
	mat := br.lit.material
	ident := rl.MatrixIdentity()
	for i := range br.meshes {
		m := &br.meshes[i]
		if m.mesh.VertexCount == 0 || m.maxX < minX || m.minX > maxX || m.maxY < minY || m.minY > maxY {
			continue
		}
		rl.DrawMesh(m.mesh, mat, ident)
	}
}

// addWorldBox emits an axis-aligned-in-local-frame 3D box transformed into world coordinates
// (sim X -> raylib X, sim Z_up -> raylib Y, sim Y -> raylib Z).
func addWorldBox(mb *MeshBuilder, center vec.Vec2, yBot, yTop float64, dir, perp vec.Vec2, halfL, halfW float64, col rl.Color) {
	if yTop <= yBot+1e-4 || halfL <= 1e-4 || halfW <= 1e-4 {
		return
	}
	p0 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(-halfW))
	p1 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(-halfW))
	p2 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(+halfW))
	p3 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(+halfW))

	b0 := vec.V3(p0.X, yBot, p0.Y)
	b1 := vec.V3(p1.X, yBot, p1.Y)
	b2 := vec.V3(p2.X, yBot, p2.Y)
	b3 := vec.V3(p3.X, yBot, p3.Y)

	t0 := vec.V3(p0.X, yTop, p0.Y)
	t1 := vec.V3(p1.X, yTop, p1.Y)
	t2 := vec.V3(p2.X, yTop, p2.Y)
	t3 := vec.V3(p3.X, yTop, p3.Y)

	// Top (+Y), Bottom (-Y), and 4 side faces with outward CCW winding
	mb.AddQuad(t0, t3, t2, t1, col)
	mb.AddQuad(b0, b1, b2, b3, col)
	mb.AddQuad(b0, t0, t1, b1, col)
	mb.AddQuad(b1, t1, t2, b2, col)
	mb.AddQuad(b2, t2, t3, b3, col)
	mb.AddQuad(b3, t3, t0, b0, col)
}

// addSlopedDeckBox emits a sloped bridge deck/girder slab whose elevation ramps linearly from
// (z0Bot..z0Top) at -halfL to (z1Bot..z1Top) at +halfL.
func addSlopedDeckBox(mb *MeshBuilder, center vec.Vec2, z0Bot, z0Top, z1Bot, z1Top float64, dir, perp vec.Vec2, halfL, halfW float64, colTop, colSide rl.Color) {
	p0 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(-halfW))
	p1 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(-halfW))
	p2 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(+halfW))
	p3 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(+halfW))

	b0 := vec.V3(p0.X, z0Bot, p0.Y)
	b1 := vec.V3(p1.X, z1Bot, p1.Y)
	b2 := vec.V3(p2.X, z1Bot, p2.Y)
	b3 := vec.V3(p3.X, z0Bot, p3.Y)

	t0 := vec.V3(p0.X, z0Top, p0.Y)
	t1 := vec.V3(p1.X, z1Top, p1.Y)
	t2 := vec.V3(p2.X, z1Top, p2.Y)
	t3 := vec.V3(p3.X, z0Top, p3.Y)

	mb.AddQuad(t0, t3, t2, t1, colTop)
	mb.AddQuad(b0, b1, b2, b3, colSide)
	mb.AddQuad(b0, t0, t1, b1, colSide)
	mb.AddQuad(b1, t1, t2, b2, colSide)
	mb.AddQuad(b2, t2, t3, b3, colSide)
	mb.AddQuad(b3, t3, t0, b0, colSide)
}

// addSlopedHighwayDeckWithCoplanarDash emits a closed sloped bridge deck box whose top face is
// partitioned into exact coplanar quads (asphalt lanes + flush center lane dash). Because every
// vertex lies on the exact linear deck plane z(u) = lerp(z0Top, z1Top, u), the lane dashes can
// never float above sloped spans, never Z-fight, and never cast spurious 3D shadows.
func addSlopedHighwayDeckWithCoplanarDash(
	mb *MeshBuilder,
	center vec.Vec2,
	z0Bot, z0Top, z1Bot, z1Top float64,
	dir, perp vec.Vec2,
	halfL, halfW, dashHalfW float64,
	colAsphalt, colLine, colSide rl.Color,
) {
	topPt := func(u, lat float64) vec.Vec3 {
		s := (u*2.0 - 1.0) * halfL
		p := center.Add(dir.Scale(s)).Add(perp.Scale(lat))
		z := z0Top + (z1Top-z0Top)*u
		return vec.V3(p.X, z, p.Y)
	}
	addTopStrip := func(u0, u1, w0, w1 float64, col rl.Color) {
		q0 := topPt(u0, w0)
		q1 := topPt(u1, w0)
		q2 := topPt(u1, w1)
		q3 := topPt(u0, w1)
		mb.AddQuad(q0, q3, q2, q1, col)
	}

	// Coplanar top face partitioned into left lane, center dashed strip, and right lane:
	addTopStrip(0.0, 1.0, -halfW, -dashHalfW, colAsphalt)
	addTopStrip(0.0, 0.25, -dashHalfW, dashHalfW, colAsphalt)
	addTopStrip(0.25, 0.75, -dashHalfW, dashHalfW, colLine)
	addTopStrip(0.75, 1.0, -dashHalfW, dashHalfW, colAsphalt)
	addTopStrip(0.0, 1.0, dashHalfW, halfW, colAsphalt)

	// Bottom and 4 outer girder side faces
	p0 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(-halfW))
	p1 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(-halfW))
	p2 := center.Add(dir.Scale(+halfL)).Add(perp.Scale(+halfW))
	p3 := center.Add(dir.Scale(-halfL)).Add(perp.Scale(+halfW))

	b0 := vec.V3(p0.X, z0Bot, p0.Y)
	b1 := vec.V3(p1.X, z1Bot, p1.Y)
	b2 := vec.V3(p2.X, z1Bot, p2.Y)
	b3 := vec.V3(p3.X, z0Bot, p3.Y)

	t0 := vec.V3(p0.X, z0Top, p0.Y)
	t1 := vec.V3(p1.X, z1Top, p1.Y)
	t2 := vec.V3(p2.X, z1Top, p2.Y)
	t3 := vec.V3(p3.X, z0Top, p3.Y)

	mb.AddQuad(b0, b1, b2, b3, colSide)
	mb.AddQuad(b0, t0, t1, b1, colSide)
	mb.AddQuad(b1, t1, t2, b2, colSide)
	mb.AddQuad(b2, t2, t3, b3, colSide)
	mb.AddQuad(b3, t3, t0, b0, colSide)
}

func buildBridgeMesh(ter *terrain.Terrain, b *terrain.BridgeState) (cachedBridgeMesh, bool) {
	if b == nil || len(b.Segments) == 0 {
		return cachedBridgeMesh{}, false
	}

	// Literal RGB palette (alpha = 0 so unitLitFS uses literal vertex colors without team tinting).
	colAsphalt := rl.NewColor(74, 78, 86, 0)
	colAsphaltLine := rl.NewColor(156, 152, 134, 0)
	colGravelDeck := rl.NewColor(148, 142, 128, 0)
	colConcrete := rl.NewColor(142, 140, 132, 0)
	colConcreteDark := rl.NewColor(102, 100, 94, 0)
	colPierWet := rl.NewColor(84, 86, 80, 0)
	colRustSteel := rl.NewColor(116, 74, 52, 0)
	colRustDark := rl.NewColor(82, 54, 40, 0)
	colRebar := rl.NewColor(72, 46, 36, 0)

	isCountry := b.Style == "country"
	var mb MeshBuilder
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	expand := func(p vec.Vec2, pad float64) {
		if p.X-pad < minX {
			minX = p.X - pad
		}
		if p.X+pad > maxX {
			maxX = p.X + pad
		}
		if p.Y-pad < minY {
			minY = p.Y - pad
		}
		if p.Y+pad > maxY {
			maxY = p.Y + pad
		}
	}

	// 1. Bank abutments embedded solidly into both riverbanks at StartPos & EndPos.
	first := &b.Segments[0]
	last := &b.Segments[len(b.Segments)-1]
	dir0 := vec.V2(first.Cos, first.Sin)
	perp0 := vec.V2(-first.Sin, first.Cos)
	dir1 := vec.V2(last.Cos, last.Sin)
	perp1 := vec.V2(-last.Sin, last.Cos)

	addAbutment := func(anchor vec.Vec2, outDir, perp vec.Vec2, deckZ, halfW float64) {
		bedZ := ter.RawHeightAt(anchor.X, anchor.Y) - 1.5
		abutCenter := anchor.Add(outDir.Scale(1.1))
		// Foundation block tucked strictly below deck top (deckZ - 0.14) so it never Z-fights the approach asphalt
		addWorldBox(&mb, abutCenter, bedZ, deckZ-0.14, outDir, perp, 1.4, halfW+0.95, colConcreteDark)
		// Tapered parapet end-caps sloping cleanly down into the bank shoulder (flush with deck parapets)
		for _, sgn := range [2]float64{-1, 1} {
			wPos := anchor.Add(outDir.Scale(1.3)).Add(perp.Scale(sgn * (halfW + 0.45)))
			addSlopedDeckBox(&mb, wPos, bedZ, deckZ+0.88, bedZ, deckZ+0.12, outDir, perp, 1.3, 0.48, colConcrete, colConcreteDark)
		}
		expand(abutCenter, halfW+3.5)
	}
	addAbutment(first.Pos.Sub(dir0.Scale(first.HalfL)), dir0.Neg(), perp0, first.DeckZ0, first.HalfW)
	addAbutment(last.Pos.Add(dir1.Scale(last.HalfL)), dir1, perp1, last.DeckZ1, last.HalfW)

	// 2. Riverbed piers between consecutive spans (standing visibly down to RawHeightAt - 0.8u!).
	for i := 0; i+1 < len(b.Segments); i++ {
		sA := &b.Segments[i]
		pDir := vec.V2(sA.Cos, sA.Sin)
		pPerp := vec.V2(-sA.Sin, sA.Cos)
		jointPos := sA.Pos.Add(pDir.Scale(sA.HalfL))
		jointDeckZ := sA.DeckZ1
		bedZ := ter.RawHeightAt(jointPos.X, jointPos.Y) - 0.9
		if bedZ < jointDeckZ-0.9 {
			// Twin heavy concrete pier columns + transverse pier cap beam
			for _, sgn := range [2]float64{-0.62, 0.62} {
				colPos := jointPos.Add(pPerp.Scale(sgn * sA.HalfW))
				colBed := math.Min(bedZ, ter.RawHeightAt(colPos.X, colPos.Y)-0.9)
				addWorldBox(&mb, colPos, colBed, jointDeckZ-0.75, pDir, pPerp, 1.15, 1.25, colPierWet)
			}
			// Pier cap girder spanning across both columns
			addWorldBox(&mb, jointPos, jointDeckZ-0.92, jointDeckZ-0.42, pDir, pPerp, 1.25, sA.HalfW+0.55, colConcreteDark)
		}
		expand(jointPos, sA.HalfW+3.0)
	}

	// 3. Individual bridge spans (intact highway viaduct / rusted steel-truss country span, OR broken collapsed stubs!).
	for i := range b.Segments {
		seg := &b.Segments[i]
		dir := vec.V2(seg.Cos, seg.Sin)
		perp := vec.V2(-seg.Sin, seg.Cos)
		expand(seg.Pos, math.Hypot(seg.HalfL, seg.HalfW)+2.0)

		if seg.Destroyed {
			// Broken concrete/rebar overhangs cantilevered off surviving neighbors/abutments!
			stubCol := colConcreteDark
			if isCountry {
				stubCol = colRustDark
			}
			hasPrev := i == 0 || !b.Segments[i-1].Destroyed
			hasNext := i == len(b.Segments)-1 || !b.Segments[i+1].Destroyed
			addBrokenStub := func(endPos, intoGap vec.Vec2, z float64) {
				stubC := endPos.Add(intoGap.Scale(0.85))
				addWorldBox(&mb, stubC, z-0.55, z-0.02, intoGap, perp, 0.95, seg.HalfW*0.92, stubCol)
				// Twisted rebar/steel girders projecting irregularly into the blown gap
				for k := -2; k <= 2; k++ {
					off := float64(k) * (seg.HalfW * 0.36)
					barLen := 0.85 + float64((k*7+i*3)&3)*0.28
					barPos := endPos.Add(intoGap.Scale(1.4 + barLen*0.5)).Add(perp.Scale(off))
					addWorldBox(&mb, barPos, z-0.38, z-0.18, intoGap, perp, barLen*0.5, 0.14, colRebar)
				}
			}
			if hasPrev {
				addBrokenStub(seg.Pos.Sub(dir.Scale(seg.HalfL)), dir, seg.DeckZ0)
			}
			if hasNext {
				addBrokenStub(seg.Pos.Add(dir.Scale(seg.HalfL)), dir.Neg(), seg.DeckZ1)
			}
			continue
		}

		// Intact span geometry
		deckCol := colAsphalt
		girderCol := colConcreteDark
		if isCountry {
			deckCol = colGravelDeck
			girderCol = colRustSteel
		}
		// Darkened stress tint when heavily damaged (< 55% HP)
		if seg.MaxHP > 0 && seg.HP < seg.MaxHP*0.55 {
			deckCol = colConcreteDark
		}

		// Exact flush structural deck & box-girder underside (exact seg.HalfL endpoints -> zero Z-fighting overlap!)
		if !isCountry {
			// Highway viaduct: coplanar flush center dashed lane line + concrete Jersey barrier side parapets
			addSlopedHighwayDeckWithCoplanarDash(&mb, seg.Pos, seg.DeckZ0-0.56, seg.DeckZ0, seg.DeckZ1-0.56, seg.DeckZ1, dir, perp, seg.HalfL, seg.HalfW, 0.24, deckCol, colAsphaltLine, girderCol)
			for _, sgn := range [2]float64{-1, 1} {
				pPos := seg.Pos.Add(perp.Scale(sgn * (seg.HalfW + 0.45)))
				addSlopedDeckBox(&mb, pPos, seg.DeckZ0-0.40, seg.DeckZ0+0.88, seg.DeckZ1-0.40, seg.DeckZ1+0.88, dir, perp, seg.HalfL, 0.48, colConcrete, colConcreteDark)
			}
		} else {
			addSlopedDeckBox(&mb, seg.Pos, seg.DeckZ0-0.56, seg.DeckZ0, seg.DeckZ1-0.56, seg.DeckZ1, dir, perp, seg.HalfL, seg.HalfW, deckCol, girderCol)
			// Country steel-truss bridge: rusted steel side curb beams, vertical truss posts & top rail
			for _, sgn := range [2]float64{-1, 1} {
				sideOff := perp.Scale(sgn * (seg.HalfW + 0.38))
				pPos := seg.Pos.Add(sideOff)
				// Lower steel curb girder
				addSlopedDeckBox(&mb, pPos, seg.DeckZ0-0.38, seg.DeckZ0+0.42, seg.DeckZ1-0.38, seg.DeckZ1+0.42, dir, perp, seg.HalfL, 0.40, colRustSteel, colRustDark)
				// Elevated rusted steel top truss chord
				addSlopedDeckBox(&mb, pPos, seg.DeckZ0+1.55, seg.DeckZ0+1.90, seg.DeckZ1+1.55, seg.DeckZ1+1.90, dir, perp, seg.HalfL, 0.24, colRustSteel, colRustDark)
				// Vertical truss posts along segment
				for _, u := range [3]float64{-0.75, 0.0, 0.75} {
					postPos := pPos.Add(dir.Scale(u * seg.HalfL))
					pz := vec.Lerp(seg.DeckZ0, seg.DeckZ1, 0.5*(u+1.0))
					addWorldBox(&mb, postPos, pz+0.35, pz+1.62, dir, perp, 0.22, 0.22, colRustDark)
				}
			}
		}
	}

	return cachedBridgeMesh{
		mesh: mb.Upload(),
		minX: minX,
		minY: minY,
		maxX: maxX,
		maxY: maxY,
	}, true
}
