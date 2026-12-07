package sim

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/nav"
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

// issueOrderCommand handles CmdMove, CmdAttackMove, CmdAttack, CmdAttackGround, CmdStop, and CmdHoldPosition.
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

// issueGroupMoveOrder assigns class-ordered formation slots via sim/nav (L/XL front, M middle, S rear)
// and shares one HPA* path per size class when the group is cohesive.
func (w *World) issueGroupMoveOrder(targets []*Unit, ordKind OrderKind, dest vec.Vec2, queue bool) {
	sort.Slice(targets, func(i, j int) bool {
		ci := terrain.ClassIndex(w.unitClass(targets[i]))
		cj := terrain.ClassIndex(w.unitClass(targets[j]))
		if ci != cj {
			return ci > cj
		}
		return targets[i].ID < targets[j].ID
	})

	members := make([]nav.FormationMember, len(targets))
	for i, u := range targets {
		anchor := u.Pos
		if queue && u.order.Kind != OrderNone {
			if len(u.orderQueue) > 0 {
				anchor = u.orderQueue[len(u.orderQueue)-1].Target
			} else {
				anchor = u.order.Target
			}
		}
		members[i] = nav.FormationMember{Anchor: anchor, Radius: u.Radius}
	}
	allOffsets := nav.ComputeFormationOffsets(members, dest)

	var immediate []*Unit
	var offsets []vec.Vec2
	for i, u := range targets {
		if queue && u.order.Kind != OrderNone {
			ci := terrain.ClassIndex(w.unitClass(u))
			slot := dest
			if len(targets) > 1 {
				slot = nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(allOffsets[i]))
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
	if len(immediate) == 1 {
		u := immediate[0]
		w.startUnitOrder(u, Order{Kind: ordKind, Target: dest}, dest, false)
		return
	}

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
			slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
			w.startUnitOrder(u, Order{Kind: ordKind, Target: slot}, slot, true)
			continue
		}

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
			for _, idx := range idxs {
				u := immediate[idx]
				slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
				w.startUnitOrder(u, Order{Kind: ordKind, Target: slot}, slot, true)
			}
			continue
		}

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
			slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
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

func (w *World) navSubject(u *Unit, ci int, finalApproaching bool) nav.SubjectState {
	uDef := w.gd.Units.Units[u.TypeKey]
	return nav.SubjectState{
		ID:               u.ID,
		ClassIdx:         ci,
		Pos:              u.Pos,
		Angle:            u.Angle,
		Radius:           u.Radius,
		Mass:             u.Mass,
		MaxSpeed:         uDef.Speed,
		WadeDepth:        uDef.WadeDepth,
		MaxSlope:         w.gd.Physics.MaxSlope,
		FinalApproaching: finalApproaching,
	}
}

// stepPathfindingAndSteering drains the per-tick HPA* budget and steers all ordered vehicles
// through sim/nav + physical traction forces.
func (w *World) stepPathfindingAndSteering() {
	if w.pathfinder == nil {
		return
	}
	if w.tick%10 == 0 {
		w.refreshDynamicNavCosts()
	}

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
				u.waypoints = nav.OffsetGroupWaypoints(w.nav, ci, u.Pos, u.order.Target, gp.offsets[i], res.Waypoints)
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
		newWPs := nav.TrimPassedLeadingWaypoints(u.Pos, res.Waypoints)
		ci := terrain.ClassIndex(w.unitClass(u))
		if !nav.ShouldAcceptRepath(w.nav, ci, u.Pos, u.waypoints, newWPs, forced) {
			continue
		}
		u.waypoints = newWPs
		u.segStart = u.Pos
		u.lastPathTick = w.tick
	}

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
			w.retreatFromPoint(u, tu.Pos)
			return
		}
		standoff := u.Radius + tu.Radius + 4.5
		if effR := w.effectiveWeaponRange(u, tu); effR > standoff {
			standoff = effR * 0.90
		}
		if distToTarget <= standoff && w.hasClearLineOfFireToUnit(u, tu) {
			u.waypoints = u.waypoints[:0]
			w.phys.ClearDrive(u.BodyID)
			return
		}
		if !u.pathPending && u.repathCooldown == 0 {
			needRepath := len(u.waypoints) == 0 || u.waypoints[len(u.waypoints)-1].Dist(tu.Pos) > 8.0
			if needRepath {
				u.repathCooldown = 45
				w.repathUnit(u, tu.Pos, true)
			}
		}

	case OrderAttackGround:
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
		if wDef, _, armed := w.unitWeaponDef(u); armed && wDef.MinRange > 0 {
			if w.retreatFromCloseEnemy(u, wDef.MinRange) {
				return
			}
		}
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

	ci := terrain.ClassIndex(w.unitClass(u))
	if u.pathPending && len(u.waypoints) == 0 {
		if u.Pos.Dist(u.order.Target) < 12.0 && w.nav.HasLineOfSight(ci, u.Pos, u.order.Target) {
			uDef := w.gd.Units.Units[u.TypeKey]
			w.phys.SetDrive(u.BodyID, uDef.Speed*0.6, u.order.Target.Sub(u.Pos).Angle())
		}
		return
	}
	if len(u.waypoints) == 0 {
		w.advanceOrClearOrder(u)
		return
	}

	for len(u.waypoints) > 1 {
		wp := u.waypoints[0]
		reachR := math.Max(3.0, u.Radius*1.65)
		if u.Pos.Dist(wp) <= reachR {
			u.waypoints = u.waypoints[1:]
			u.segStart = u.Pos
			continue
		}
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
		stopR = math.Max(stopR, math.Max(3.4, u.Radius*1.65))
	}
	if isFinal && dist <= stopR {
		w.advanceOrClearOrder(u)
		return
	}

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
				if w.ter.SlopeAt(u.Pos.X, u.Pos.Y) > 0.25 || w.hasCloseStaticOrBoulder(u) {
					if clearPt, ok := nav.HighestClearanceNeighbor(w.ter, w.nav, ci, u.Pos, u.Z, 4); ok && clearPt.Dist(u.Pos) > 1.5 {
						u.repathCooldown = 45
						u.waypoints = append([]vec.Vec2{clearPt}, u.waypoints...)
						u.segStart = u.Pos
						return
					}
				}
				u.repathCooldown = 75
				u.waitTicks = 3 + int(u.ID%4)
				w.repathUnit(u, u.order.Target, true)
				return
			}
		}

		if u.repathCooldown == 0 && !u.pathPending && w.tick-u.lastPathTick > 45 && dist > 16.0 {
			hardBlocked := !nav.HasPassableSegment(w.nav, ci, u.Pos, wp)
			offCorridor := nav.PointToSegmentDist(u.Pos, u.segStart, wp) > 6.5
			if hardBlocked || offCorridor {
				u.repathCooldown = 75
				w.repathUnit(u, u.order.Target, hardBlocked)
			}
		}
	}

	uDef := w.gd.Units.Units[u.TypeKey]
	curCX, curCY := w.nav.WorldToCell(u.Pos)
	curPass := w.nav.Passable(ci, curCX, curCY)
	if uDef.WadeDepth > 0 && w.ter.WaterLevel-u.Z > uDef.WadeDepth*0.80 && !curPass {
		if nx, ny, ok := w.nav.NearestPassable(ci, u.Pos, 12); ok {
			dry := w.nav.CellCenter(nx, ny)
			escAng := dry.Sub(u.Pos).Angle()
			angErr := math.Abs(nav.WrapAngle(escAng - u.Angle))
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
		if safePt, ok := nav.NearestSameLevelPassable(w.ter, w.nav, ci, u.Pos, u.Z, 10); ok {
			escAng := safePt.Sub(u.Pos).Angle()
			escSpd := uDef.Speed
			if math.Abs(nav.WrapAngle(escAng-u.Angle)) > 1.05 {
				escSpd = 0.10
			}
			w.phys.SetDrive(u.BodyID, escSpd, escAng)
			return
		}
	}

	spd := uDef.Speed
	if isFinal && !hasQueuedNext && dist < stopR*2.6 {
		spd *= vec.Clamp(dist/(stopR*2.6), 0.35, 1.0)
	}

	wantDir := toWP.Norm()
	finalApproaching := isFinal && !hasQueuedNext && dist < stopR*2.2
	subj := w.navSubject(u, ci, finalApproaching)
	wantDir, trafficSpdScale := nav.ApplyTrafficPassing(w.ter, w.nav, subj, wantDir, dist, w.trafficActors)
	spd *= trafficSpdScale
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, wantDir.Angle())

	slope := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)
	angDiff := math.Abs(nav.WrapAngle(desiredHeading - u.Angle))
	if slope > 0.12 {
		if angDiff > 1.25 {
			spd *= 0.80
		} else if angDiff > 0.65 {
			spd *= 0.90
		}
	} else {
		if angDiff > 1.1 {
			spd *= 0.38
		} else if angDiff > 0.55 {
			spd *= 0.72
		}
	}
	w.phys.SetDrive(u.BodyID, spd, desiredHeading)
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
	subj := w.navSubject(u, ci, false)
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, away.Angle())
	angErr := math.Abs(nav.WrapAngle(desiredHeading - u.Angle))
	if angErr > 2.0 {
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

func wrapAngleSim(a float64) float64 {
	return nav.WrapAngle(a)
}
