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
			u.guardPos = u.Pos
			u.hasGuardPos = true
		}
		return

	case CmdHoldPosition:
		for _, u := range targets {
			w.clearUnitOrder(u)
			u.moveStance = MoveHoldPosition
			u.guardPos = u.Pos
			u.hasGuardPos = true
			u.order = Order{Kind: OrderHoldPosition, Target: u.Pos}
		}
		return

	case CmdSetFireStance:
		st := FireStance(int(math.Round(cmd.Value)))
		if st > HoldFire {
			st = FireAtWill
		}
		for _, u := range targets {
			u.fireStance = st
			if st == HoldFire {
				u.targetID = 0
			}
		}
		return

	case CmdSetMoveStance:
		st := MoveStance(int(math.Round(cmd.Value)))
		if st > MoveAggressive {
			st = MoveDefensive
		}
		for _, u := range targets {
			u.moveStance = st
			u.guardPos = u.Pos
			u.hasGuardPos = true
			if st == MoveHoldPosition && u.order.Kind == OrderNone {
				u.order = Order{Kind: OrderHoldPosition, Target: u.Pos}
				w.phys.ClearDrive(u.BodyID)
			} else if st != MoveHoldPosition && u.order.Kind == OrderHoldPosition {
				u.order = Order{}
			}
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

func (w *World) flagCaptureRadius() float64 {
	if w.gd != nil && w.gd.Economy.FlagCaptureRadius > 0 {
		return w.gd.Economy.FlagCaptureRadius
	}
	return 4.0
}

// unownedFlagAtPoint returns the closest capturable flag not currently owned by team whose
// FlagPos lies within flagCaptureRadius + pad of p.
func (w *World) unownedFlagAtPoint(team int, p vec.Vec2, pad float64) (vec.Vec2, int, bool) {
	if w.ter == nil || (team != 0 && team != 1) {
		return vec.Vec2{}, -1, false
	}
	maxD := w.flagCaptureRadius() + pad
	maxD2 := maxD * maxD
	bestD2 := maxD2 + 1.0
	bestID := -1
	var bestPos vec.Vec2
	for _, sec := range w.ter.Meta.Sectors {
		if !sec.HasFlag || sec.HomePlayer >= 0 {
			continue
		}
		if w.SectorOwner(sec.ID) == team {
			continue
		}
		d2 := p.DistSq(sec.FlagPos)
		if d2 <= maxD2 && (bestID < 0 || d2 < bestD2-1e-6 || (math.Abs(d2-bestD2) <= 1e-6 && sec.ID < bestID)) {
			bestD2 = d2
			bestID = sec.ID
			bestPos = sec.FlagPos
		}
	}
	if bestID < 0 {
		return vec.Vec2{}, -1, false
	}
	return bestPos, bestID, true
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

	// Snap Move / Attack-Move clicks near an unowned flag directly onto the flag center, and place
	// the closest member of a multi-unit group dead-center on the flag so it always captures cleanly.
	snappedToFlag := false
	if len(targets) > 0 {
		if flagPos, _, ok := w.unownedFlagAtPoint(targets[0].Team, dest, 3.0); ok {
			dest = flagPos
			snappedToFlag = true
		}
	}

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
	if snappedToFlag && len(targets) > 1 {
		bestIdx := 0
		bestD2 := members[0].Anchor.DistSq(dest)
		for i := 1; i < len(members); i++ {
			if d2 := members[i].Anchor.DistSq(dest); d2 < bestD2 {
				bestD2 = d2
				bestIdx = i
			}
		}
		allOffsets[bestIdx] = vec.Vec2{}
	}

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
			u.unwedgeTicks = 0
			u.hasUnwedgeBypass = false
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
	u.unwedgeTicks = 0
	u.hasUnwedgeBypass = false
	u.hasLOFGoal = false
	u.idleDriveActive = false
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
	u.unwedgeTicks = 0
	u.hasUnwedgeBypass = false
	u.hasLOFGoal = false
	u.idleDriveActive = false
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
	if u.lofProbeCD > 0 {
		u.lofProbeCD--
	}

	switch u.order.Kind {
	case OrderNone:
		w.stepIdleStance(u)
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
			w.pivotFrontTowardThreat(u, tu.Pos, true)
			return
		}
		// If already within firing range but occluded by a hill, rock, or wreck, prefer a smart
		// lateral / high-ground sidestep with clear LOF instead of blindly driving into the blocker.
		if distToTarget <= standoff && !u.pathPending && u.lofProbeCD == 0 && len(u.waypoints) == 0 {
			if lofPt, okLOF := w.findClearLOFPosition(u, tu, u.Pos, 16.0); okLOF {
				u.repathCooldown = 30
				w.repathUnit(u, lofPt, true)
			}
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
				w.pivotFrontTowardThreat(u, u.order.Target, true)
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
					w.pivotFrontTowardThreat(u, tu.Pos, true)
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
	uDef := w.gd.Units.Units[u.TypeKey]
	if u.unwedgeTicks > 0 {
		u.unwedgeTicks--
		if !u.Airborne && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
			w.phys.SetDrive(u.BodyID, -uDef.Speed*0.72, u.unwedgeHeading)
			if u.unwedgeTicks == 0 {
				u.progressPos = u.Pos
				if u.hasUnwedgeBypass {
					bp := u.unwedgeBypass
					u.hasUnwedgeBypass = false
					if bp.Dist(u.Pos) > 1.5 && (len(u.waypoints) == 0 || u.waypoints[0].Dist(bp) > 2.5) {
						u.waypoints = append([]vec.Vec2{bp}, u.waypoints...)
						u.segStart = u.Pos
					}
				} else {
					w.repathUnit(u, u.order.Target, true)
				}
			}
			return
		}
		u.unwedgeTicks = 0
		u.hasUnwedgeBypass = false
	}

	if u.pathPending && len(u.waypoints) == 0 {
		if u.Pos.Dist(u.order.Target) < 12.0 && w.nav.HasLineOfSight(ci, u.Pos, u.order.Target) {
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

	// Check whether this Move / Attack-Move waypoint is capturing an unowned flag:
	// if so, decelerate cleanly into the ring and wait until the flag flips before advancing!
	onUnownedFlag := false
	if u.order.Kind == OrderMove || u.order.Kind == OrderAttackMove {
		flagPad := 0.5
		if hasQueuedNext {
			flagPad = 2.5
		}
		if _, _, ok := w.unownedFlagAtPoint(u.Team, u.order.Target, flagPad); ok {
			onUnownedFlag = true
		}
	}

	stopR := math.Max(1.8, u.Radius*1.10)
	if u.inFormation {
		stopR = math.Max(2.4, u.Radius*1.35)
	}
	if hasQueuedNext && !onUnownedFlag {
		stopR = math.Max(stopR, math.Max(3.4, u.Radius*1.65))
	}
	if onUnownedFlag {
		capStop := math.Max(1.8, w.flagCaptureRadius()*0.72)
		if stopR > capStop {
			stopR = capStop
		}
	}
	if isFinal && dist <= stopR {
		if onUnownedFlag {
			// Hold cleanly inside the flag ring until capture finishes (3s), turning front armor
			// toward any active threat while waiting (unless locked in Hold Position stance).
			if tp, ok := w.activeThreatPosForUnit(u); ok {
				w.pivotFrontTowardThreat(u, tp, true)
			} else {
				w.phys.ClearDrive(u.BodyID)
			}
			u.stuckTicks = 0
			u.progressPos = u.Pos
			return
		}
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
			if isFinal && !onUnownedFlag && dist <= stopR*crowdMult && u.stuckTicks >= 36 {
				w.advanceOrClearOrder(u)
				return
			}
			stuckThresh := 32
			if ci >= 2 {
				stuckThresh = 42 // slower-accelerating L/XL tanks need slightly longer before declaring stuck
			}
			if u.stuckTicks >= stuckThresh && u.repathCooldown == 0 && !u.pathPending {
				u.stuckTicks = 0
				u.consecutiveStucks++
				if u.consecutiveStucks == 4 || (u.consecutiveStucks > 4 && u.consecutiveStucks%4 == 0) {
					w.emitEvent(SeverityWarn, "unit_stuck", u.Team, u.ID, u.Pos,
						fmt.Sprintf("%s stuck %d cycles near (%.1f,%.1f) goal=(%.1f,%.1f) slope=%.2f",
							u.TypeKey, u.consecutiveStucks, u.Pos.X, u.Pos.Y, u.order.Target.X, u.order.Target.Y, w.ter.SlopeAt(u.Pos.X, u.Pos.Y)))
				}
				slopeHere := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)
				blockerPos, blockerR, frontBlocked := w.findFrontBlocker(u, ci)
				if (frontBlocked || u.consecutiveStucks >= 2) && slopeHere <= 0.35 && w.isRearReverseSafe(u, ci, u.Radius+2.2) {
					u.unwedgeTicks = 15
					if u.consecutiveStucks >= 2 {
						u.unwedgeTicks = 20
					}
					u.unwedgeHeading, u.unwedgeBypass, u.hasUnwedgeBypass = w.planUnwedgeManeuver(u, ci, wp, blockerPos, blockerR, frontBlocked)
					u.repathCooldown = 52
					return
				}
				if slopeHere > 0.25 || w.hasCloseStaticOrBoulder(u) {
					if clearPt, ok := nav.HighestClearanceNeighbor(w.ter, w.nav, ci, u.Pos, u.Z, 4); ok && clearPt.Dist(u.Pos) > 1.5 {
						dup := len(u.waypoints) > 0 && u.waypoints[0].Dist(clearPt) <= 2.5
						if !dup && u.consecutiveStucks%2 == 1 {
							u.repathCooldown = 45
							u.waypoints = append([]vec.Vec2{clearPt}, u.waypoints...)
							u.segStart = u.Pos
							return
						}
					}
				}
				u.repathCooldown = 65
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
		// If we are squeezing cleanly across a brief flat crease directly toward a nearby
		// passable waypoint (e.g. exiting a tight HQ+turret pocket), drive straight to wp
		// rather than letting NearestSameLevelPassable yank the vehicle back into the pocket.
		wpCX, wpCY := w.nav.WorldToCell(wp)
		if dist <= 12.0 && w.nav.Passable(ci, wpCX, wpCY) && w.nav.CanSqueezeBetween(ci, u.Pos, wp) {
			escAng := wp.Sub(u.Pos).Angle()
			angErr := math.Abs(nav.WrapAngle(escAng - u.Angle))
			escSpd := uDef.Speed
			if angErr > 1.05 {
				escSpd = 0.14 * uDef.Speed
			}
			w.phys.SetDrive(u.BodyID, escSpd, escAng)
			return
		}
		if safePt, ok := nav.NearestSameLevelPassable(w.ter, w.nav, ci, u.Pos, u.Z, 10); ok {
			escAng := safePt.Sub(u.Pos).Angle()
			angErr := math.Abs(nav.WrapAngle(escAng - u.Angle))
			if angErr > 2.45 && w.isRearReverseSafe(u, ci, u.Radius+1.8) && w.ter.SlopeAt(safePt.X, safePt.Y) <= w.gd.Physics.MaxSlope*0.88 {
				w.phys.SetDrive(u.BodyID, -uDef.Speed*0.75, nav.WrapAngle(escAng+math.Pi))
				return
			}
			escSpd := uDef.Speed
			if angErr > 1.05 {
				escSpd = 0.10
			}
			w.phys.SetDrive(u.BodyID, escSpd, escAng)
			return
		}
	}

	spd := uDef.Speed
	passThrough := hasQueuedNext && !onUnownedFlag
	if isFinal && !passThrough && dist < stopR*2.6 {
		spd *= vec.Clamp(dist/(stopR*2.6), 0.35, 1.0)
	}

	wantDir := toWP.Norm()
	finalApproaching := isFinal && !passThrough && dist < stopR*2.2
	subj := w.navSubject(u, ci, finalApproaching)
	wantDir, trafficSpdScale := nav.ApplyTrafficPassing(w.ter, w.nav, subj, wantDir, dist, w.trafficActors)
	spd *= trafficSpdScale
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, wantDir.Angle(), w.trafficActors)

	slope := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)
	angDiff := math.Abs(nav.WrapAngle(desiredHeading - u.Angle))
	if slope > 0.12 {
		if angDiff > 1.25 {
			spd *= 0.80
		} else if angDiff > 0.65 {
			spd *= 0.90
		}
	} else {
		if !uDef.Wheeled && angDiff > 1.45 {
			spd *= 0.14
		} else if angDiff > 1.1 {
			spd *= 0.35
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
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, away.Angle(), w.trafficActors)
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
			u.guardPos = u.Pos
			u.hasGuardPos = true
			w.phys.ClearDrive(u.BodyID)
			return
		}
		w.startUnitOrder(u, next, next.Target, false)
		return
	}
	w.clearUnitOrder(u)
	u.guardPos = u.Pos
	u.hasGuardPos = true
	if u.moveStance == MoveHoldPosition {
		u.order = Order{Kind: OrderHoldPosition, Target: u.Pos}
	}
}

