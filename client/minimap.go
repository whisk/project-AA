package client

import (
	"image/color"
	"math"
	"unsafe"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

type minimapMode uint8

const (
	minimapSmall minimapMode = iota
	minimapLarge
	minimapHidden
)

// minimapWidget renders the top-right Phase 1 minimap (terrain elevation, cliffs, water,
// sector borders/tints, flags, buildings, class-sized unit dots, camera viewport rect)
// and handles left-click/drag camera panning and right-click move/rally orders.
type minimapWidget struct {
	mode     minimapMode
	dragging bool

	texW, texH         int
	basePixels         []color.RGBA
	sectorAt           []int16
	compPixels         []color.RGBA
	cachedOwners       []int
	lastSurfaceVersion uint64
	tex                rl.Texture2D
	texReady           bool

	mapW, mapH float64
}

func newMinimapWidget(view sim.View) *minimapWidget {
	m := &minimapWidget{mode: minimapSmall}
	m.Rebuild(view)
	return m
}

func (m *minimapWidget) Unload() {
	if m.texReady {
		rl.UnloadTexture(m.tex)
		m.texReady = false
	}
}

func (m *minimapWidget) CycleMode() {
	m.mode = (m.mode + 1) % 3
	if m.mode == minimapHidden {
		m.dragging = false
	}
}

// Rebuild bakes the static terrain height/hillshade/cliff/water pixels and sector lookup grid.
func (m *minimapWidget) Rebuild(view sim.View) {
	m.Unload()
	if view == nil || view.Terrain() == nil {
		return
	}
	ter := view.Terrain()
	m.mapW = float64(ter.Width)
	m.mapH = float64(ter.Height)

	const maxRes = 256
	if ter.Width >= ter.Height {
		m.texW = maxRes
		m.texH = int(math.Max(64, math.Round(float64(maxRes)*float64(ter.Height)/math.Max(1, float64(ter.Width)))))
	} else {
		m.texH = maxRes
		m.texW = int(math.Max(64, math.Round(float64(maxRes)*float64(ter.Width)/math.Max(1, float64(ter.Height)))))
	}

	n := m.texW * m.texH
	m.basePixels = make([]color.RGBA, n)
	m.compPixels = make([]color.RGBA, n)
	m.sectorAt = make([]int16, n)
	m.cachedOwners = nil

	m.bakeBaseTerrain(view)
	copy(m.compPixels, m.basePixels)
	img := rl.GenImageColor(int(m.texW), int(m.texH), rl.Black)
	m.tex = rl.LoadTextureFromImage(img)
	rl.UnloadImage(img)
	rl.SetTextureFilter(m.tex, rl.FilterBilinear)
	rl.SetTextureWrap(m.tex, rl.WrapClamp)
	m.texReady = true
	m.syncSectors(view)
}

func minimapSurfaceColor(biome data.BiomeDef, surfName string, baseCol data.RGB) data.RGB {
	if sc, ok := biome.Colors[surfName]; ok && sc != (data.RGB{}) {
		return sc
	}
	switch surfName {
	case "road":
		return data.RGB{94, 96, 100}
	case "gravel_road", "dirt_road":
		return data.RGB{156, 152, 140}
	case "mud":
		return data.RGB{92, 74, 52}
	case "marsh":
		return data.RGB{74, 102, 64}
	case "swamp":
		return data.RGB{46, 72, 48}
	case "sand":
		return data.RGB{196, 180, 134}
	case "snow":
		return data.RGB{224, 232, 238}
	case "rock":
		return data.RGB{116, 118, 112}
	case "scree":
		return data.RGB{136, 134, 126}
	case "forest_floor":
		return data.RGB{78, 100, 56}
	case "rubble":
		return data.RGB{126, 120, 112}
	case "concrete":
		return data.RGB{152, 152, 146}
	case "scorched":
		return data.RGB{62, 56, 50}
	case "water", "deep_water":
		return data.RGB{42, 98, 146}
	case "lava":
		return data.RGB{235, 84, 24}
	default:
		return baseCol
	}
}

func (m *minimapWidget) bakeBaseTerrain(view sim.View) {
	if view == nil || view.Terrain() == nil {
		return
	}
	ter := view.Terrain()
	gd := view.GameData()

	biomeName := ter.Biome
	if biomeName == "" {
		biomeName = ter.Meta.Biome
	}
	biome := gd.Surfaces.Biome(biomeName)
	baseCol := biome.Colors[biome.BaseSurface]
	if baseCol == (data.RGB{}) {
		baseCol = data.RGB{92, 118, 76}
	}
	highTint := biome.HighTint
	if highTint == (data.RGB{}) {
		highTint = data.RGB{188, 196, 174}
	}
	cliffCol := biome.CliffEdge
	if cliffCol == (data.RGB{}) {
		cliffCol = data.RGB{42, 40, 38}
	}
	waterDeep := biome.WaterDeep
	if waterDeep == (data.RGB{}) {
		waterDeep = data.RGB{26, 72, 114}
	}

	sun := gd.Physics.SunDir
	sunVec := vec.V3(sun[0], sun[1], sun[2]).Norm()
	maxSlope := gd.Physics.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.72
	}
	bandStep := gd.Physics.HeightBandInterval
	if bandStep <= 0 {
		bandStep = 6.0
	}

	for py := 0; py < m.texH; py++ {
		wy := (float64(py) + 0.5) / float64(m.texH) * float64(ter.Height-1)
		for px := 0; px < m.texW; px++ {
			wx := (float64(px) + 0.5) / float64(m.texW) * float64(ter.Width-1)
			idx := py*m.texW + px

			m.sectorAt[idx] = int16(ter.SectorAt(wx, wy))
			h := ter.HeightAt(wx, wy)
			surf := ter.SurfaceAt(wx, wy)

			var r, g, b float64
			if surf.Name == "lava" {
				sc := minimapSurfaceColor(biome, surf.Name, baseCol)
				r, g, b = float64(sc[0]), float64(sc[1]), float64(sc[2])
			} else if h < ter.WaterLevel {
				depth := vec.Clamp((ter.WaterLevel-h)/6.0, 0, 1)
				r = vec.Lerp(62, float64(waterDeep[0]), depth)
				g = vec.Lerp(126, float64(waterDeep[1]), depth)
				b = vec.Lerp(166, float64(waterDeep[2]), depth)
			} else {
				sc := minimapSurfaceColor(biome, surf.Name, baseCol)
				relH := math.Max(0, h-ter.WaterLevel)
				band := math.Floor(relH / bandStep)
				tHigh := vec.Clamp(band*0.14, 0, 0.50)

				// Preserve crisp color contrast for distinct tactical surfaces on elevated plateaus.
				switch surf.Name {
				case "road", "concrete", "scorched":
					tHigh *= 0.22
				case "gravel_road", "dirt_road", "marsh", "swamp", "mud", "rubble", "scree", "forest_floor":
					tHigh *= 0.42
				}

				r = vec.Lerp(float64(sc[0]), float64(highTint[0]), tHigh)
				g = vec.Lerp(float64(sc[1]), float64(highTint[1]), tHigh)
				b = vec.Lerp(float64(sc[2]), float64(highTint[2]), tHigh)

				norm := ter.NormalAt(wx, wy)
				ndotl := vec.Clamp(norm.X*sunVec.X+norm.Y*sunVec.Y+norm.Z*sunVec.Z, 0, 1)
				shade := 0.64 + 0.50*ndotl
				r *= shade
				g *= shade
				b *= shade

				slope := ter.SlopeAt(wx, wy)
				if slope >= maxSlope*0.86 {
					cf := vec.Clamp((slope-maxSlope*0.86)/(maxSlope*0.65), 0, 1)
					r = vec.Lerp(r, float64(cliffCol[0]), cf*0.82)
					g = vec.Lerp(g, float64(cliffCol[1]), cf*0.82)
					b = vec.Lerp(b, float64(cliffCol[2]), cf*0.82)
				}
			}

			m.basePixels[idx] = color.RGBA{
				R: clampByteU8(r),
				G: clampByteU8(g),
				B: clampByteU8(b),
				A: 255,
			}
		}
	}
	m.lastSurfaceVersion = ter.SurfaceVersion
}

