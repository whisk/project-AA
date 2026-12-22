package client

import (
	"math"
	"sort"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/combat"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	boxDragThresholdPx       = 1.0
	clickFallbackThresholdPx = 10.0
	doubleClickWindow        = 0.35
)

type orderFeedback struct {
	pos   vec.Vec3
	color rl.Color
	timer float64
}

// selectionState manages player unit selection, instant box-drag selection, double-click type selection,
// control groups (0-9), attack-move targeting mode, and 2D screen-space tactical overlays.
type selectionState struct {
	selected map[uint32]bool
	groups   [10][]uint32

	boxDragging   bool
	boxStart      rl.Vector2
	boxCur        rl.Vector2
	boxStartHover vec.Vec3
	boxStartOK    bool

	attackMoveArmed   bool
	attackGroundArmed bool
	patrolArmed       bool

	lastClickUnit uint32
	lastClickTime float64

	lastGroupKey  int
	lastGroupTime float64

	keymap          *Keymap
	rangeCircleMode RangeCircleMode
	playerTeam      int

	ping orderFeedback
}

func newSelectionState() *selectionState {
	return &selectionState{
		selected:        make(map[uint32]bool, 32),
		lastGroupKey:    -1,
		keymap:          NewKeymap(nil),
		rangeCircleMode: RangeCirclesSelected,
	}
}

func (s *selectionState) clear() {
	for id := range s.selected {
		delete(s.selected, id)
	}
	s.attackMoveArmed = false
	s.attackGroundArmed = false
	s.patrolArmed = false
	s.boxDragging = false
}

func (s *selectionState) count() int {
	return len(s.selected)
}

func (s *selectionState) isSelected(id uint32) bool {
	return s.selected[id]
}

