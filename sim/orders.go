package sim

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/path"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	// pathNodesPerTick caps total A*/HPA* node expansions per sim tick so burst repathing on
	// 1024x1024..2048x2048 maps stays comfortably inside the 5 ms tick budget.
	pathNodesPerTick = 2800

	// groupPathBaseID namespaces shared group path requests above normal unit IDs.
	groupPathBaseID uint32 = 1 << 30
)

type pendingGroupPath struct {
	class     data.SizeClass
	unitIDs   []uint32
	offsets   []vec.Vec2
	goal      vec.Vec2
	orderKind OrderKind
}

func (w *World) initNavigation() {
	activeStatic := w.collectStaticObstacleFootprints()
	w.nav = terrain.NewNavGrid(w.ter, activeStatic)
	hp := path.NewHPAStar(w.nav)
	hp.Prebuild()
	w.pathfinder = hp
	w.pendingGroups = make(map[uint32]*pendingGroupPath, 16)
	w.nextGroupReqID = groupPathBaseID + 1
	w.refreshDynamicNavCosts()
}

// NavGrid returns the live 2-unit navigation clearance grid (read-only for inspection/tests).
func (w *World) NavGrid() *terrain.NavGrid {
	return w.nav
}

func (w *World) collectStaticObstacleFootprints() []terrain.ObstacleFootprint {
	var out []terrain.ObstacleFootprint
	for _, id := range w.order {
		u := w.units[id]
		if !u.Static || (!u.Kind.IsObstacle() && u.Kind != EntityStructure) {
			continue
		}
		// Match original map polygon if this static outcrop came from ter.Meta.Obstacles
		out = append(out, terrain.ObstacleFootprint{
			Pos:     u.Pos,
			Radius:  u.Radius,
			Polygon: u.Polygon,
		})
	}
	return out
}

// onStaticObstacleChanged updates the clearance map and invalidates HPA* clusters locally
// whenever a static rock outcrop or static structure is destroyed or placed.
func (w *World) onStaticObstacleChanged(pos vec.Vec2, radius float64) {
	if w.nav == nil {
		return
	}
	w.tickNavUpdates++
	pad := radius + 4.0
	activeStatic := w.collectStaticObstacleFootprints()
	w.nav.UpdateStaticObstacles(pos.X-pad, pos.Y-pad, pos.X+pad, pos.Y+pad, activeStatic)
	if w.pathfinder != nil {
		w.pathfinder.InvalidateRect(pos.X-pad, pos.Y-pad, pos.X+pad, pos.Y+pad)
	}
}

func (w *World) refreshDynamicNavCosts() {
	if w.nav == nil {
		return
	}
	var wrecks []terrain.WreckFootprint
	var idleUnits []terrain.WreckFootprint
	for _, id := range w.order {
		u := w.units[id]
		if u.Static || u.Kind.IsScrap() || u.Radius < 0.9 {
			continue
		}
		if u.Kind.IsAlive() {
			if u.Kind.IsVehicle() && (u.order.Kind == OrderNone || u.order.Kind == OrderHoldPosition) {
				idleUnits = append(idleUnits, terrain.WreckFootprint{
					Pos:    u.Pos,
					Radius: u.Radius,
					Mass:   u.Mass,
				})
			}
			continue
		}
		wrecks = append(wrecks, terrain.WreckFootprint{
			Pos:    u.Pos,
			Radius: u.Radius,
			Mass:   u.Mass,
		})
	}
	w.nav.SetWreckFootprints(wrecks)
	w.nav.SetIdleUnitFootprints(idleUnits)
}

// issueOrderCommand handles CmdMove, CmdAttackMove, CmdAttack, CmdStop, and CmdHoldPosition.
func (w *World) issueOrderCommand(cmd Command) {
	targets := w.resolveCommandVehicles(cmd)
	if len(targets) == 0 {
		return
	}

	switch cmd.Kind {
	case CmdStop:
		for _, u := range targets {
			w.clearUnitOrder(u)
		}
		return

	case CmdHoldPosition:
		for _, u := range targets {
			w.clearUnitOrder(u)
			u.order = Order{Kind: OrderHoldPosition, Target: u.Pos}
		}
		return

	case CmdAttack:
		ord := Order{
			Kind:         OrderAttackUnit,
			Target:       cmd.Target,
			TargetUnitID: cmd.TargetUnitID,
		}
		if tu, ok := w.units[cmd.TargetUnitID]; ok && tu.Kind.IsAlive() {
			ord.Target = tu.Pos
		}
		for _, u := range targets {
			if cmd.Queue && u.order.Kind != OrderNone {
				u.orderQueue = append(u.orderQueue, ord)
				continue
			}
			u.orderQueue = u.orderQueue[:0]
			w.startUnitOrder(u, ord, ord.Target, false)
		}
		return

	case CmdAttackGround:
		ord := Order{
			Kind:   OrderAttackGround,
			Target: cmd.Target,
		}
		for _, u := range targets {
			if cmd.Queue && u.order.Kind != OrderNone {
				u.orderQueue = append(u.orderQueue, ord)
				continue
			}
			u.orderQueue = u.orderQueue[:0]
			w.startUnitOrder(u, ord, ord.Target, false)
		}
		return

	case CmdMove, CmdAttackMove:
		ordKind := OrderMove
		if cmd.Kind == CmdAttackMove {
			ordKind = OrderAttackMove
		}
		w.issueGroupMoveOrder(targets, ordKind, cmd.Target, cmd.Queue)
	}
}