func (m *minimapWidget) syncSectors(view sim.View) {
	if !m.texReady || view == nil {
		return
	}
	surfaceChanged := false
	if ter := view.Terrain(); ter != nil && ter.SurfaceVersion != m.lastSurfaceVersion {
		m.bakeBaseTerrain(view)
		surfaceChanged = true
	}
	secs := view.SectorStates()
	changed := surfaceChanged || len(m.cachedOwners) != len(secs)
	if !changed {
		for i, s := range secs {
			if m.cachedOwners[i] != s.Owner {
				changed = true
				break
			}
		}
	}
	if !changed {
		return
	}

	m.cachedOwners = make([]int, len(secs))
	for i, s := range secs {
		m.cachedOwners[i] = s.Owner
	}

	ownerOf := func(secID int16) int {
		if secID < 0 || int(secID) >= len(m.cachedOwners) {
			return -1
		}
		return m.cachedOwners[secID]
	}

	w, h := m.texW, m.texH
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			idx := py*w + px
			c := m.basePixels[idx]
			sid := m.sectorAt[idx]
			own := ownerOf(sid)

			// Subtle territory tint so team ownership reads immediately without hiding terrain.
			switch own {
			case 0:
				c = blendRGBA(c, color.RGBA{56, 148, 245, 255}, 0.17)
			case 1:
				c = blendRGBA(c, color.RGBA{238, 68, 62, 255}, 0.17)
			}

			// Crisp 1-px sector boundary line where adjacent pixel belongs to a different sector.
			isBorder := false
			otherOwn := -1
			if px+1 < w && m.sectorAt[idx+1] != sid {
				isBorder = true
				otherOwn = ownerOf(m.sectorAt[idx+1])
			} else if py+1 < h && m.sectorAt[idx+w] != sid {
				isBorder = true
				otherOwn = ownerOf(m.sectorAt[idx+w])
			}
			if isBorder {
				stripe := ((px + py) / 3) % 2
				bc := borderPostColor(own, otherOwn, stripe)
				c = blendRGBA(c, bc, 0.72)
			}
			m.compPixels[idx] = c
		}
	}

	// Upload updated RGBA buffer to GPU texture safely via slice pointer.
	if len(m.compPixels) > 0 {
		raw := unsafe.Slice((*byte)(unsafe.Pointer(&m.compPixels[0])), len(m.compPixels)*4)
		rl.UpdateTexture(m.tex, raw)
	}
}