func (s *selectionState) selectedIDs() []uint32 {
	if len(s.selected) == 0 {
		return nil
	}
	out := make([]uint32, 0, len(s.selected))
	for id := range s.selected {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// prune removes dead, drowned, or vanished units from selection and control groups.
func (s *selectionState) prune(snaps []sim.UnitSnapshot) {
	alive := make(map[uint32]bool, len(snaps))
	for i := range snaps {
		if snaps[i].Kind.IsSelectable() {
			alive[snaps[i].ID] = true
		}
	}
	for id := range s.selected {
		if !alive[id] {
			delete(s.selected, id)
		}
	}
	for g := range s.groups {
		if len(s.groups[g]) == 0 {
			continue
		}
		kept := s.groups[g][:0]
		for _, id := range s.groups[g] {
			if alive[id] {
				kept = append(kept, id)
			}
		}
		s.groups[g] = kept
	}
	if len(s.selected) == 0 {
		s.attackMoveArmed = false
		s.attackGroundArmed = false
		s.patrolArmed = false
	}
}

// unitScreenRect computes the projected logical-screen bounding rectangle of a unit.
func unitScreenRect(u *sim.UnitSnapshot, alpha float64, rlCam rl.Camera3D, cam *Camera, minHalfPx float32) ui.Rect {
	pos := u.PrevPos.Lerp(u.Pos, alpha)
	z := vec.Lerp(u.PrevZ, u.Z, alpha)
	sp := rl.GetWorldToScreen(rl.NewVector3(float32(pos.X), float32(z+0.65), float32(pos.Y)), rlCam)

	screenH := float64(rl.GetScreenHeight())
	if screenH <= 0 {
		screenH = 720
	}
	pxPerWorld := screenH / math.Max(1.0, cam.OrthoHeight)
	r := math.Max(1.45, u.Radius*1.16)
	pitchSin := math.Sin(cam.PitchDeg * math.Pi / 180.0)

	halfW := float32(r * pxPerWorld)
	halfH := float32(r * pxPerWorld * math.Max(0.75, pitchSin))
	if halfW < minHalfPx {
		halfW = minHalfPx
	}
	if halfH < minHalfPx {
		halfH = minHalfPx
	}
	return ui.R(sp.X-halfW, sp.Y-halfH, halfW*2, halfH*2)
}

func rectsOverlap(ax0, ay0, ax1, ay1 float32, b ui.Rect) bool {
	return ax0 <= b.X+b.W && ax1 >= b.X && ay0 <= b.Y+b.H && ay1 >= b.Y
}

// handleInput processes RTS selection, instant box-drag, double-click, control groups, and A/S/H/right-click orders.
func (s *selectionState) handleInput(
	world *sim.World,
	snaps []sim.UnitSnapshot,
	alpha float64,
	cam *Camera,
	act FrameActions,
	hoverPos vec.Vec3,
	hoverOK bool,
	sandboxMode bool,
	playerTeam int,
	dt float64,
	escConsumed bool,
	uiBlocked bool,
) {
	if s.ping.timer > 0 {
		s.ping.timer -= dt
	}

	now := rl.GetTime()
	shiftDown := act.ShiftDown
	ctrlOrCmd := act.CtrlDown || act.CmdDown
	altDown := act.AltDown
	rlCam := cam.RaylibCamera()

	// 1. Escape cancels armed order modes first, then clears selection (unless already consumed)
	if !escConsumed && rl.IsKeyPressed(rl.KeyEscape) {
		if s.attackMoveArmed || s.attackGroundArmed || s.patrolArmed {
			s.attackMoveArmed = false
			s.attackGroundArmed = false
			s.patrolArmed = false
		} else {
			s.clear()
		}
	}

	// 2. Unit order hotkeys (rebindable via Keymap: A attack-move, P patrol, G attack-ground, S stop, H hold)
	km := s.keymap
	if len(s.selected) > 0 {
		if km.Pressed(ActionAttackMove) {
			s.attackMoveArmed = !s.attackMoveArmed
			s.attackGroundArmed = false
			s.patrolArmed = false
		}
		if km.Pressed(ActionPatrol) {
			s.patrolArmed = !s.patrolArmed
			s.attackMoveArmed = false
			s.attackGroundArmed = false
		}
		if km.Pressed(ActionAttackGround) {
			s.attackGroundArmed = !s.attackGroundArmed
			s.attackMoveArmed = false
			s.patrolArmed = false
		}
		if km.Pressed(ActionStop) {
			s.attackMoveArmed = false
			s.attackGroundArmed = false
			s.patrolArmed = false
			world.Enqueue(sim.Command{
				Kind:    sim.CmdStop,
				Player:  playerTeam,
				UnitIDs: s.selectedIDs(),
			})
		}
		if km.Pressed(ActionHoldPosition) {
			s.attackMoveArmed = false
			s.attackGroundArmed = false
			s.patrolArmed = false
			world.Enqueue(sim.Command{
				Kind:    sim.CmdHoldPosition,
				Player:  playerTeam,
				UnitIDs: s.selectedIDs(),
			})
		}
	}

	// 3. Control groups (0-9): Ctrl/Cmd+digit assigns; digit recalls (Alt+digit in sandbox so 1-4 stay spawn keys)
	digitKeys := [10]int32{
		rl.KeyZero, rl.KeyOne, rl.KeyTwo, rl.KeyThree, rl.KeyFour,
		rl.KeyFive, rl.KeySix, rl.KeySeven, rl.KeyEight, rl.KeyNine,
	}
	for g, key := range digitKeys {
		if !rl.IsKeyPressed(key) {
			continue
		}
		if ctrlOrCmd {
			ids := s.selectedIDs()
			if len(ids) > 0 {
				s.groups[g] = append([]uint32(nil), ids...)
			}
			continue
		}
		// In sandbox mode, bare 1-8 spawn vehicles/boulders/turrets; Alt+0-9 (or bare 9/0) recall control groups
		if sandboxMode && !altDown && g >= 1 && g <= 8 {
			continue
		}
		if len(s.groups[g]) == 0 {
			continue
		}
		if !shiftDown {
			s.clear()
		}
		for _, id := range s.groups[g] {
			s.selected[id] = true
		}
		// Double-tap control group key centers camera on group centroid
		if s.lastGroupKey == g && now-s.lastGroupTime <= doubleClickWindow {
			if center, ok := groupCentroid(snaps, s.groups[g]); ok {
				cam.X = center.X
				cam.Y = center.Y
				cam.Clamp()
			}
			s.lastGroupKey = -1
		} else {
			s.lastGroupKey = g
			s.lastGroupTime = now
		}
	}

	// 4. Armed Attack-Move, Attack-Ground, or Patrol left-click
	if !uiBlocked && (s.attackMoveArmed || s.attackGroundArmed || s.patrolArmed) {
		if act.OrderClick {
			s.attackMoveArmed = false
			s.attackGroundArmed = false
			s.patrolArmed = false
			return
		}
		if act.SelectClick && hoverOK && len(s.selected) > 0 {
			cmdKind := sim.CmdAttackMove
			pingCol := rl.NewColor(246, 86, 78, 255)
			if s.attackGroundArmed {
				cmdKind = sim.CmdAttackGround
				pingCol = rl.NewColor(255, 162, 54, 255)
			} else if s.patrolArmed {
				cmdKind = sim.CmdPatrol
				pingCol = rl.NewColor(74, 218, 242, 255)
			}
			fullSpeed := altDown || rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
			world.Enqueue(sim.Command{
				Kind:      cmdKind,
				Player:    playerTeam,
				UnitIDs:   s.selectedIDs(),
				Target:    hoverPos.XY(),
				Queue:     shiftDown,
				FullSpeed: fullSpeed && (cmdKind == sim.CmdAttackMove || cmdKind == sim.CmdPatrol),
			})
			s.setPing(hoverPos, pingCol)
			if !shiftDown {
				s.attackMoveArmed = false
				s.attackGroundArmed = false
				s.patrolArmed = false
			}
			return
		}
	}

	// 5. Left-click / instant box-drag selection (trackpad-friendly)
	if !uiBlocked && act.SelectClick {
		s.boxDragging = true
		s.boxStart = rl.NewVector2(act.ClickStartX, act.ClickStartY)
		s.boxCur = rl.NewVector2(act.MouseScreenX, act.MouseScreenY)
		s.boxStartHover = hoverPos
		s.boxStartOK = hoverOK
	}
	if s.boxDragging && act.LeftDown {
		s.boxCur = rl.NewVector2(act.MouseScreenX, act.MouseScreenY)
	}
	if s.boxDragging && (act.LeftReleased || !act.LeftDown) {
		s.boxDragging = false
		s.boxCur = rl.NewVector2(act.MouseScreenX, act.MouseScreenY)
		dragDist := math.Hypot(float64(s.boxCur.X-s.boxStart.X), float64(s.boxCur.Y-s.boxStart.Y))
		if dragDist >= clickFallbackThresholdPx {
			s.applyBoxSelect(snaps, alpha, rlCam, cam, shiftDown, playerTeam)
		} else if dragDist >= boxDragThresholdPx {
			// Short drag (2..10 px): check box overlap first; if <=1 unit or finger drift on tap, use click-select
			// (preserving double-click type selection and forgiving slight trackpad drift on single taps).
			if count := s.countBoxHits(snaps, alpha, rlCam, cam, playerTeam); count > 1 {
				s.applyBoxSelect(snaps, alpha, rlCam, cam, shiftDown, playerTeam)
			} else {
				s.applyClickSelectWithFallback(snaps, alpha, hoverPos, hoverOK, rlCam, cam, shiftDown, now)
			}
		} else {
			s.applyClickSelectWithFallback(snaps, alpha, hoverPos, hoverOK, rlCam, cam, shiftDown, now)
		}
	}

	// 6. Right-click order (Set Rally for factories, Move on ground, Attack on enemy unit)
	if !uiBlocked && act.OrderClick && hoverOK && len(s.selected) > 0 {
		selIDs := s.selectedIDs()
		if selectedOnlyFactories(snaps, s.selected) {
			world.Enqueue(sim.Command{
				Kind:    sim.CmdSetRally,
				Player:  playerTeam,
				UnitIDs: selIDs,
				Target:  hoverPos.XY(),
			})
			s.setPing(hoverPos, rl.NewColor(84, 224, 248, 255))
			return
		}
		selTeam := primarySelectionTeam(snaps, s.selected)
		ctrlDown := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
		if ctrlDown && world != nil && world.Terrain() != nil {
			if deckZ, _, bIdx, sIdx, onDeck := world.Terrain().BridgeDeckAt(hoverPos.X, hoverPos.Y); onDeck {
				seg := &world.Terrain().Bridges[bIdx].Segments[sIdx]
				world.Enqueue(sim.Command{
					Kind:    sim.CmdAttackGround,
					Player:  playerTeam,
					UnitIDs: selIDs,
					Target:  seg.Pos,
					Queue:   shiftDown,
				})
				s.setPing(vec.V3(seg.Pos.X, seg.Pos.Y, deckZ), rl.NewColor(255, 134, 54, 255))
				return
			}
		}
		picked := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, act.MouseScreenX, act.MouseScreenY)
		// Engineer right-click on friendly damaged unit or damaged/collapsed structure -> CmdRepair!
		if picked != nil && picked.Team == playerTeam && world != nil && world.GameData() != nil {
			gd := world.GameData()
			needsRepair := !picked.Indestructible && !picked.UnderConstruction &&
				(picked.Collapsed || (picked.MaxHP > 0 && picked.HP < picked.MaxHP-0.5))
			if needsRepair {
				var engIDs []uint32
				for i := range snaps {
					u := &snaps[i]
					if s.selected[u.ID] && u.Kind == sim.EntityVehicle && u.Team == playerTeam && gd.Units.Units[u.TypeKey].IsEngineer {
						engIDs = append(engIDs, u.ID)
					}
				}
				if len(engIDs) > 0 {
					world.Enqueue(sim.Command{
						Kind:         sim.CmdRepair,
						Player:       playerTeam,
						UnitIDs:      engIDs,
						Target:       picked.Pos,
						TargetUnitID: picked.ID,
						Queue:        shiftDown,
					})
					s.setPing(vec.V3(picked.Pos.X, picked.Pos.Y, picked.Z), rl.NewColor(84, 242, 148, 255))
					return
				}
			}
		}
		if picked != nil && picked.Team >= 0 && selTeam >= 0 && picked.Team != selTeam {
			world.Enqueue(sim.Command{
				Kind:         sim.CmdAttack,
				Player:       playerTeam,
				UnitIDs:      selIDs,
				Target:       picked.Pos,
				TargetUnitID: picked.ID,
				Queue:        shiftDown,
			})
			s.setPing(vec.V3(picked.Pos.X, picked.Pos.Y, picked.Z), rl.NewColor(246, 86, 78, 255))
		} else {
			fullSpeed := altDown || rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
			world.Enqueue(sim.Command{
				Kind:      sim.CmdMove,
				Player:    playerTeam,
				UnitIDs:   selIDs,
				Target:    hoverPos.XY(),
				Queue:     shiftDown,
				FullSpeed: fullSpeed,
			})
			pingCol := rl.NewColor(88, 242, 132, 255)
			if fullSpeed {
				pingCol = rl.NewColor(112, 255, 198, 255)
			}
			s.setPing(hoverPos, pingCol)
		}
	}
}

func (s *selectionState) setPing(pos vec.Vec3, col rl.Color) {
	s.ping = orderFeedback{pos: pos, color: col, timer: 0.9}
}

func (s *selectionState) boxHitLists(
	snaps []sim.UnitSnapshot,
	alpha float64,
	rlCam rl.Camera3D,
	cam *Camera,
	playerTeam int,
) (friendly, anyTeam []uint32) {
	minX := float32(math.Min(float64(s.boxStart.X), float64(s.boxCur.X)))
	maxX := float32(math.Max(float64(s.boxStart.X), float64(s.boxCur.X)))
	minY := float32(math.Min(float64(s.boxStart.Y), float64(s.boxCur.Y)))
	maxY := float32(math.Max(float64(s.boxStart.Y), float64(s.boxCur.Y)))

	var friendlyVehicles []uint32
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsSelectable() {
			continue
		}
		rect := unitScreenRect(u, alpha, rlCam, cam, 6.0)
		if rectsOverlap(minX, minY, maxX, maxY, rect) {
			anyTeam = append(anyTeam, u.ID)
			if u.Team == playerTeam {
				friendly = append(friendly, u.ID)
				if u.Kind.IsVehicle() {
					friendlyVehicles = append(friendlyVehicles, u.ID)
				}
			}
		}
	}
	if len(friendlyVehicles) > 0 {
		friendly = friendlyVehicles
	}
	return friendly, anyTeam
}