// activeThreatPosForUnit returns the highest-priority threat position for defensive hull pivoting:
// active combat target first, then recent attacker within the last 6 seconds.
func (w *World) activeThreatPosForUnit(u *Unit) (vec.Vec2, bool) {
	if u.targetID != 0 {
		if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			return tu.Pos, true
		}
	}
	if u.order.Kind == OrderAttackUnit && u.order.TargetUnitID != 0 {
		if tu, ok := w.units[u.order.TargetUnitID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			return tu.Pos, true
		}
	}
	if w.tick-u.lastAttackedTick <= 180 {
		if u.lastAttackerID != 0 {
			if at, ok := w.units[u.lastAttackerID]; ok && at.Kind.IsAlive() && at.HP > 0 && at.Team != u.Team {
				return at.Pos, true
			}
		}
		if u.lastAttackerPos.X != 0 || u.lastAttackerPos.Y != 0 {
			return u.lastAttackerPos, true
		}
	}
	return vec.Vec2{}, false
}

// pivotFrontTowardThreat turns u's hull in place (zero forward speed) so its frontal armor faces
// threatPos. Strictly skipped when u is in Hold Position stance/order, airborne, sinking, or an
// artillery unit currently aiming/firing (fireWhenStopped).
func (w *World) pivotFrontTowardThreat(u *Unit, threatPos vec.Vec2, hasActiveTarget bool) {
	if u.moveStance == MoveHoldPosition || u.order.Kind == OrderHoldPosition || u.Airborne || u.Sinking {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	if uDef.FireWhenStopped && hasActiveTarget {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	delta := threatPos.Sub(u.Pos)
	if delta.LenSq() < 1.0 {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	desiredAngle := delta.Angle()
	if math.Abs(nav.WrapAngle(desiredAngle-u.Angle)) > 0.12 {
		w.phys.SetDrive(u.BodyID, 0, desiredAngle)
		return
	}
	w.phys.ClearDrive(u.BodyID)
}

// findClearLOFPosition probes a deterministic ring of nearby passable cells within maxLeash of
// anchor (preferring higher ground first, then shorter sidesteps) for a position with unobstructed
// ballistic line-of-fire to target.
func (w *World) findClearLOFPosition(u, target *Unit, anchor vec.Vec2, maxLeash float64) (vec.Vec2, bool) {
	if w.nav == nil || w.ter == nil || u == nil || target == nil {
		return vec.Vec2{}, false
	}
	u.lofProbeCD = 20
	ci := terrain.ClassIndex(w.unitClass(u))
	baseAng := target.Pos.Sub(u.Pos).Angle()
	radii := [3]float64{5.5, 10.5, 15.0}
	angOffsets := [8]float64{
		math.Pi * 0.25, -math.Pi * 0.25,
		math.Pi * 0.50, -math.Pi * 0.50,
		0, math.Pi * 0.75, -math.Pi * 0.75, math.Pi,
	}

	bestScore := -1e9
	var bestPt vec.Vec2
	found := false

	for _, rad := range radii {
		for _, off := range angOffsets {
			dir := vec.FromAngle(baseAng + off)
			cand := u.Pos.Add(dir.Scale(rad))
			if maxLeash > 0 && cand.Dist(anchor) > maxLeash {
				continue
			}
			cx, cy := w.nav.WorldToCell(cand)
			if !w.nav.Passable(ci, cx, cy) {
				continue
			}
			cellPt := w.nav.CellCenter(cx, cy)
			if maxLeash > 0 && cellPt.Dist(anchor) > maxLeash {
				continue
			}
			if !w.nav.HasLineOfSight(ci, u.Pos, cellPt) {
				continue
			}
			if w.ter.SlopeAt(cellPt.X, cellPt.Y) > w.gd.Physics.MaxSlope*0.85 {
				continue
			}
			// Avoid stacking directly onto another living vehicle
			occupied := false
			for i := range w.trafficActors {
				a := &w.trafficActors[i]
				if a.ID == u.ID || !a.IsVehicle {
					continue
				}
				minGap := u.Radius + a.Radius + 0.7
				if cellPt.DistSq(a.Pos) < minGap*minGap {
					occupied = true
					break
				}
			}
			if occupied {
				continue
			}
			if !w.hasClearLineOfFireFromPos(u, cellPt, target) {
				continue
			}
			candZ := w.ter.HeightAt(cellPt.X, cellPt.Y)
			score := (candZ-u.Z)*3.2 - u.Pos.Dist(cellPt)*0.35
			if score > bestScore {
				bestScore = score
				bestPt = cellPt
				found = true
			}
		}
	}
	return bestPt, found
}

// stepIdleStance drives autonomous stance behavior for idle (OrderNone) vehicles:
//   - MoveHoldPosition: strictly stationary, locked facing.
//   - MoveDefensive: pivot hull front toward threats; sidestep for blocked LOF or pursue within 18u leash,
//     then return to guardPos once clear.
//   - MoveAggressive: pursue threats freely, sidestep for blocked LOF, and pivot hull front toward threats.
func (w *World) stepIdleStance(u *Unit) {
	if u.Airborne || u.Sinking || w.disableCombat {
		return
	}
	if u.moveStance == MoveHoldPosition {
		if u.idleDriveActive {
			w.phys.ClearDrive(u.BodyID)
			u.idleDriveActive = false
		}
		return
	}
	wDef, _, armed := w.unitWeaponDef(u)
	if armed && wDef.MinRange > 0 {
		if w.retreatFromCloseEnemy(u, wDef.MinRange) {
			u.idleDriveActive = true
			return
		}
	}

	// Already engaged with clear LOF -> hold ground and pivot hull front toward target!
	if u.targetID != 0 {
		if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			u.hasLOFGoal = false
			u.idleDriveActive = true
			w.pivotFrontTowardThreat(u, tu.Pos, true)
			return
		}
	}

	// Continue an in-progress lateral / high-ground LOF sidestep cleanly across probe cooldown ticks.
	if u.hasLOFGoal {
		if u.Pos.Dist(u.lofGoal) <= 2.0 {
			u.hasLOFGoal = false
		} else {
			u.idleDriveActive = true
			w.driveTowardShortGoal(u, u.lofGoal)
			return
		}
	}

	// If idle and armed (not Hold Fire), check for a nearby blocked/just-out-of-range threat within stance leash.
	if armed && u.fireStance != HoldFire && (u.Team == 0 || u.Team == 1) {
		const defensiveLeash = 18.0
		uDef := w.gd.Units.Units[u.TypeKey]
		anchor := u.Pos
		if u.hasGuardPos {
			anchor = u.guardPos
		}
		leash := defensiveLeash
		if u.moveStance == MoveAggressive {
			leash = 0 // unlimited pursuit
		}

		// Search for nearest enemy worth repositioning/pursuing
		searchR := wDef.Range + 16.0
		if u.moveStance == MoveAggressive {
			searchR = math.Max(wDef.Range+45.0, uDef.Sight)
		}
		// ReturnFire only chases/sidesteps when recently attacked
		canAct := u.fireStance == FireAtWill || (u.fireStance == ReturnFire && w.tick-u.lastAttackedTick <= 300)
		if canAct {
			var bestThreat *Unit
			bestD2 := searchR * searchR
			for _, e := range w.aliveTeam[1-u.Team] {
				if e.ID == u.ID || e.HP <= 0 {
					continue
				}
				d2 := u.Pos.DistSq(e.Pos)
				if d2 < bestD2 {
					bestD2 = d2
					bestThreat = e
				}
			}
			if bestThreat != nil {
				dist := math.Sqrt(bestD2)
				effR := w.effectiveWeaponRange(u, bestThreat)
				// Case A: Enemy is in range (or just outside) but LOF is blocked -> smart high-ground / lateral sidestep!
				if dist <= effR+8.0 && !w.hasClearLineOfFireToUnit(u, bestThreat) {
					if u.lofProbeCD == 0 {
						if lofPt, ok := w.findClearLOFPosition(u, bestThreat, anchor, leash); ok {
							u.lofGoal = lofPt
							u.hasLOFGoal = true
							u.idleDriveActive = true
							w.driveTowardShortGoal(u, lofPt)
							return
						}
					}
				}
				// Case B: Enemy is out of range (within leash for Defensive, or anywhere within searchR for Aggressive)
				if dist > effR*0.92 {
					if u.moveStance == MoveAggressive {
						u.idleDriveActive = true
						w.driveTowardShortGoal(u, bestThreat.Pos)
						return
					}
					// Defensive leash: advance toward threat up to defensiveLeash from guardPos
					if u.Pos.Dist(anchor) < defensiveLeash-1.5 {
						stepDir := bestThreat.Pos.Sub(u.Pos).Norm()
						goal := u.Pos.Add(stepDir.Scale(math.Min(dist-effR*0.85, defensiveLeash-u.Pos.Dist(anchor))))
						if goal.Dist(anchor) <= defensiveLeash {
							u.idleDriveActive = true
							w.driveTowardShortGoal(u, goal)
							return
						}
					}
				}
			}
		}
	}

	// Defensive stance: calmly return to guardPos once out of combat for 4s (only after an autonomous excursion)
	if u.idleDriveActive && u.moveStance == MoveDefensive && u.hasGuardPos && u.Pos.Dist(u.guardPos) > 5.0 && w.tick-u.lastAttackedTick > 120 {
		w.driveTowardShortGoal(u, u.guardPos)
		return
	}

	// Otherwise hold position and pivot hull front toward any recent attacker!
	if tp, ok := w.activeThreatPosForUnit(u); ok {
		u.idleDriveActive = true
		w.pivotFrontTowardThreat(u, tp, false)
		return
	}
	if u.idleDriveActive {
		w.phys.ClearDrive(u.BodyID)
		u.idleDriveActive = false
	}
}

func (w *World) driveTowardShortGoal(u *Unit, goal vec.Vec2) {
	uDef := w.gd.Units.Units[u.TypeKey]
	ci := terrain.ClassIndex(w.unitClass(u))
	toG := goal.Sub(u.Pos)
	dist := toG.Len()
	if dist < 1.5 {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	wantDir := toG.Norm()
	subj := w.navSubject(u, ci, dist < 4.0)
	wantDir, spdScale := nav.ApplyTrafficPassing(w.ter, w.nav, subj, wantDir, dist, w.trafficActors)
	heading := nav.GuardCliffHeading(w.ter, w.nav, subj, wantDir.Angle(), w.trafficActors)
	spd := uDef.Speed * spdScale
	if dist < 4.5 {
		spd *= vec.Clamp(dist/4.5, 0.35, 1.0)
	}
	angDiff := math.Abs(nav.WrapAngle(heading - u.Angle))
	if angDiff > 1.1 {
		spd *= 0.38
	} else if angDiff > 0.55 {
		spd *= 0.72
	}
	w.phys.SetDrive(u.BodyID, spd, heading)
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

// findFrontBlocker reports whether a static rock/impassable boundary, dynamic boulder/wreck,
// or another vehicle sits immediately ahead of u's nose and returns its world position & radius.
func (w *World) findFrontBlocker(u *Unit, ci int) (vec.Vec2, float64, bool) {
	fwd := vec.FromAngle(u.Angle)
	right := fwd.Perp()
	bestDistSq := 1e18
	var bestPos vec.Vec2
	bestR := 1.5
	found := false

	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if o.Kind.IsScrap() {
			continue
		}
		combR := u.Radius + o.Radius
		maxDist := combR + 1.85
		rel := o.Pos.Sub(u.Pos)
		dSq := rel.LenSq()
		if dSq > maxDist*maxDist {
			continue
		}
		ahead := rel.Dot(fwd)
		lat := math.Abs(rel.Dot(right))
		if ahead > -0.15 && lat <= combR*1.15 && dSq < bestDistSq {
			bestDistSq = dSq
			bestPos = o.Pos
			bestR = o.Radius
			found = true
		}
	}
	if found {
		return bestPos, bestR, true
	}
	if w.nav != nil {
		probe := u.Pos.Add(fwd.Scale(u.Radius + 1.55))
		cx, cy := w.nav.WorldToCell(probe)
		if !w.nav.Passable(ci, cx, cy) {
			return probe, 1.5, true
		}
	}
	return vec.Vec2{}, 0, false
}

// isRearReverseSafe verifies that backing straight behind u stays on same-level passable ground
// away from cliff drops, deep water, and directly-behind obstacles.
func (w *World) isRearReverseSafe(u *Unit, ci int, dist float64) bool {
	if w.nav == nil || w.ter == nil {
		return false
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	maxSafeSlope := w.gd.Physics.MaxSlope * 0.82
	maxSafeDepth := uDef.WadeDepth * 0.82
	back := vec.FromAngle(u.Angle).Neg()
	margin := u.Radius + 1.5

	for k, frac := range [2]float64{0.55, 1.0} {
		p := u.Pos.Add(back.Scale(dist * frac))
		if p.X < margin || p.X > float64(w.ter.Width-1)-margin || p.Y < margin || p.Y > float64(w.ter.Height-1)-margin {
			return false
		}
		if w.ter.SlopeAt(p.X, p.Y) > maxSafeSlope {
			return false
		}
		h := w.ter.HeightAt(p.X, p.Y)
		if h < u.Z-1.5 {
			return false
		}
		if maxSafeDepth > 0 && w.ter.WaterLevel-h > maxSafeDepth {
			return false
		}
		cx, cy := w.nav.WorldToCell(p)
		if k == 1 && !w.nav.Passable(ci, cx, cy) {
			return false
		}
	}

	rearPt := u.Pos.Add(back.Scale(dist * 0.85))
	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if o.Kind.IsScrap() {
			continue
		}
		minGap := u.Radius + o.Radius + 0.35
		if rearPt.DistSq(o.Pos) < minGap*minGap {
			return false
		}
	}
	return true
}

// planUnwedgeManeuver picks a heading to swing toward while reversing out of a front blocker,
// plus a passable lateral bypass waypoint around the blocker so the vehicle steers around it
// after backing out instead of driving straight back into the exact same obstacle.
func (w *World) planUnwedgeManeuver(u *Unit, ci int, wp, blockerPos vec.Vec2, blockerR float64, frontBlocked bool) (float64, vec.Vec2, bool) {
	if frontBlocked && w.nav != nil {
		dir := wp.Sub(u.Pos)
		if dir.LenSq() < 1e-4 {
			dir = vec.FromAngle(u.Angle)
		} else {
			dir = dir.Norm()
		}
		right := dir.Perp()
		lat := blockerPos.Sub(u.Pos).Dot(right)

		sideOff := u.Radius + blockerR + 2.4
		fwdOff := math.Max(1.0, blockerR*0.65)
		scoreFlank := func(side float64) (vec.Vec2, float64, bool) {
			cand := blockerPos.Add(right.Scale(side * sideOff)).Add(dir.Scale(fwdOff))
			cx, cy := w.nav.WorldToCell(cand)
			if !w.nav.Passable(ci, cx, cy) {
				// Try tighter lateral offset beside current position
				cand = u.Pos.Add(right.Scale(side * (u.Radius + 2.8))).Add(dir.Scale(1.2))
				cx, cy = w.nav.WorldToCell(cand)
				if !w.nav.Passable(ci, cx, cy) {
					return vec.Vec2{}, -1e9, false
				}
			}
			idx := cy*w.nav.Cols + cx
			sc := math.Min(12.0, float64(w.nav.Clearance[ci][idx])) -
				float64(w.nav.WreckCost[idx])*0.12 -
				float64(w.nav.IdleUnitCost[idx])*0.08 -
				w.ter.SlopeAt(cand.X, cand.Y)*8.0
			if (lat > 0.10 && side < 0) || (lat < -0.10 && side > 0) {
				sc += 2.0
			}
			return cand, sc, true
		}

		pR, scR, okR := scoreFlank(1.0)
		pL, scL, okL := scoreFlank(-1.0)
		if okR || okL {
			bestSide := 1.0
			bestPt := pR
			if !okR || (okL && scL > scR) {
				bestSide = -1.0
				bestPt = pL
			}
			// On repeated stucks, alternate side if both flanks are viable
			if u.consecutiveStucks >= 2 && okR && okL && u.consecutiveStucks%2 == 0 {
				if bestSide > 0 {
					bestSide = -1.0
					bestPt = pL
				} else {
					bestSide = 1.0
					bestPt = pR
				}
			}
			heading := nav.WrapAngle(u.Angle + bestSide*0.80)
			return heading, bestPt, true
		}
	}
	if clearPt, ok := nav.HighestClearanceNeighbor(w.ter, w.nav, ci, u.Pos, u.Z, 4); ok && clearPt.Dist(u.Pos) > 1.5 {
		return clearPt.Sub(u.Pos).Angle(), clearPt, true
	}
	return u.Angle, vec.Vec2{}, false
}

func wrapAngleSim(a float64) float64 {
	return nav.WrapAngle(a)
}