func (w *World) resolveCommandVehicles(cmd Command) []*Unit {
	var targets []*Unit
	if len(cmd.UnitIDs) > 0 {
		seen := make(map[uint32]bool, len(cmd.UnitIDs))
		for _, uid := range cmd.UnitIDs {
			if seen[uid] {
				continue
			}
			seen[uid] = true
			if u, ok := w.units[uid]; ok && u.Kind.IsVehicle() {
				if cmd.Player < 0 || u.Team == cmd.Player {
					targets = append(targets, u)
				}
			}
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
		return targets
	}
	for _, id := range w.order {
		if u := w.units[id]; u.Kind.IsVehicle() && (cmd.Player < 0 || u.Team == cmd.Player) {
			targets = append(targets, u)
		}
	}
	return targets
}

// issueGroupMoveOrder assigns class-ordered formation slots (L/XL front, M middle, S rear)
// and shares one HPA* path per size class when the group is cohesive.
func (w *World) issueGroupMoveOrder(targets []*Unit, ordKind OrderKind, dest vec.Vec2, queue bool) {
	// Deterministic formation ordering across all targeted units (both immediate and queued)
	sort.Slice(targets, func(i, j int) bool {
		ci := terrain.ClassIndex(w.unitClass(targets[i]))
		cj := terrain.ClassIndex(w.unitClass(targets[j]))
		if ci != cj {
			return ci > cj // XL > L > M > S (heaviest tanks lead the front rank)
		}
		return targets[i].ID < targets[j].ID
	})

	// Compute group centroid & travel orientation for formation offsets
	var centroid vec.Vec2
	maxR := 1.5
	for _, u := range targets {
		anchor := u.Pos
		if queue && u.order.Kind != OrderNone {
			if len(u.orderQueue) > 0 {
				anchor = u.orderQueue[len(u.orderQueue)-1].Target
			} else {
				anchor = u.order.Target
			}
		}
		centroid = centroid.Add(anchor)
		if u.Radius > maxR {
			maxR = u.Radius
		}
	}
	centroid = centroid.Scale(1.0 / float64(len(targets)))

	travel := dest.Sub(centroid)
	var fwd vec.Vec2
	if travel.LenSq() > 1e-4 {
		fwd = travel.Norm()
	} else {
		fwd = vec.V2(1, 0)
	}
	right := fwd.Perp()

	cols := int(math.Ceil(math.Sqrt(float64(len(targets)))))
	if cols < 1 {
		cols = 1
	}
	spacing := math.Max(4.8, maxR*2.35)

	allOffsets := make([]vec.Vec2, len(targets))
	if len(targets) > 1 {
		rows := (len(targets) + cols - 1) / cols
		for i := range targets {
			r := i / cols
			c := i % cols
			// Row 0 sits at the front (+fwd), higher rows behind (-fwd)
			along := (float64(rows-1)*0.5 - float64(r)) * spacing
			across := (float64(c) - float64(cols-1)*0.5) * spacing
			allOffsets[i] = fwd.Scale(along).Add(right.Scale(across))
		}
	}

	// Separate immediate orders from Shift-queued orders (preserving snapped formation slots for queued legs too)
	var immediate []*Unit
	var offsets []vec.Vec2
	for i, u := range targets {
		if queue && u.order.Kind != OrderNone {
			ci := terrain.ClassIndex(w.unitClass(u))
			slot := dest
			if len(targets) > 1 {
				slot = w.snapFormationSlot(ci, u.Pos, dest.Add(allOffsets[i]))
			}
			u.orderQueue = append(u.orderQueue, Order{Kind: ordKind, Target: slot})
		} else {
			u.orderQueue = u.orderQueue[:0]
			immediate = append(immediate, u)
			offsets = append(offsets, allOffsets[i])
		}
	}
	if len(immediate) == 0 {
		return
	}

	// Single unit: direct path request without group overhead
	if len(immediate) == 1 {
		u := immediate[0]
		w.startUnitOrder(u, Order{Kind: ordKind, Target: dest}, dest, false)
		return
	}

	// Partition by size class so mixed groups share a path per class and split cleanly around narrow gaps/fords
	var byClass [4][]int
	for i, u := range immediate {
		ci := terrain.ClassIndex(w.unitClass(u))
		byClass[ci] = append(byClass[ci], i)
	}

	for ci := 0; ci < 4; ci++ {
		idxs := byClass[ci]
		if len(idxs) == 0 {
			continue
		}
		if len(idxs) == 1 {
			idx := idxs[0]
			u := immediate[idx]
			slot := w.snapFormationSlot(ci, u.Pos, dest.Add(offsets[idx]))
			w.startUnitOrder(u, Order{Kind: ordKind, Target: slot}, slot, true)
			continue
		}

		// Check if class sub-group is cohesive enough to share one path
		var subCentroid vec.Vec2
		for _, idx := range idxs {
			subCentroid = subCentroid.Add(immediate[idx].Pos)
		}
		subCentroid = subCentroid.Scale(1.0 / float64(len(idxs)))

		maxSpread := 0.0
		for _, idx := range idxs {
			if d := immediate[idx].Pos.Dist(subCentroid); d > maxSpread {
				maxSpread = d
			}
		}

		if maxSpread > 32.0 {
			// Widely scattered units path individually to their formation slots
			for _, idx := range idxs {
				u := immediate[idx]
				slot := w.snapFormationSlot(ci, u.Pos, dest.Add(offsets[idx]))
				w.startUnitOrder(u, Order{Kind: ordKind, Target: slot}, slot, true)
			}
			continue
		}

		// Enqueue ONE shared group HPA* path for this class cohort
		reqID := w.nextGroupReqID
		w.nextGroupReqID++
		if w.nextGroupReqID < groupPathBaseID {
			w.nextGroupReqID = groupPathBaseID + 1
		}

		cls := data.AllSizeClasses[ci]
		gp := &pendingGroupPath{
			class:     cls,
			unitIDs:   make([]uint32, len(idxs)),
			offsets:   make([]vec.Vec2, len(idxs)),
			goal:      dest,
			orderKind: ordKind,
		}
		for k, idx := range idxs {
			u := immediate[idx]
			slot := w.snapFormationSlot(ci, u.Pos, dest.Add(offsets[idx]))
			gp.unitIDs[k] = u.ID
			gp.offsets[k] = offsets[idx]

			u.order = Order{Kind: ordKind, Target: slot}
			u.waypoints = u.waypoints[:0]
			u.segStart = u.Pos
			u.pathPending = true
			u.repathForced = true
			u.inFormation = true
			u.stuckTicks = 0
			u.waitTicks = 0
			u.repathCooldown = 0
			u.progressPos = u.Pos
			u.lastPathTick = w.tick
			w.pathfinder.Cancel(u.ID)
		}
		w.pendingGroups[reqID] = gp
		w.pathfinder.Enqueue(path.Request{
			ID:    reqID,
			Class: cls,
			Start: subCentroid,
			Goal:  dest,
		})
	}
}

func (w *World) startUnitOrder(u *Unit, ord Order, dest vec.Vec2, inFormation bool) {
	u.order = ord
	u.waypoints = u.waypoints[:0]
	u.segStart = u.Pos
	u.pathPending = true
	u.repathForced = true
	u.inFormation = inFormation
	u.stuckTicks = 0
	u.consecutiveStucks = 0
	u.waitTicks = 0
	u.repathCooldown = 0
	u.progressPos = u.Pos
	u.lastPathTick = w.tick
	w.pathfinder.Enqueue(path.Request{
		ID:    u.ID,
		Class: w.unitClass(u),
		Start: u.Pos,
		Goal:  dest,
	})
}

// repathUnit requests an updated path while preserving u.waypoints until the new route arrives
// (preventing 1-frame straight-line visual flashes and letting bounded hysteresis suppress jitter).
func (w *World) repathUnit(u *Unit, dest vec.Vec2, forced bool) {
	w.tickRepaths++
	u.pathPending = true
	u.repathForced = forced
	u.lastPathTick = w.tick
	w.pathfinder.Enqueue(path.Request{
		ID:    u.ID,
		Class: w.unitClass(u),
		Start: u.Pos,
		Goal:  dest,
	})
}

func (w *World) clearUnitOrder(u *Unit) {
	u.order = Order{}
	u.orderQueue = u.orderQueue[:0]
	u.waypoints = u.waypoints[:0]
	u.pathPending = false
	u.repathForced = false
	u.inFormation = false
	u.stuckTicks = 0
	u.consecutiveStucks = 0
	u.waitTicks = 0
	if w.pathfinder != nil {
		w.pathfinder.Cancel(u.ID)
	}
	w.phys.ClearDrive(u.BodyID)
}

func (w *World) unitClass(u *Unit) data.SizeClass {
	if uDef, ok := w.gd.Units.Units[u.TypeKey]; ok && uDef.Class != "" {
		return uDef.Class
	}
	return data.SizeS
}

func (w *World) snapFormationSlot(ci int, start, desired vec.Vec2) vec.Vec2 {
	if w.nav == nil {
		return desired
	}
	sx, sy, okS := w.nav.NearestPassable(ci, start, 16)
	if !okS {
		return desired
	}
	comp := w.nav.ComponentAt(ci, sx, sy)
	gx, gy, okG := w.nav.NearestInComponent(ci, desired, comp, 24)
	if !okG {
		return desired
	}
	return w.nav.CellCenter(gx, gy)
}

// stepPathfindingAndSteering drains the per-tick HPA* budget and steers all ordered vehicles
// through physical traction forces, handling waiting, stuck recovery, and repathing.
func (w *World) stepPathfindingAndSteering() {
	if w.pathfinder == nil {
		return
	}

	// Periodically refresh dynamic wreck/boulder & parked-unit detour costs (every ~0.33 s)
	if w.tick%10 == 0 {
		w.refreshDynamicNavCosts()
	}

	// 1. Drain deterministic FIFO path budget for this tick
	results := w.pathfinder.StepBudget(pathNodesPerTick)
	for _, res := range results {
		if res.Fallback {
			w.tickHPAFallbacks++
			w.emitEvent(SeverityWarn, "hpa_fallback", -1, res.ID, vec.Vec2{},
				fmt.Sprintf("HPA* fell back to full-grid A* (req=%d expanded=%d reachable=%v)", res.ID, res.Expanded, res.Reachable))
		}
		if res.ID >= groupPathBaseID {
			gp, ok := w.pendingGroups[res.ID]
			if !ok {
				continue
			}
			delete(w.pendingGroups, res.ID)
			ci := terrain.ClassIndex(gp.class)
			for i, uid := range gp.unitIDs {
				u, exists := w.units[uid]
				if !exists || !u.Kind.IsVehicle() || !u.pathPending {
					continue
				}
				u.pathPending = false
				if !res.Reachable || len(res.Waypoints) == 0 {
					w.emitEvent(SeverityWarn, "path_unreachable", u.Team, u.ID, u.Pos,
						fmt.Sprintf("%s group path unreachable to (%.1f,%.1f)", u.TypeKey, u.order.Target.X, u.order.Target.Y))
					w.advanceOrClearOrder(u)
					continue
				}
				// Offset intermediate waypoints slightly where passable, and finish at the snapped formation slot
				wps := make([]vec.Vec2, 0, len(res.Waypoints))
				off := gp.offsets[i]
				for k, wp := range res.Waypoints {
					if k == len(res.Waypoints)-1 {
						wps = append(wps, u.order.Target)
					} else {
						shifted := wp.Add(off.Scale(0.85))
						cx, cy := w.nav.WorldToCell(shifted)
						if w.nav.Passable(ci, cx, cy) {
							wps = append(wps, shifted)
						} else {
							shiftedHalf := wp.Add(off.Scale(0.45))
							hcx, hcy := w.nav.WorldToCell(shiftedHalf)
							if w.nav.Passable(ci, hcx, hcy) {
								wps = append(wps, shiftedHalf)
							} else {
								wps = append(wps, wp)
							}
						}
					}
				}
				// Drop leading waypoints that are already behind the unit relative to waypoint 1
				wps = trimPassedLeadingWaypoints(u.Pos, wps)
				u.waypoints = wps
				u.segStart = u.Pos
				u.repathForced = false
			}
			continue
		}

		u, exists := w.units[res.ID]
		if !exists || !u.Kind.IsVehicle() {
			continue
		}
		u.pathPending = false
		forced := u.repathForced
		u.repathForced = false
		if !res.Reachable || len(res.Waypoints) == 0 {
			if len(u.waypoints) == 0 {
				w.emitEvent(SeverityWarn, "path_unreachable", u.Team, u.ID, u.Pos,
					fmt.Sprintf("%s path unreachable to (%.1f,%.1f)", u.TypeKey, u.order.Target.X, u.order.Target.Y))
				w.advanceOrClearOrder(u)
			}
			continue
		}
		newWPs := trimPassedLeadingWaypoints(u.Pos, res.Waypoints)
		if !forced && len(u.waypoints) > 0 && len(newWPs) > 0 {
			ci := terrain.ClassIndex(w.unitClass(u))
			if w.hasPassableSegment(ci, u.Pos, u.waypoints[0]) {
				oldLen := polylineLength(u.Pos, u.waypoints)
				newLen := polylineLength(u.Pos, newWPs)
				// Bounded absolute savings margin: stops short-path left/right oscillation
				// while still accepting real shortcuts on large cross-map paths.
				minSaving := vec.Clamp(oldLen*0.12, 8.0, 24.0)
				if newLen+minSaving >= oldLen {
					continue
				}
			}
		}
		u.waypoints = newWPs
		u.segStart = u.Pos
		u.lastPathTick = w.tick
	}

	// 2. Steer every ordered vehicle along its waypoints through phys.SetDrive
	for _, id := range w.order {
		u := w.units[id]
		if !u.Kind.IsVehicle() {
			continue
		}
		w.steerUnit(u)
	}
}

func (w *World) steerUnit(u *Unit) {
	if u.repathCooldown > 0 {
		u.repathCooldown--
	}

	switch u.order.Kind {
	case OrderNone:
		// Artillery (weapons with MinRange > 0) automatically backs away when an enemy closes inside minimum range
		if wDef, _, armed := w.unitWeaponDef(u); armed && wDef.MinRange > 0 {
			w.retreatFromCloseEnemy(u, wDef.MinRange)
		}
		return

	case OrderHoldPosition:
		w.phys.ClearDrive(u.BodyID)
		return

	case OrderAttackUnit:
		tu, ok := w.units[u.order.TargetUnitID]
		if !ok || !tu.Kind.IsAlive() || tu.HP <= 0 {
			w.advanceOrClearOrder(u)
			return
		}
		u.order.Target = tu.Pos
		wDef, _, _ := w.unitWeaponDef(u)
		distToTarget := u.Pos.Dist(tu.Pos)
		if wDef.MinRange > 0 && distToTarget < wDef.MinRange {
			// Target is inside artillery minimum range: back away to restore firing distance
			w.retreatFromPoint(u, tu.Pos)
			return
		}
		// Hold and fire when inside effective weapon range (including high-ground bonus) with a clear ballistic LOF
		standoff := u.Radius + tu.Radius + 4.5
		if effR := w.effectiveWeaponRange(u, tu); effR > standoff {
			standoff = effR * 0.90
		}
		if distToTarget <= standoff && w.hasClearLineOfFireToUnit(u, tu) {
			u.waypoints = u.waypoints[:0]
			w.phys.ClearDrive(u.BodyID)
			return
		}
		// Repath if moving target drifted away from our last waypoint (or we need to reposition around cover)
		if !u.pathPending && u.repathCooldown == 0 {
			needRepath := len(u.waypoints) == 0
			if !needRepath && u.waypoints[len(u.waypoints)-1].Dist(tu.Pos) > 8.0 {
				needRepath = true
			}
			if needRepath {
				u.repathCooldown = 45
				w.repathUnit(u, tu.Pos, true)
			}
		}

	case OrderAttackGround:
		// Move into effective weapon range of the ground point, then hold steady and bombard it
		// (ignoring line-of-fire occlusion for intentional force-fire / suppression / demolition).
		if wDef, _, armed := w.unitWeaponDef(u); armed {
			tz := w.ter.HeightAt(u.order.Target.X, u.order.Target.Y)
			effR := w.effectiveGroundWeaponRange(u, tz)
			standoff := math.Max(u.Radius+4.0, effR*0.92)
			dist := u.Pos.Dist(u.order.Target)
			if dist <= standoff && dist >= wDef.MinRange {
				u.waypoints = u.waypoints[:0]
				w.phys.ClearDrive(u.BodyID)
				return
			}
		} else {
			w.advanceOrClearOrder(u)
			return
		}
		if !u.pathPending && u.repathCooldown == 0 && len(u.waypoints) == 0 {
			u.repathCooldown = 45
			w.repathUnit(u, u.order.Target, true)
		}

	case OrderAttackMove:
		// Artillery backs off if an enemy closes inside minimum range
		if wDef, _, armed := w.unitWeaponDef(u); armed && wDef.MinRange > 0 {
			if w.retreatFromCloseEnemy(u, wDef.MinRange) {
				return
			}
		}
		// Pause march briefly to engage enemies that enter effective weapon range with clear LOF,
		// then resume moving toward the destination automatically once threats are cleared.
		if u.targetID != 0 {
			if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
				effR := w.effectiveWeaponRange(u, tu)
				wDef, _, _ := w.unitWeaponDef(u)
				dist := u.Pos.Dist(tu.Pos)
				if effR > 0 && dist <= effR*0.85 && dist >= wDef.MinRange && w.hasClearLineOfFireToUnit(u, tu) {
					w.phys.ClearDrive(u.BodyID)
					return
				}
			}
		}
	}

	if u.waitTicks > 0 {
		u.waitTicks--
		w.phys.ClearDrive(u.BodyID)
		return
	}

	if u.pathPending && len(u.waypoints) == 0 {
		// While waiting 0-1 ticks for initial HPA*, hold steady unless final destination is directly visible nearby
		if u.Pos.Dist(u.order.Target) < 12.0 && w.nav.HasLineOfSight(terrain.ClassIndex(w.unitClass(u)), u.Pos, u.order.Target) {
			uDef := w.gd.Units.Units[u.TypeKey]
			w.phys.SetDrive(u.BodyID, uDef.Speed*0.6, u.order.Target.Sub(u.Pos).Angle())
		}
		return
	}

	if len(u.waypoints) == 0 {
		w.advanceOrClearOrder(u)
		return
	}

	// Advance through intermediate waypoints smoothly with lookahead cornering
	ci := terrain.ClassIndex(w.unitClass(u))
	for len(u.waypoints) > 1 {
		wp := u.waypoints[0]
		reachR := math.Max(3.0, u.Radius*1.65)
		if u.Pos.Dist(wp) <= reachR {
			u.waypoints = u.waypoints[1:]
			u.segStart = u.Pos
			continue
		}
		// Shortcut to next waypoint if it is already closer or cleanly visible
		nextWP := u.waypoints[1]
		if u.Pos.Dist(nextWP) < wp.Dist(nextWP) && w.nav.HasLineOfSight(ci, u.Pos, nextWP) {
			u.waypoints = u.waypoints[1:]
			u.segStart = u.Pos
			continue
		}
		break
	}

	wp := u.waypoints[0]
	toWP := wp.Sub(u.Pos)
	dist := toWP.Len()
	isFinal := len(u.waypoints) == 1
	hasQueuedNext := len(u.orderQueue) > 0

	stopR := math.Max(1.8, u.Radius*1.10)
	if u.inFormation {
		stopR = math.Max(2.4, u.Radius*1.35)
	}
	if hasQueuedNext {
		// Smooth pass-through radius for interim queued waypoints so squads flow cleanly without halting
		stopR = math.Max(stopR, math.Max(3.4, u.Radius*1.65))
	}
	if isFinal && dist <= stopR {
		w.advanceOrClearOrder(u)
		return
	}

	// Stuck & off-path detection -> wait briefly, then repath deterministically
	if u.Airborne {
		u.stuckTicks = 0
		u.progressPos = u.Pos
	} else {
		if u.Pos.Dist(u.progressPos) >= 1.0 {
			u.progressPos = u.Pos
			u.stuckTicks = 0
			u.consecutiveStucks = 0
		} else {
			u.stuckTicks++
			// Crowded arrival tolerance: if already near the destination slot and blocked, settle/advance cleanly
			crowdMult := 2.4
			if hasQueuedNext {
				crowdMult = 4.2
			}
			if isFinal && dist <= stopR*crowdMult && u.stuckTicks >= 36 {
				w.advanceOrClearOrder(u)
				return
			}
			if u.stuckTicks >= 36 && u.repathCooldown == 0 && !u.pathPending {
				u.stuckTicks = 0
				u.consecutiveStucks++
				if u.consecutiveStucks == 4 || (u.consecutiveStucks > 4 && u.consecutiveStucks%4 == 0) {
					w.emitEvent(SeverityWarn, "unit_stuck", u.Team, u.ID, u.Pos,
						fmt.Sprintf("%s stuck %d cycles near (%.1f,%.1f) goal=(%.1f,%.1f) slope=%.2f",
							u.TypeKey, u.consecutiveStucks, u.Pos.X, u.Pos.Y, u.order.Target.X, u.order.Target.Y, w.ter.SlopeAt(u.Pos.X, u.Pos.Y)))
				}
				// If wedged on a steep slope / rim OR blocked head-on against a boulder/rock edge,
				// step first to the highest-clearance nearby passable cell (avoiding overwriting it immediately).
				if w.ter.SlopeAt(u.Pos.X, u.Pos.Y) > 0.25 || w.hasCloseStaticOrBoulder(u) {
					if clearPt, ok := w.highestClearanceNeighbor(ci, u.Pos, u.Z, 4); ok && clearPt.Dist(u.Pos) > 1.5 {
						u.repathCooldown = 45
						u.waypoints = append([]vec.Vec2{clearPt}, u.waypoints...)
						u.segStart = u.Pos
						return
					}
				}
				u.repathCooldown = 75
				u.waitTicks = 3 + int(u.ID%4) // brief deterministic stagger to let colliding allies pass
				w.repathUnit(u, u.order.Target, true)
				return
			}
		}

		// Repath in flight only if genuinely shoved off-corridor (>6.5u perpendicular drift)
		// or if hard terrain passability along the active segment is broken (not on transient traffic wobbles).
		if u.repathCooldown == 0 && !u.pathPending && w.tick-u.lastPathTick > 45 && dist > 16.0 {
			hardBlocked := !w.hasPassableSegment(ci, u.Pos, wp)
			offCorridor := pointToSegmentDist(u.Pos, u.segStart, wp) > 6.5
			if hardBlocked || offCorridor {
				u.repathCooldown = 75
				w.repathUnit(u, u.order.Target, hardBlocked)
			}
		}
	}

	// Emergency self-rescue if a vehicle was shoved past its safe wading margin into an impassable
	// water cell: reverse out if shore is behind us, otherwise drive crisply out toward dry land.
	uDef := w.gd.Units.Units[u.TypeKey]
	curCX, curCY := w.nav.WorldToCell(u.Pos)
	curPass := w.nav.Passable(ci, curCX, curCY)
	if uDef.WadeDepth > 0 && w.ter.WaterLevel-u.Z > uDef.WadeDepth*0.80 && !curPass {
		if nx, ny, ok := w.nav.NearestPassable(ci, u.Pos, 12); ok {
			dry := w.nav.CellCenter(nx, ny)
			escAng := dry.Sub(u.Pos).Angle()
			angErr := math.Abs(wrapAngleSim(escAng - u.Angle))
			if angErr > 1.80 {
				w.phys.SetDrive(u.BodyID, -uDef.Speed*0.85, u.Angle)
			} else if angErr > 1.15 {
				w.phys.SetDrive(u.BodyID, uDef.Speed*0.55, escAng)
			} else {
				w.phys.SetDrive(u.BodyID, uDef.Speed, escAng)
			}
			return
		}
	}
	if !curPass {
		if safePt, ok := w.nearestSameLevelPassable(ci, u.Pos, u.Z, 10); ok {
			escAng := safePt.Sub(u.Pos).Angle()
			escSpd := uDef.Speed
			if math.Abs(wrapAngleSim(escAng-u.Angle)) > 1.05 {
				escSpd = 0.10
			}
			w.phys.SetDrive(u.BodyID, escSpd, escAng)
			return
		}
	}

	// Drive speed: smooth deceleration approaching final stop (not interim queued legs),
	// preserving full uphill climbing thrust on ramps/slopes.
	spd := uDef.Speed
	if isFinal && !hasQueuedNext && dist < stopR*2.6 {
		spd *= vec.Clamp(dist/(stopR*2.6), 0.35, 1.0)
	}

	wantDir := toWP.Norm()
	finalApproaching := isFinal && !hasQueuedNext && dist < stopR*2.2
	wantDir, trafficSpdScale := w.applyTrafficPassing(u, ci, wantDir, dist, uDef.Speed, finalApproaching)
	spd *= trafficSpdScale
	desiredHeading := w.guardCliffHeading(u, ci, wantDir.Angle())

	slope := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)
	angDiff := math.Abs(wrapAngleSim(desiredHeading - u.Angle))
	if slope > 0.12 {
		// On inclines/ramps keep strong uphill drive thrust so gravity never pulls turning tanks backward
		if angDiff > 1.25 {
			spd *= 0.80
		} else if angDiff > 0.65 {
			spd *= 0.90
		}
	} else {
		if angDiff > 1.1 {
			// Pivot briskly on flat tight turns instead of swinging wide into cliffs/rocks
			spd *= 0.38
		} else if angDiff > 0.55 {
			spd *= 0.72
		}
	}
	w.phys.SetDrive(u.BodyID, spd, desiredHeading)
}