func chooseTeamBoxHits(friendly, anyTeam []uint32) []uint32 {
	if len(friendly) > 0 {
		return friendly
	}
	return anyTeam
}

func (s *selectionState) countBoxHits(
	snaps []sim.UnitSnapshot,
	alpha float64,
	rlCam rl.Camera3D,
	cam *Camera,
	playerTeam int,
) int {
	friendly, anyTeam := s.boxHitLists(snaps, alpha, rlCam, cam, playerTeam)
	return len(chooseTeamBoxHits(friendly, anyTeam))
}

func (s *selectionState) applyBoxSelect(
	snaps []sim.UnitSnapshot,
	alpha float64,
	rlCam rl.Camera3D,
	cam *Camera,
	shiftDown bool,
	playerTeam int,
) {
	friendly, anyTeam := s.boxHitLists(snaps, alpha, rlCam, cam, playerTeam)
	picked := chooseTeamBoxHits(friendly, anyTeam)
	if !shiftDown {
		s.clear()
	}
	for _, id := range picked {
		s.selected[id] = true
	}
}

func (s *selectionState) applyClickSelectWithFallback(
	snaps []sim.UnitSnapshot,
	alpha float64,
	hoverPos vec.Vec3,
	hoverOK bool,
	rlCam rl.Camera3D,
	cam *Camera,
	shiftDown bool,
	now float64,
) {
	// Try release point first, then press point (handles slight finger drift during MacBook trackpad tap)
	picked := pickUnitAt(snaps, alpha, hoverPos, hoverOK, rlCam, cam, s.boxCur.X, s.boxCur.Y)
	if picked == nil {
		picked = pickUnitAt(snaps, alpha, s.boxStartHover, s.boxStartOK, rlCam, cam, s.boxStart.X, s.boxStart.Y)
	}
	if picked == nil {
		if !shiftDown {
			s.clear()
		}
		s.lastClickUnit = 0
		return
	}

	// Double-click selects all visible living units of the same type and team on screen
	if picked.ID == s.lastClickUnit && now-s.lastClickTime <= doubleClickWindow {
		sw := float32(rl.GetScreenWidth())
		sh := float32(rl.GetScreenHeight())
		if !shiftDown {
			s.clear()
		}
		for i := range snaps {
			u := &snaps[i]
			if !u.Kind.IsSelectable() || u.TypeKey != picked.TypeKey || u.Team != picked.Team {
				continue
			}
			pos := u.PrevPos.Lerp(u.Pos, alpha)
			z := vec.Lerp(u.PrevZ, u.Z, alpha)
			sp := rl.GetWorldToScreen(rl.NewVector3(float32(pos.X), float32(z+0.65), float32(pos.Y)), rlCam)
			if sp.X >= 0 && sp.X <= sw && sp.Y >= 0 && sp.Y <= sh {
				s.selected[u.ID] = true
			}
		}
		s.lastClickUnit = 0
		return
	}

	s.lastClickUnit = picked.ID
	s.lastClickTime = now

	if shiftDown {
		if s.selected[picked.ID] {
			delete(s.selected, picked.ID)
		} else {
			s.selected[picked.ID] = true
		}
		return
	}
	s.clear()
	s.selected[picked.ID] = true
}