func borderPostColor(ownA, ownB, stripe int) color.RGBA {
	blue := color.RGBA{86, 178, 255, 255}
	red := color.RGBA{252, 92, 84, 255}
	white := color.RGBA{236, 240, 246, 255}
	neutral := color.RGBA{164, 174, 186, 255}

	if (ownA == 0 && ownB == 1) || (ownA == 1 && ownB == 0) {
		if stripe == 0 {
			return blue
		}
		return red
	}
	if ownA == 0 || ownB == 0 {
		if stripe == 0 {
			return blue
		}
		return white
	}
	if ownA == 1 || ownB == 1 {
		if stripe == 0 {
			return red
		}
		return white
	}
	if stripe == 0 {
		return neutral
	}
	return white
}

// Rect returns the outer panel rectangle in logical screen pixels (empty when hidden).
func (m *minimapWidget) Rect(screenW, topOffset, uiScale float32) ui.Rect {
	if m.mode == minimapHidden || m.mapW <= 0 || m.mapH <= 0 {
		return ui.Rect{}
	}
	maxSide := float32(194.0) * uiScale
	if m.mode == minimapLarge {
		maxSide = float32(304.0) * uiScale
	}
	var innerW, innerH float32
	if m.mapW >= m.mapH {
		innerW = maxSide
		innerH = maxSide * float32(m.mapH/m.mapW)
	} else {
		innerH = maxSide
		innerW = maxSide * float32(m.mapW/m.mapH)
	}
	pad := float32(4.0) * uiScale
	outerW := innerW + pad*2
	outerH := innerH + pad*2
	margin := float32(10.0) * uiScale
	return ui.R(screenW-outerW-margin, topOffset+margin, outerW, outerH)
}

func (m *minimapWidget) innerRect(outer ui.Rect, uiScale float32) ui.Rect {
	pad := float32(4.0) * uiScale
	return ui.R(outer.X+pad, outer.Y+pad, outer.W-pad*2, outer.H-pad*2)
}