// applyTrafficPassing adds deterministic local right-hand passing for oncoming traffic,
// overtaking around slower/heavier vehicles, sidestep deflection around stationary allies,
// and clearance-aware personal-space separation + convoy spacing for nearby moving vehicles.
func (w *World) applyTrafficPassing(u *Unit, ci int, wantDir vec.Vec2, wpDist, maxSpeed float64, finalApproaching bool) (vec.Vec2, float64) {
	if wpDist < 2.2 {
		return wantDir, 1.0
	}
	rightDir := wantDir.Perp() // Starboard (+right in East=+X, South=+Y world)
	var deflect float64
	spdScale := 1.0

	uDef := w.gd.Units.Units[u.TypeKey]
	maxSafeSlope := w.gd.Physics.MaxSlope * 0.85
	maxSafeDepth := uDef.WadeDepth * 0.85

	// Scale personal-space separation by local nav clearance so vehicles keep a tidy gap in open
	// terrain while still squeezing smoothly through narrow bridges, ramps, and maze canyons.
	spaceFactor := 1.0
	if w.nav != nil {
		ucx, ucy := w.nav.WorldToCell(u.Pos)
		clr := float64(w.nav.Clearance[ci][ucy*w.nav.Cols+ucx])
		spaceFactor = vec.Clamp((clr-2.2)/3.2, 0.0, 1.0)
	}
	if finalApproaching {
		spaceFactor *= 0.35
	}

	flankSafe := func(side, dist float64) bool {
		probe := u.Pos.Add(rightDir.Scale(side * dist))
		pcx, pcy := w.nav.WorldToCell(probe)
		if !w.nav.Passable(ci, pcx, pcy) {
			return false
		}
		if w.ter.SlopeAt(probe.X, probe.Y) > maxSafeSlope {
			return false
		}
		if maxSafeDepth > 0 && w.ter.WaterLevel-w.ter.HeightAt(probe.X, probe.Y) > maxSafeDepth {
			return false
		}
		return true
	}

	// chooseFlank picks the clearer, ally-free passable flank around blockerID (+1 starboard,
	// -1 port), returning 0 when neither side has room (so units don't steer into rock walls).
	chooseFlank := func(lat float64, blockerID uint32) float64 {
		preferred := 1.0
		if lat > 0.15 {
			preferred = -1.0 // blocker is to our right -> prefer passing on the left
		}
		probeDist := u.Radius + 2.4
		scoreSide := func(side float64) (float64, bool) {
			if !flankSafe(side, probeDist) {
				return -1e9, false
			}
			probe := u.Pos.Add(rightDir.Scale(side * probeDist))
			pcx, pcy := w.nav.WorldToCell(probe)
			clr := math.Min(12.0, float64(w.nav.Clearance[ci][pcy*w.nav.Cols+pcx]))
			score := clr
			if side == preferred {
				score += 1.6
			}
			// Penalize flanks already occupied by another vehicle so allies don't pinch each other
			for _, other := range w.trafficUnits {
				if other.ID == u.ID || other.ID == blockerID || !other.Kind.IsVehicle() {
					continue
				}
				minGap := u.Radius + other.Radius + 1.3
				if probe.DistSq(other.Pos) < minGap*minGap {
					score -= 9.0
					break
				}
			}
			return score, true
		}

		sPref, okPref := scoreSide(preferred)
		sAlt, okAlt := scoreSide(-preferred)
		if !okPref && !okAlt {
			return 0
		}
		if okPref && (!okAlt || sPref >= sAlt) {
			return preferred
		}
		return -preferred
	}

	for _, o := range w.trafficUnits {
		if o.ID == u.ID {
			continue
		}
		combR := u.Radius + o.Radius
		lookDist := math.Max(8.5, combR*3.4)
		dx := o.Pos.X - u.Pos.X
		if dx > lookDist || dx < -lookDist {
			continue
		}
		dy := o.Pos.Y - u.Pos.Y
		if dy > lookDist || dy < -lookDist {
			continue
		}
		isBoulder := o.PartKind == PartBoulder && !o.Static
		rel := vec.V2(dx, dy)
		dSq := dx*dx + dy*dy
		if dSq < 1e-4 || dSq > lookDist*lookDist {
			continue
		}
		ahead := rel.Dot(wantDir)
		if ahead <= -combR*0.85 || ahead > lookDist {
			continue
		}
		lat := rel.Dot(rightDir)
		corridorW := combR * 1.45
		sepDist := combR + 1.35 // ~1.35u personal-space hull gap when room is available
		if math.Abs(lat) > math.Max(corridorW, sepDist) {
			continue
		}

		d := math.Sqrt(dSq)
		prox := vec.Clamp(1.0-d/lookDist, 0, 1)

		// 0. Loose pushable boulder directly ahead: S/M tanks curve around clear ally-free flank;
		//    if both flanks are pinched in a narrow rock gap (side == 0), M tanks push straight through.
		if isBoulder {
			if ci <= 1 && ahead > 0 && d < combR*2.8 && math.Abs(lat) <= corridorW {
				side := chooseFlank(lat, o.ID)
				if side != 0 {
					strength := (0.60 + 0.85*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
					deflect += side * strength
				}
			}
			continue
		}

		// 1. Oncoming vehicle: mutual right-hand pass when head-on or left-offset,
		//    or port-side pass if already clearly offset to our right (prevents locking horns!)
		oncoming := o.Vel.Dot(wantDir) < -0.6
		if !oncoming && o.order.Kind != OrderNone && len(o.waypoints) > 0 {
			oDir := o.waypoints[0].Sub(o.Pos)
			if oDir.LenSq() > 0.25 && oDir.Norm().Dot(wantDir) < -0.35 {
				oncoming = true
			}
		}
		if oncoming {
			if ahead <= -0.3 || math.Abs(lat) > corridorW {
				continue
			}
			side := 1.0
			if lat > 0.25 {
				side = -1.0 // already offset to our right -> widen left away from its hull (only bias right when head-on/left)
			}
			// Never deflect oncoming traffic off a cliff or into deep water: verify chosen flank is passable
			probe := u.Pos.Add(rightDir.Scale(side * (u.Radius + 2.6)))
			pcx, pcy := w.nav.WorldToCell(probe)
			if !w.nav.Passable(ci, pcx, pcy) {
				altProbe := u.Pos.Add(rightDir.Scale(-side * (u.Radius + 2.6)))
				acx, acy := w.nav.WorldToCell(altProbe)
				if w.nav.Passable(ci, acx, acy) {
					side = -side
				} else {
					side = 0
				}
			}
			strength := (0.65 + 0.85*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
			deflect += side * strength
			continue
		}

		// 2. Stationary/parked/holding vehicle directly ahead: sidestep toward clearer passable flank
		stationary := o.order.Kind == OrderNone || o.order.Kind == OrderHoldPosition || o.Vel.LenSq() < 0.64
		if stationary && ahead > 0 && d < combR*3.0 && math.Abs(lat) <= corridorW {
			side := chooseFlank(lat, o.ID)
			if side != 0 {
				strength := (0.55 + 0.75*prox) * (1.0 - math.Abs(lat)/(corridorW*1.1))
				deflect += side * strength
			}
			continue
		}

		// 3. Slower or heavier moving vehicle blocking/crossing directly ahead: overtake smoothly
		oFwd := o.Vel.Dot(wantDir)
		if ahead > 0 && d < combR*2.6 && math.Abs(lat) <= corridorW && (oFwd < maxSpeed*0.72 || o.Mass > u.Mass*1.5) {
			side := chooseFlank(lat, o.ID)
			if side != 0 {
				strength := (0.55 + 0.95*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
				deflect += side * strength
			} else if spaceFactor < 0.45 && ahead > 0.25 && oFwd >= 0 {
				// Tight rock bottleneck with no safe passing lane: yield smoothly behind the lead tank
				if spdScale > 0.30 {
					spdScale = 0.30
				}
			}
			continue
		}

		// 4. Personal-space separation & convoy following gap for nearby moving vehicles
		if !stationary && d < sepDist+0.45 {
			// Gentle lateral nudge away from side-by-side or converging neighbors when flank is open
			if spaceFactor > 0.05 && d < sepDist {
				pushSide := -1.0
				if lat < -0.10 {
					pushSide = 1.0
				} else if math.Abs(lat) <= 0.10 {
					// Deterministic tie-breaker when nearly dead-ahead/behind
					if u.ID < o.ID {
						pushSide = 1.0
					}
				}
				if flankSafe(pushSide, u.Radius+1.8) {
					overlap := vec.Clamp((sepDist-d)/1.35, 0, 1)
					deflect += pushSide * (0.28 + 0.44*overlap) * spaceFactor
				}
			}
			// Gentle convoy tailgating cushion when directly behind a same-direction ally
			if ahead > 0.2 && ahead < combR+1.35 && math.Abs(lat) < combR*0.85 && oFwd > 0.5 && maxSpeed > 0.1 {
				gapRatio := vec.Clamp((ahead-combR)/1.35, 0, 1)
				floorRatio := 0.50
				if spaceFactor < 0.45 {
					floorRatio = 0.25 // tight rock pass: yield cleanly so lead tank clears the gap first
				}
				targetRatio := vec.Clamp((oFwd/maxSpeed)*(0.72+0.28*gapRatio), floorRatio, 1.0)
				if targetRatio < spdScale {
					spdScale = targetRatio
				}
			}
		}
	}

	if math.Abs(deflect) < 0.02 {
		return wantDir, spdScale
	}
	deflect = vec.Clamp(deflect, -1.25, 1.25)
	return wantDir.Add(rightDir.Scale(deflect)).Norm(), spdScale
}

// guardCliffHeading prevents steering overshoot or passing deflection from aiming a vehicle
// straight across a cliff brink or into over-depth water.
func (w *World) guardCliffHeading(u *Unit, ci int, heading float64) float64 {
	if w.nav == nil {
		return heading
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	maxSafeSlope := w.gd.Physics.MaxSlope * 0.90
	maxSafeDepth := uDef.WadeDepth * 0.85
	probeDist := u.Radius + 2.0
	isSafe := func(ang float64) bool {
		dir := vec.FromAngle(ang)
		p := u.Pos.Add(dir.Scale(probeDist))
		if w.ter.SlopeAt(p.X, p.Y) > maxSafeSlope {
			return false
		}
		if maxSafeDepth > 0 {
			if w.ter.WaterLevel-w.ter.HeightAt(p.X, p.Y) > maxSafeDepth {
				return false
			}
			// Extra early lookahead against deep impassable pools/rivers (does not trigger on shallow fords)
			pFar := u.Pos.Add(dir.Scale(probeDist + 1.8))
			if w.ter.WaterLevel-w.ter.HeightAt(pFar.X, pFar.Y) > uDef.WadeDepth*1.15 {
				return false
			}
		}
		cx, cy := w.nav.WorldToCell(p)
		return w.nav.Passable(ci, cx, cy)
	}
	if isSafe(heading) {
		return heading
	}
	offsets := [6]float64{0.42, -0.42, 0.85, -0.85, 1.30, -1.30}
	for _, off := range offsets {
		if isSafe(heading + off) {
			return heading + off
		}
	}
	return heading
}

func (w *World) retreatFromCloseEnemy(u *Unit, minRange float64) bool {
	if minRange <= 0 || u.Airborne || u.Sinking {
		return false
	}
	bestDistSq := minRange * minRange * 0.92 * 0.92
	var closest *Unit
	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if !o.Kind.IsAlive() || o.HP <= 0 || o.Indestructible || o.Team < 0 || o.Team == u.Team {
			continue
		}
		if dSq := u.Pos.DistSq(o.Pos); dSq < bestDistSq {
			bestDistSq = dSq
			closest = o
		}
	}
	if closest == nil {
		if u.order.Kind == OrderNone {
			w.phys.ClearDrive(u.BodyID)
		}
		return false
	}
	w.retreatFromPoint(u, closest.Pos)
	return true
}

func (w *World) retreatFromPoint(u *Unit, threat vec.Vec2) {
	uDef := w.gd.Units.Units[u.TypeKey]
	ci := terrain.ClassIndex(w.unitClass(u))
	away := u.Pos.Sub(threat)
	if away.LenSq() < 1e-4 {
		away = vec.FromAngle(u.Angle + math.Pi)
	} else {
		away = away.Norm()
	}
	desiredHeading := w.guardCliffHeading(u, ci, away.Angle())
	angErr := math.Abs(wrapAngleSim(desiredHeading - u.Angle))
	if angErr > 2.0 {
		// Threat is straight ahead: reverse briskly away instead of swinging nose-first into a slow 180° U-turn
		w.phys.SetDrive(u.BodyID, -uDef.Speed*0.85, u.Angle)
		return
	}
	spd := uDef.Speed
	if angErr > 1.0 {
		spd *= 0.45
	}
	w.phys.SetDrive(u.BodyID, spd, desiredHeading)
}

func (w *World) advanceOrClearOrder(u *Unit) {
	if len(u.orderQueue) > 0 {
		next := u.orderQueue[0]
		copy(u.orderQueue, u.orderQueue[1:])
		u.orderQueue = u.orderQueue[:len(u.orderQueue)-1]
		if next.Kind == OrderHoldPosition {
			u.order = next
			u.waypoints = u.waypoints[:0]
			u.pathPending = false
			w.phys.ClearDrive(u.BodyID)
			return
		}
		w.startUnitOrder(u, next, next.Target, false)
		return
	}
	w.clearUnitOrder(u)
}

// hasCloseStaticOrBoulder reports whether a static rock/building, wreck, or boulder is pressing
// right against u's hull (used by stuck recovery to step sideways around a wedged obstacle).
func (w *World) hasCloseStaticOrBoulder(u *Unit) bool {
	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if o.Kind.IsAlive() || o.Kind.IsScrap() {
			continue
		}
		if u.Pos.Dist(o.Pos) <= u.Radius+o.Radius+1.8 {
			return true
		}
	}
	return false
}

// highestClearanceNeighbor finds a nearby same-level passable cell with maximum clearance and
// gentle slope so a vehicle wedged on a steep pool rim or ramp cheek steps out cleanly.
func (w *World) highestClearanceNeighbor(ci int, pos vec.Vec2, curZ float64, radiusCells int) (vec.Vec2, bool) {
	if w.nav == nil {
		return vec.Vec2{}, false
	}
	cx, cy := w.nav.WorldToCell(pos)
	bestScore := -1e9
	var bestPt vec.Vec2
	found := false
	for dy := -radiusCells; dy <= radiusCells; dy++ {
		ny := cy + dy
		if ny < 0 || ny >= w.nav.Rows {
			continue
		}
		for dx := -radiusCells; dx <= radiusCells; dx++ {
			nx := cx + dx
			if nx < 0 || nx >= w.nav.Cols || (dx == 0 && dy == 0) {
				continue
			}
			if !w.nav.Passable(ci, nx, ny) {
				continue
			}
			pt := w.nav.CellCenter(nx, ny)
			dz := w.ter.HeightAt(pt.X, pt.Y) - curZ
			if dz > 2.2 {
				continue
			}
			idx := ny*w.nav.Cols + nx
			clr := float64(w.nav.Clearance[ci][idx])
			sl := float64(w.nav.CellSlope[idx])
			score := math.Min(clr, 12.0) - sl*10.0 - pos.Dist(pt)*0.15
			if score > bestScore {
				bestScore = score
				bestPt = pt
				found = true
			}
		}
	}
	return bestPt, found
}

// nearestSameLevelPassable finds the closest passable cell to pos whose terrain elevation
// does not jump up a sheer cliff (preferring same-level or slightly lower ground).
func (w *World) nearestSameLevelPassable(ci int, pos vec.Vec2, curZ float64, maxR int) (vec.Vec2, bool) {
	if w.nav == nil {
		return vec.Vec2{}, false
	}
	cx, cy := w.nav.WorldToCell(pos)
	bestScore := 1e9
	var bestPt vec.Vec2
	found := false
	for r := 1; r <= maxR; r++ {
		for dy := -r; dy <= r; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= w.nav.Rows {
				continue
			}
			for dx := -r; dx <= r; dx++ {
				if dx != -r && dx != r && dy != -r && dy != r {
					continue
				}
				nx := cx + dx
				if nx < 0 || nx >= w.nav.Cols || !w.nav.Passable(ci, nx, ny) {
					continue
				}
				pt := w.nav.CellCenter(nx, ny)
				dz := w.ter.HeightAt(pt.X, pt.Y) - curZ
				// Reject cells up a cliff (>1.6u higher than us)
				if dz > 1.6 {
					continue
				}
				score := pos.Dist(pt) + math.Max(0, dz)*2.5
				if score < bestScore {
					bestScore = score
					bestPt = pt
					found = true
				}
			}
		}
		if found && float64(r*terrain.NavCellSize) > bestScore {
			break
		}
	}
	return bestPt, found
}

func polylineLength(start vec.Vec2, wps []vec.Vec2) float64 {
	total := 0.0
	prev := start
	for _, wp := range wps {
		total += prev.Dist(wp)
		prev = wp
	}
	return total
}

func pointToSegmentDist(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	lenSq := ab.LenSq()
	if lenSq < 1e-6 {
		return p.Dist(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/lenSq, 0.0, 1.0)
	return p.Dist(a.Add(ab.Scale(t)))
}

// hasPassableSegment tests hard static/water passability along a->b (ignoring soft slope/idle-unit
// penalties so minor traffic or slope wobbles don't trigger unnecessary in-flight repaths).
func (w *World) hasPassableSegment(ci int, a, b vec.Vec2) bool {
	if w.nav == nil {
		return true
	}
	dist := a.Dist(b)
	if dist < 1.0 {
		return true
	}
	steps := int(math.Ceil(dist / 1.5))
	for i := 1; i < steps; i++ {
		p := a.Lerp(b, float64(i)/float64(steps))
		cx, cy := w.nav.WorldToCell(p)
		if !w.nav.Passable(ci, cx, cy) {
			return false
		}
	}
	return true
}

func trimPassedLeadingWaypoints(pos vec.Vec2, wps []vec.Vec2) []vec.Vec2 {
	for len(wps) > 1 {
		seg := wps[1].Sub(wps[0])
		if seg.LenSq() < 1e-4 {
			wps = wps[1:]
			continue
		}
		// If unit is already beyond wps[0] along the segment toward wps[1], skip wps[0]
		if pos.Sub(wps[0]).Dot(seg) > 0 && pos.Dist(wps[0]) < 5.0 {
			wps = wps[1:]
			continue
		}
		break
	}
	return wps
}

func wrapAngleSim(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

// SpawnStarterSquads places a balanced Blue (team 0) and Red (team 1) starter tank squad near
// each HQ (or opposing map flanks if no HQs are defined) for immediate playable selection & orders.
func (w *World) SpawnStarterSquads() {
	wCenter := vec.V2(float64(w.ter.Width)*0.5, float64(w.ter.Height)*0.5)
	spawnAt := func(team int, anchor vec.Vec2) {
		dir := wCenter.Sub(anchor)
		if dir.LenSq() < 1e-4 {
			dir = vec.V2(1, 0)
		} else {
			dir = dir.Norm()
		}
		perp := dir.Perp()
		heading := dir.Angle()

		type spec struct {
			key   string
			along float64
			side  float64
		}
		layout := []spec{
			{"heavy_tank", 27.0, 0.0},
			{"medium_tank", 22.0, -7.5},
			{"medium_tank", 22.0, +7.5},
			{"light_tank", 17.0, -11.0},
			{"light_tank", 17.5, 0.0},
			{"light_tank", 17.0, +11.0},
			{"artillery", 11.5, 0.0},
		}
		for _, s := range layout {
			p := anchor.Add(dir.Scale(s.along)).Add(perp.Scale(s.side))
			if w.nav != nil {
				uDef := w.gd.Units.Units[s.key]
				ci := terrain.ClassIndex(uDef.Class)
				if cx, cy, ok := w.nav.NearestPassable(ci, p, 14); ok {
					p = w.nav.CellCenter(cx, cy)
				}
			}
			w.SpawnUnit(s.key, team, p, heading, false)
		}
	}

	if len(w.ter.Meta.HQs) >= 2 {
		for _, hq := range w.ter.Meta.HQs {
			if hq.Player == 0 || hq.Player == 1 {
				spawnAt(hq.Player, hq.Pos)
			}
		}
		return
	}
	spawnAt(0, vec.V2(float64(w.ter.Width)*0.22, float64(w.ter.Height)*0.5))
	spawnAt(1, vec.V2(float64(w.ter.Width)*0.78, float64(w.ter.Height)*0.5))
}