func pickUnitAt(
	snaps []sim.UnitSnapshot,
	alpha float64,
	hoverPos vec.Vec3,
	hoverOK bool,
	rlCam rl.Camera3D,
	cam *Camera,
	mx, my float32,
) *sim.UnitSnapshot {
	var best *sim.UnitSnapshot
	bestScore := 1e9
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsSelectable() {
			continue
		}
		pos := u.PrevPos.Lerp(u.Pos, alpha)
		rect := unitScreenRect(u, alpha, rlCam, cam, 11.0)
		// Generous 5px outer cushion makes single-clicking moving/small tanks crisp on trackpads
		hitRect := ui.R(rect.X-5, rect.Y-5, rect.W+10, rect.H+10)
		cx := rect.X + rect.W*0.5
		cy := rect.Y + rect.H*0.5
		pxDist := math.Hypot(float64(cx-mx), float64(cy-my))

		worldHit := false
		worldDist := 1e6
		if hoverOK {
			worldDist = pos.Dist(hoverPos.XY())
			worldR := math.Max(2.4, u.Radius*1.4)
			worldHit = worldDist <= worldR
		}

		if hitRect.Contains(mx, my) || worldHit || pxDist <= 22.0 {
			score := pxDist
			if worldHit {
				score = worldDist * 2.0
			}
			if score < bestScore {
				bestScore = score
				best = u
			}
		}
	}
	return best
}

func primarySelectionTeam(snaps []sim.UnitSnapshot, sel map[uint32]bool) int {
	for i := range snaps {
		if sel[snaps[i].ID] {
			return snaps[i].Team
		}
	}
	return -1
}

func selectedOnlyFactories(snaps []sim.UnitSnapshot, sel map[uint32]bool) bool {
	found := false
	for i := range snaps {
		u := &snaps[i]
		if !sel[u.ID] {
			continue
		}
		found = true
		if u.Kind != sim.EntityStructure || !u.IsFactory {
			return false
		}
	}
	return found
}

func groupCentroid(snaps []sim.UnitSnapshot, ids []uint32) (vec.Vec2, bool) {
	idSet := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var sum vec.Vec2
	cnt := 0
	for i := range snaps {
		if idSet[snaps[i].ID] {
			sum = sum.Add(snaps[i].Pos)
			cnt++
		}
	}
	if cnt == 0 {
		return vec.Vec2{}, false
	}
	return sum.Scale(1.0 / float64(cnt)), true
}