func (m *minimapWidget) screenToWorld(mx, my float32, inner ui.Rect) vec.Vec2 {
	nx := vec.Clamp(float64(mx-inner.X)/math.Max(1, float64(inner.W)), 0, 1)
	ny := vec.Clamp(float64(my-inner.Y)/math.Max(1, float64(inner.H)), 0, 1)
	return vec.V2(nx*m.mapW, ny*m.mapH)
}

func (m *minimapWidget) worldToScreen(wx, wy float64, inner ui.Rect) (float32, float32) {
	nx := vec.Clamp(wx/math.Max(1, m.mapW), 0, 1)
	ny := vec.Clamp(wy/math.Max(1, m.mapH), 0, 1)
	return inner.X + float32(nx)*inner.W, inner.Y + float32(ny)*inner.H
}

// HandleInput processes minimap left-click/drag camera jumps and right-click move/rally orders.
// Returns true when the cursor is over or dragging the minimap (blocking world selection/orders underneath).
func (m *minimapWidget) HandleInput(
	world *sim.World,
	snaps []sim.UnitSnapshot,
	sel *selectionState,
	cam *Camera,
	act FrameActions,
	screenW, topOffset, uiScale float32,
	playerTeam int,
	spectator bool,
	km *Keymap,
) bool {
	if km.Pressed(ActionCycleMinimap) {
		m.CycleMode()
	}
	if uiScale < 0.75 {
		uiScale = 1.0
	}
	outer := m.Rect(screenW, topOffset, uiScale)
	if outer.W <= 0 || outer.H <= 0 {
		m.dragging = false
		return false
	}
	inner := m.innerRect(outer, uiScale)
	over := outer.Contains(act.MouseScreenX, act.MouseScreenY)

	if act.SelectClick && over {
		m.dragging = true
		wp := m.screenToWorld(act.MouseScreenX, act.MouseScreenY, inner)
		cam.X = wp.X
		cam.Y = wp.Y
		cam.Clamp()
		return true
	}
	if m.dragging {
		if act.LeftDown {
			wp := m.screenToWorld(act.MouseScreenX, act.MouseScreenY, inner)
			cam.X = wp.X
			cam.Y = wp.Y
			cam.Clamp()
			return true
		}
		m.dragging = false
	}

	// Right-click on minimap: issue Move / Attack-Move for selected vehicles, or SetRally for selected factories.
	if over && act.OrderClick && world != nil && !spectator && sel != nil && sel.count() > 0 {
		wp := m.screenToWorld(act.MouseScreenX, act.MouseScreenY, inner)
		var vehicles, factories []uint32
		for i := range snaps {
			u := &snaps[i]
			if !sel.isSelected(u.ID) || u.Team != playerTeam {
				continue
			}
			if u.Kind == sim.EntityVehicle {
				vehicles = append(vehicles, u.ID)
			} else if u.Kind == sim.EntityStructure && u.IsFactory {
				factories = append(factories, u.ID)
			}
		}
		shiftQueue := act.ShiftDown
		if len(vehicles) > 0 {
			kind := sim.CmdMove
			if sel.attackMoveArmed {
				kind = sim.CmdAttackMove
				if !shiftQueue {
					sel.attackMoveArmed = false
				}
			} else if sel.patrolArmed {
				kind = sim.CmdPatrol
				if !shiftQueue {
					sel.patrolArmed = false
				}
			}
			world.Enqueue(sim.Command{
				Player:  playerTeam,
				Kind:    kind,
				UnitIDs: vehicles,
				Target:  wp,
				Queue:   shiftQueue,
			})
		} else if len(factories) > 0 {
			world.Enqueue(sim.Command{
				Player:  playerTeam,
				Kind:    sim.CmdSetRally,
				UnitIDs: factories,
				Target:  wp,
			})
		}
		return true
	}

	return over
}