// singleSelectedUnit returns the sole selected living unit when exactly 1 unit is selected,
// or nil when 0 or multiple units are selected.
func (s *selectionState) singleSelectedUnit(snaps []sim.UnitSnapshot) *sim.UnitSnapshot {
	if len(s.selected) != 1 {
		return nil
	}
	for i := range snaps {
		if s.selected[snaps[i].ID] && snaps[i].Kind.IsAlive() {
			return &snaps[i]
		}
	}
	return nil
}

// effectiveRangeAlongDir computes the furthest ground distance along unit vector dir from origin
// (at shooterZ) that lies within wDef's data-driven high-ground EffectiveRange. On flat or uphill
// ground this equals wDef.Range; when looking down from high ground it extends smoothly to the cap.
func effectiveRangeAlongDir(
	origin vec.Vec2,
	shooterZ float64,
	dir vec.Vec2,
	wDef data.WeaponDef,
	cfg data.WeaponsConfig,
	ter *terrain.Terrain,
) float64 {
	baseR := wDef.Range
	if baseR <= 0 || ter == nil || cfg.HighGroundRangeBonusPerUnit <= 0 {
		return baseR
	}
	maxCap := cfg.HighGroundRangeBonusCap
	if maxCap <= 0 {
		maxCap = 0.30
	}
	maxR := baseR * (1.0 + maxCap)

	pBase := origin.Add(dir.Scale(baseR))
	rAtBase := combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(pBase.X, pBase.Y), cfg)
	pMax := origin.Add(dir.Scale(maxR))
	rAtMax := combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(pMax.X, pMax.Y), cfg)
	if rAtBase <= baseR+1e-3 && rAtMax <= baseR+1e-3 {
		return baseR
	}
	if rAtMax >= maxR-1e-3 {
		return maxR
	}

	// Exact flat-valley fast path: if the range predicted at rAtMax (or rAtBase) matches itself.
	if rAtMax > baseR+1e-3 {
		pEst := origin.Add(dir.Scale(rAtMax))
		rAtEst := combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(pEst.X, pEst.Y), cfg)
		if math.Abs(rAtEst-rAtMax) <= 0.25 {
			return rAtMax
		}
	}
	if rAtBase > baseR+1e-3 {
		pEst := origin.Add(dir.Scale(rAtBase))
		rAtEst := combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(pEst.X, pEst.Y), cfg)
		if math.Abs(rAtEst-rAtBase) <= 0.25 {
			return rAtBase
		}
	}

	// General sloped/stepped terrain: scan inward from maxR to baseR and refine.
	const steps = 6
	lo := baseR
	hi := maxR
	for i := 1; i <= steps; i++ {
		d := maxR - (maxR-baseR)*float64(i)/float64(steps)
		p := origin.Add(dir.Scale(d))
		if d <= combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(p.X, p.Y), cfg) {
			lo = d
			hi = math.Min(maxR, d+(maxR-baseR)/float64(steps))
			break
		}
	}
	for iter := 0; iter < 3; iter++ {
		mid := 0.5 * (lo + hi)
		p := origin.Add(dir.Scale(mid))
		if mid <= combat.EffectiveRange(wDef, shooterZ, ter.HeightAt(p.X, p.Y), cfg) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// drawWeaponRange2D draws a translucent dotted range ring around a single selected unit (plus an
// inner dead-zone ring when the weapon has minRange > 0, such as artillery).
func drawWeaponRange2D(
	ter *terrain.Terrain,
	gd *data.GameData,
	u *sim.UnitSnapshot,
	alpha float64,
	cam *Camera,
	rlCam rl.Camera3D,
) {
	if ter == nil || gd == nil || u == nil {
		return
	}
	uDef, ok := gd.Units.Units[u.TypeKey]
	if !ok || uDef.Weapon == "" {
		return
	}
	wDef, ok := gd.Weapons.Weapons[uDef.Weapon]
	if !ok || wDef.Range <= 0 {
		return
	}

	origin := u.PrevPos.Lerp(u.Pos, alpha)
	shooterZ := vec.Lerp(u.PrevZ, u.Z, alpha)
	screenW := float32(rl.GetScreenWidth())
	screenH := float32(rl.GetScreenHeight())
	if screenW <= 0 {
		screenW = 1280
	}
	if screenH <= 0 {
		screenH = 720
	}
	pxPerWorld := float64(screenH) / math.Max(1.0, cam.OrthoHeight)
	dotR := float32(vec.Clamp(pxPerWorld*0.20, 1.35, 2.2))

	mapW := float64(ter.Width)
	mapH := float64(ter.Height)
	drawRing := func(baseRadius float64, useHighGround bool, r float32, fillCol rl.Color) {
		stepWorld := vec.Clamp(baseRadius*0.042, 2.2, 4.2)
		count := int(math.Round((2.0 * math.Pi * baseRadius) / stepWorld))
		if count < 36 {
			count = 36
		}
		dAng := (2.0 * math.Pi) / float64(count)
		for i := 0; i < count; i++ {
			ang := float64(i) * dAng
			dir := vec.V2(math.Cos(ang), math.Sin(ang))
			dist := baseRadius
			if useHighGround {
				dist = effectiveRangeAlongDir(origin, shooterZ, dir, wDef, gd.Weapons, ter)
			}
			wx := origin.X + dir.X*dist
			wy := origin.Y + dir.Y*dist
			if wx < 0 || wx > mapW || wy < 0 || wy > mapH {
				continue
			}
			wz := math.Max(ter.HeightAt(wx, wy), ter.WaterLevel) + 0.30
			sp := rl.GetWorldToScreen(rl.NewVector3(float32(wx), float32(wz), float32(wy)), rlCam)
			if sp.X < -8 || sp.X > screenW+8 || sp.Y < -8 || sp.Y > screenH+8 {
				continue
			}
			rl.DrawCircleV(sp, r, fillCol)
		}
	}

	// Outer maximum weapon range: clean translucent red dots
	drawRing(
		wDef.Range,
		true,
		dotR,
		rl.NewColor(246, 72, 66, 178),
	)
	// Inner minimum firing range (dead zone for artillery)
	if wDef.MinRange > 0 {
		drawRing(
			wDef.MinRange,
			false,
			dotR*0.85,
			rl.NewColor(255, 148, 72, 148),
		)
	}
}

// drawOverlays2D renders always-on-top 2D screen-space weapon range ring (single unit), order path
// traces, queued legs, waypoint markers, tactical corner-bracket selection frames, and click-order
// pings AFTER EndMode3D so terrain ridges, cliffs, water, and tank hulls never occlude or clip them.
func (s *selectionState) drawOverlays2D(ter *terrain.Terrain, gd *data.GameData, snaps []sim.UnitSnapshot, alpha float64, cam *Camera) {
	rcMode := s.rangeCircleMode
	if rcMode == "" {
		rcMode = RangeCirclesSelected
	}
	if len(s.selected) == 0 && s.ping.timer <= 0 && rcMode != RangeCirclesAlways {
		return
	}
	rlCam := cam.RaylibCamera()
	project := func(wx, wy, wz float64) rl.Vector2 {
		return rl.GetWorldToScreen(rl.NewVector3(float32(wx), float32(wz), float32(wy)), rlCam)
	}

	// Pass 0: Weapon range rings (respecting Settings.RangeCircles: selected / always / never)
	switch rcMode {
	case RangeCirclesSelected:
		if sole := s.singleSelectedUnit(snaps); sole != nil {
			drawWeaponRange2D(ter, gd, sole, alpha, cam, rlCam)
		}
	case RangeCirclesAlways:
		drawn := 0
		for i := range snaps {
			u := &snaps[i]
			if !u.Kind.IsAlive() || (s.playerTeam >= 0 && u.Team != s.playerTeam) {
				continue
			}
			if u.Kind == sim.EntityStructure && u.IsFactory {
				continue
			}
			drawWeaponRange2D(ter, gd, u, alpha, cam, rlCam)
			drawn++
			if drawn >= 16 {
				break
			}
		}
	}

	// Pass 1: Subtle semi-translucent dashed path, queued order traces & factory rally lines
	for i := range snaps {
		u := &snaps[i]
		if !s.selected[u.ID] {
			continue
		}
		if u.Kind == sim.EntityStructure && u.IsFactory && u.HasRally {
			pos := u.Pos
			rect := unitScreenRect(u, alpha, rlCam, cam, 12.0)
			centerPt := project(pos.X, pos.Y, math.Max(u.Z, ter.WaterLevel)+0.45)
			ry := math.Max(ter.HeightAt(u.RallyPos.X, u.RallyPos.Y), ter.WaterLevel) + 0.35
			rallyPt := project(u.RallyPos.X, u.RallyPos.Y, ry)
			trimmed := clipPolylineStartToRect([]rl.Vector2{centerPt, rallyPt}, rect, 2.0)
			if len(trimmed) >= 2 {
				rallyCol := rl.NewColor(84, 224, 248, 175)
				drawDashedPolyline2D(trimmed, 1.4, 7.0, 5.0, rallyCol)
				drawDiamondMarker2D(trimmed[len(trimmed)-1], 4.2, rallyCol)
			}
			continue
		}
		if u.Order.Kind == sim.OrderNone {
			continue
		}

		pos := u.PrevPos.Lerp(u.Pos, alpha)
		z := vec.Lerp(u.PrevZ, u.Z, alpha)
		rect := unitScreenRect(u, alpha, rlCam, cam, 9.0)

		lineCol := rl.NewColor(92, 245, 146, 140)
		if u.Order.Kind == sim.OrderAttackMove || u.Order.Kind == sim.OrderAttackUnit {
			lineCol = rl.NewColor(250, 96, 86, 155)
		} else if u.Order.Kind == sim.OrderAttackGround {
			lineCol = rl.NewColor(255, 168, 62, 165)
		} else if u.Order.Kind == sim.OrderPatrol {
			lineCol = rl.NewColor(74, 218, 242, 165)
		}

		// Build active leg screen polyline
		centerPt := project(pos.X, pos.Y, math.Max(z, ter.WaterLevel)+0.45)
		activePts := make([]rl.Vector2, 0, len(u.Waypoints)+1)
		activePts = append(activePts, centerPt)
		if len(u.Waypoints) > 0 {
			for _, wp := range u.Waypoints {
				wy := math.Max(ter.HeightAt(wp.X, wp.Y), ter.WaterLevel) + 0.35
				activePts = append(activePts, project(wp.X, wp.Y, wy))
			}
		} else if u.Order.Target.LenSq() > 0 {
			wy := math.Max(ter.HeightAt(u.Order.Target.X, u.Order.Target.Y), ter.WaterLevel) + 0.35
			activePts = append(activePts, project(u.Order.Target.X, u.Order.Target.Y, wy))
		}

		// Trim start of polyline to the unit's outer selection border so lines don't cut through the hull
		trimmed := clipPolylineStartToRect(activePts, rect, 2.0)
		if len(trimmed) >= 2 {
			drawDashedPolyline2D(trimmed, 1.25, 7.0, 5.0, lineCol)
			drawDiamondMarker2D(trimmed[len(trimmed)-1], 3.5, lineCol)
		}

		// Looped Patrol route circuit trace
		if u.Order.Kind == sim.OrderPatrol && len(u.PatrolRoute) >= 2 {
			loopCol := rl.NewColor(74, 218, 242, 118)
			rPts := make([]rl.Vector2, 0, len(u.PatrolRoute)+1)
			for _, pt := range u.PatrolRoute {
				wy := math.Max(ter.HeightAt(pt.X, pt.Y), ter.WaterLevel) + 0.35
				sp := project(pt.X, pt.Y, wy)
				rPts = append(rPts, sp)
				drawDiamondMarker2D(sp, 3.2, loopCol)
			}
			rPts = append(rPts, rPts[0])
			drawDashedPolyline2D(rPts, 1.15, 5.5, 5.5, loopCol)
		}

		prev := activePts[len(activePts)-1]
		// Shift-queued follow-up legs: lighter, thinner, wider-spaced dashes
		for _, q := range u.OrderQueue {
			qCol := rl.NewColor(126, 232, 172, 102)
			if q.Kind == sim.OrderAttackMove || q.Kind == sim.OrderAttackUnit {
				qCol = rl.NewColor(248, 134, 126, 115)
			} else if q.Kind == sim.OrderAttackGround {
				qCol = rl.NewColor(255, 184, 96, 120)
			}
			wy := math.Max(ter.HeightAt(q.Target.X, q.Target.Y), ter.WaterLevel) + 0.35
			cur := project(q.Target.X, q.Target.Y, wy)
			drawDashedPolyline2D([]rl.Vector2{prev, cur}, 1.05, 5.0, 6.0, qCol)
			drawDiamondMarker2D(cur, 2.8, qCol)
			prev = cur
		}
	}

	// Pass 2: Tactical 2D corner-bracket selection rectangles
	for i := range snaps {
		u := &snaps[i]
		if !s.selected[u.ID] {
			continue
		}
		rect := unitScreenRect(u, alpha, rlCam, cam, 9.0)
		accent := ui.TeamAccent(u.Team)
		leg := float32(vec.Clamp(float64(rect.W)*0.27, 4.5, 13.0))
		drawCornerBrackets2D(rect, leg, 2.0, accent)

		if u.Kind.IsVehicle() && u.MoveStance == sim.MoveHold {
			inner := rect.Inset(3.5)
			if inner.W > 6 && inner.H > 6 {
				innerLeg := float32(vec.Clamp(float64(inner.W)*0.22, 3.0, 8.0))
				drawCornerBrackets2D(inner, innerLeg, 1.5, rl.NewColor(250, 206, 86, 235))
			}
		}
	}

	// Pass 3: Always-on-top expanding click-order feedback ping
	if s.ping.timer > 0 {
		t := 1.0 - s.ping.timer/0.9
		screenH := float64(rl.GetScreenHeight())
		if screenH <= 0 {
			screenH = 720
		}
		pxPerWorld := screenH / math.Max(1.0, cam.OrthoHeight)
		r := float32(math.Max(6.0, (1.0+t*3.2)*pxPerWorld))
		a := uint8(vec.Clamp(1.0-t, 0, 1) * 235)
		py := math.Max(s.ping.pos.Z, ter.WaterLevel) + 0.25
		sp := project(s.ping.pos.X, s.ping.pos.Y, py)
		shadow := rl.NewColor(8, 12, 16, uint8(float64(a)*0.65))
		col := rl.NewColor(s.ping.color.R, s.ping.color.G, s.ping.color.B, a)
		rl.DrawRing(sp, r-1.2, r+1.6, 0, 360, 28, shadow)
		rl.DrawRing(sp, r-0.5, r+1.0, 0, 360, 28, col)
		// Crisp inner crosshair ticks
		tick := float32(4.0)
		rl.DrawLineEx(rl.NewVector2(sp.X-tick, sp.Y), rl.NewVector2(sp.X+tick, sp.Y), 1.5, col)
		rl.DrawLineEx(rl.NewVector2(sp.X, sp.Y-tick), rl.NewVector2(sp.X, sp.Y+tick), 1.5, col)
	}
}

// clipPolylineStartToRect trims the beginning of a screen-space polyline to the outer edge
// of the unit's selection rectangle (plus padPx) so path traces begin at the unit border rather
// than cutting across the unit hull.
func clipPolylineStartToRect(pts []rl.Vector2, r ui.Rect, padPx float32) []rl.Vector2 {
	if len(pts) < 2 {
		return pts
	}
	cx := r.X + r.W*0.5
	cy := r.Y + r.H*0.5
	halfW := float64(r.W*0.5 + padPx)
	halfH := float64(r.H*0.5 + padPx)

	// Walk segments until we exit the padded unit box
	for i := 0; i < len(pts)-1; i++ {
		a, b := pts[i], pts[i+1]
		dx := float64(b.X - a.X)
		dy := float64(b.Y - a.Y)
		segLen := math.Hypot(dx, dy)
		if segLen < 1e-3 {
			continue
		}
		// Check if b is still inside the padded box
		if math.Abs(float64(b.X-cx)) <= halfW && math.Abs(float64(b.Y-cy)) <= halfH {
			continue
		}
		// Compute exact ray-box exit point from a -> b (works whether a is at center or offset)
		var tMin, tMax float64 = 0.0, 1.0
		if math.Abs(dx) > 1e-6 {
			tx0 := (float64(cx) - halfW - float64(a.X)) / dx
			tx1 := (float64(cx) + halfW - float64(a.X)) / dx
			if tx0 > tx1 {
				tx0, tx1 = tx1, tx0
			}
			if tx0 > tMin {
				tMin = tx0
			}
			if tx1 < tMax {
				tMax = tx1
			}
		}
		if math.Abs(dy) > 1e-6 {
			ty0 := (float64(cy) - halfH - float64(a.Y)) / dy
			ty1 := (float64(cy) + halfH - float64(a.Y)) / dy
			if ty0 > ty1 {
				ty0, ty1 = ty1, ty0
			}
			if ty0 > tMin {
				tMin = ty0
			}
			if ty1 < tMax {
				tMax = ty1
			}
		}
		tExit := vec.Clamp(tMax, 0.0, 1.0)
		startPt := rl.NewVector2(a.X+float32(dx*tExit), a.Y+float32(dy*tExit))
		out := make([]rl.Vector2, 0, len(pts)-i)
		out = append(out, startPt)
		out = append(out, pts[i+1:]...)
		return out
	}
	return nil
}

// drawDashedPolyline2D renders a continuous-phase semi-translucent dashed 2D polyline with a subtle contrast backing.
func drawDashedPolyline2D(pts []rl.Vector2, thick, dashLen, gapLen float32, col rl.Color) {
	if len(pts) < 2 {
		return
	}
	period := float64(dashLen + gapLen)
	dash := float64(dashLen)
	shadow := rl.NewColor(8, 12, 16, uint8(float64(col.A)*0.30))

	distSoFar := 0.0
	for i := 0; i < len(pts)-1; i++ {
		a, b := pts[i], pts[i+1]
		dx := float64(b.X - a.X)
		dy := float64(b.Y - a.Y)
		segLen := math.Hypot(dx, dy)
		if segLen < 0.5 {
			continue
		}
		ux, uy := dx/segLen, dy/segLen

		pos := 0.0
		for pos < segLen {
			phase := math.Mod(distSoFar+pos, period)
			if phase < dash {
				run := math.Min(dash-phase, segLen-pos)
				if run >= 0.8 {
					p0 := rl.NewVector2(a.X+float32(ux*pos), a.Y+float32(uy*pos))
					p1 := rl.NewVector2(a.X+float32(ux*(pos+run)), a.Y+float32(uy*(pos+run)))
					rl.DrawLineEx(p0, p1, thick+1.0, shadow)
					rl.DrawLineEx(p0, p1, thick, col)
				}
				pos += run
			} else {
				pos += period - phase
			}
		}
		distSoFar += segLen
	}
}

func drawDiamondMarker2D(c rl.Vector2, r float32, col rl.Color) {
	top := rl.NewVector2(c.X, c.Y-r)
	right := rl.NewVector2(c.X+r, c.Y)
	bot := rl.NewVector2(c.X, c.Y+r)
	left := rl.NewVector2(c.X-r, c.Y)
	shadow := rl.NewColor(8, 12, 16, uint8(float64(col.A)*0.32))
	drawEdge := func(p0, p1 rl.Vector2) {
		rl.DrawLineEx(p0, p1, 2.0, shadow)
		rl.DrawLineEx(p0, p1, 1.2, col)
	}
	drawEdge(top, right)
	drawEdge(right, bot)
	drawEdge(bot, left)
	drawEdge(left, top)
}

func drawCornerBrackets2D(r ui.Rect, leg, thick float32, col rl.Color) {
	x0, y0 := r.X, r.Y
	x1, y1 := r.X+r.W, r.Y+r.H
	bg := rl.NewColor(8, 12, 16, 175)

	drawPair := func(a, b, c rl.Vector2) {
		rl.DrawLineEx(a, b, thick+1.6, bg)
		rl.DrawLineEx(b, c, thick+1.6, bg)
		rl.DrawLineEx(a, b, thick, col)
		rl.DrawLineEx(b, c, thick, col)
	}
	// Top-left
	drawPair(rl.NewVector2(x0, y0+leg), rl.NewVector2(x0, y0), rl.NewVector2(x0+leg, y0))
	// Top-right
	drawPair(rl.NewVector2(x1-leg, y0), rl.NewVector2(x1, y0), rl.NewVector2(x1, y0+leg))
	// Bottom-right
	drawPair(rl.NewVector2(x1, y1-leg), rl.NewVector2(x1, y1), rl.NewVector2(x1-leg, y1))
	// Bottom-left
	drawPair(rl.NewVector2(x0+leg, y1), rl.NewVector2(x0, y1), rl.NewVector2(x0, y1-leg))
}

// drawBoxSelect2D renders the translucent green screen-space selection box immediately on drag.
func (s *selectionState) drawBoxSelect2D() {
	if !s.boxDragging {
		return
	}
	x0 := float32(math.Min(float64(s.boxStart.X), float64(s.boxCur.X)))
	y0 := float32(math.Min(float64(s.boxStart.Y), float64(s.boxCur.Y)))
	w := float32(math.Abs(float64(s.boxCur.X - s.boxStart.X)))
	h := float32(math.Abs(float64(s.boxCur.Y - s.boxStart.Y)))
	if w < boxDragThresholdPx && h < boxDragThresholdPx {
		return
	}
	rl.DrawRectangle(int32(x0), int32(y0), int32(w), int32(h), rl.NewColor(80, 225, 128, 42))
	rl.DrawRectangleLines(int32(x0), int32(y0), int32(w), int32(h), rl.NewColor(102, 245, 148, 225))
}