// Draw renders the minimap panel, terrain+sector texture, flags, structures, units, alert pings, and camera viewport box.
func (m *minimapWidget) Draw(
	ctx *ui.Context,
	view sim.View,
	snaps []sim.UnitSnapshot,
	cam *Camera,
	aspect float64,
	topOffset float32,
	pings []minimapPing,
) ui.Rect {
	outer := m.Rect(ctx.ScreenW, topOffset, ctx.Scale)
	if outer.W <= 0 || outer.H <= 0 || !m.texReady || view == nil {
		return ui.Rect{}
	}
	m.syncSectors(view)

	ctx.Panel(outer)
	inner := m.innerRect(outer, ctx.Scale)

	src := rl.NewRectangle(0, 0, float32(m.texW), float32(m.texH))
	dst := rl.NewRectangle(inner.X, inner.Y, inner.W, inner.H)
	rl.DrawTexturePro(m.tex, src, dst, rl.NewVector2(0, 0), 0, rl.White)

	// 1. Sector flag markers
	for _, s := range view.SectorStates() {
		if !s.HasFlag {
			continue
		}
		fx, fy := m.worldToScreen(s.FlagPos.X, s.FlagPos.Y, inner)
		col := ui.TeamAccent(s.Owner)
		if s.Owner < 0 {
			col = rl.NewColor(214, 222, 232, 230)
		}
		if s.Contested {
			rl.DrawCircleLines(int32(fx), int32(fy), 5.5, rl.NewColor(250, 206, 74, 245))
		} else if s.CaptureProgress > 0.01 {
			rl.DrawCircleLines(int32(fx), int32(fy), 5.0, ui.TeamAccent(s.CapturingTeam))
		}
		rl.DrawPoly(rl.NewVector2(fx, fy), 4, 3.6, 0, rl.NewColor(10, 14, 18, 225))
		rl.DrawPoly(rl.NewVector2(fx, fy), 4, 2.5, 0, col)
	}

	// 1b. Active Radar Complex sweep circles on minimap
	for _, rz := range view.RadarZones() {
		rx, ry := m.worldToScreen(rz.Center.X, rz.Center.Y, inner)
		radPx := float32(rz.Radius / math.Max(1.0, m.mapW) * float64(inner.W))
		if radPx >= 3.0 {
			c := rl.NewColor(72, 224, 252, 145)
			if rz.Team == 1 {
				c = rl.NewColor(255, 134, 128, 120)
			}
			rl.DrawCircleLines(int32(rx), int32(ry), radPx, c)
		}
	}

	// 2. Structures (HQs, Factories, Power Stations, Radars, Repair Bays, Turrets) & living mobile units
	gd := view.GameData()
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() {
			continue
		}
		ux, uy := m.worldToScreen(u.Pos.X, u.Pos.Y, inner)
		col := minimapTeamColor(u.Team)
		if u.Collapsed {
			col = rl.NewColor(112, 108, 104, 210)
		}

		if u.Kind == sim.EntityStructure {
			if u.IsHQ {
				rl.DrawRectangle(int32(ux-4), int32(uy-4), 8, 8, rl.White)
				rl.DrawRectangle(int32(ux-3), int32(uy-3), 6, 6, col)
			} else if u.FacilityKind == "power_station" {
				rl.DrawRectangle(int32(ux-3), int32(uy-3), 6, 6, rl.NewColor(252, 212, 54, 240))
				rl.DrawRectangle(int32(ux-2), int32(uy-2), 4, 4, col)
			} else if u.FacilityKind == "radar" {
				rl.DrawCircle(int32(ux), int32(uy), 3.4, rl.NewColor(72, 224, 252, 240))
				rl.DrawCircle(int32(ux), int32(uy), 2.1, col)
			} else if u.FacilityKind == "repair_facility" {
				rl.DrawRectangle(int32(ux-3), int32(uy-3), 6, 6, rl.NewColor(72, 228, 124, 240))
				rl.DrawRectangle(int32(ux-2), int32(uy-2), 4, 4, col)
			} else if u.IsFactory {
				if u.TypeKey == "robot_factory" {
					rl.DrawRectangle(int32(ux-3), int32(uy-3), 6, 6, rl.NewColor(96, 226, 248, 240))
					rl.DrawRectangle(int32(ux-2), int32(uy-2), 4, 4, col)
				} else {
					rl.DrawRectangle(int32(ux-3), int32(uy-3), 6, 6, rl.NewColor(12, 16, 22, 240))
					rl.DrawRectangle(int32(ux-2), int32(uy-2), 4, 4, col)
				}
			} else {
				// Gun turret / defence
				if u.UnderConstruction {
					col = rl.NewColor(96, 226, 248, 230)
				}
				rl.DrawRectangle(int32(ux-2), int32(uy-2), 4, 4, rl.NewColor(12, 16, 22, 220))
				rl.DrawRectangle(int32(ux-1.5), int32(uy-1.5), 3, 3, col)
			}
			continue
		}

		if u.Kind == sim.EntityVehicle {
			r := float32(2.0)
			if uDef, ok := gd.Units.Units[u.TypeKey]; ok {
				switch uDef.Class {
				case data.SizeXS:
					r = 1.65
				case data.SizeM:
					r = 2.5
				case data.SizeL:
					r = 3.2
				case data.SizeXL:
					r = 4.2
				}
			}
			rl.DrawCircleV(rl.NewVector2(ux, uy), r+0.7, rl.NewColor(10, 14, 18, 200))
			rl.DrawCircleV(rl.NewVector2(ux, uy), r, col)
		}
	}

	// 2b. Alert ping rings (expanding & fading circles clipped inside the minimap interior)
	if len(pings) > 0 {
		rl.BeginScissorMode(int32(inner.X), int32(inner.Y), int32(inner.W), int32(inner.H))
		for _, p := range pings {
			if p.MaxAge <= 0 {
				continue
			}
			t := vec.Clamp(p.Age/p.MaxAge, 0, 1)
			px, py := m.worldToScreen(p.Pos.X, p.Pos.Y, inner)
			a := uint8(math.Round((1.0 - t) * 245))
			col := rl.NewColor(p.Color.R, p.Color.G, p.Color.B, a)
			r1 := float32(3.5 + t*22.0*float64(ctx.Scale))
			rl.DrawCircleLines(int32(px), int32(py), r1, col)
			if t > 0.18 {
				t2 := vec.Clamp((t-0.18)/0.82, 0, 1)
				r2 := float32(2.5 + t2*16.0*float64(ctx.Scale))
				a2 := uint8(math.Round((1.0 - t2) * 210))
				rl.DrawCircleLines(int32(px), int32(py), r2, rl.NewColor(p.Color.R, p.Color.G, p.Color.B, a2))
			}
		}
		rl.EndScissorMode()
	}

	// 3. Camera viewport rectangle (accounting for pitch foreshortening along Y)
	if cam != nil {
		sinP := math.Max(0.5, math.Sin(cam.PitchDeg*math.Pi/180.0))
		halfH := (cam.OrthoHeight * 0.5) / sinP
		halfW := cam.OrthoHeight * 0.5 * aspect
		x0, y0 := m.worldToScreen(cam.X-halfW, cam.Y-halfH, inner)
		x1, y1 := m.worldToScreen(cam.X+halfW, cam.Y+halfH, inner)
		rx := float32(math.Max(float64(inner.X), float64(x0)))
		ry := float32(math.Max(float64(inner.Y), float64(y0)))
		rx2 := float32(math.Min(float64(inner.X+inner.W), float64(x1)))
		ry2 := float32(math.Min(float64(inner.Y+inner.H), float64(y1)))
		rw := rx2 - rx
		rh := ry2 - ry
		if rw >= 3 && rh >= 3 {
			rl.DrawRectangleLinesEx(rl.NewRectangle(rx, ry, rw, rh), 1.4, rl.NewColor(246, 250, 255, 230))
		}
	}

	// Inner border + subtle mode badge in bottom-right corner
	ctx.Box(inner, rl.Blank, ctx.Style.PanelBorder)
	if outer.Contains(ctx.MouseX, ctx.MouseY) {
		ctx.ConsumedMouse = true
		lbl := "[M] Large"
		if m.mode == minimapLarge {
			lbl = "[M] Hide"
		}
		bw := ctx.S(58)
		bh := ctx.S(16)
		ctx.Badge(ui.R(inner.X+inner.W-bw-2, inner.Y+inner.H-bh-2, bw, bh), lbl, rl.NewColor(12, 16, 22, 205), ctx.Style.TextMuted)
	}
	return outer
}

func minimapTeamColor(team int) rl.Color {
	switch team {
	case 0:
		return rl.NewColor(84, 186, 255, 255)
	case 1:
		return rl.NewColor(255, 92, 84, 255)
	default:
		return rl.NewColor(196, 204, 214, 255)
	}
}

func blendRGBA(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		R: clampByteU8(vec.Lerp(float64(a.R), float64(b.R), t)),
		G: clampByteU8(vec.Lerp(float64(a.G), float64(b.G), t)),
		B: clampByteU8(vec.Lerp(float64(a.B), float64(b.B), t)),
		A: 255,
	}
}

func clampByteU8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}
