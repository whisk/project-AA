package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/path"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// driveOptions configures the unified locomotion controller for both strategic orders and
// autonomous tactical maneuvers (pursuit, LOF sidesteps, kiting, yielding, returning, capturing).
type driveOptions struct {
	allowDirectShort bool     // steer directly when <= 26u with clear NavGrid LOS (zero HPA* cost)
	allowReverse     bool     // allow reversing directly away while keeping frontal armor facing threat
	passThrough      bool     // keep speed through intermediate legs (queued orders / patrol)
	isStrategic      bool     // true when executing u.order (enables crowded final-stop settling)
	onUnownedFlag    bool     // true when decelerating into an unowned flag ring
	stopRadius       float64  // optional override for arrival distance (0 = standard stopR)
	repathDrift      float64  // trigger repath when last waypoint drifts > repathDrift from goal
	movingLeash      float64  // max lateral corridor offset during Move + MoveRoam
	biasDir          vec.Vec2 // optional unit direction for Moving Leash weave (toward/away from enemy)
	biasStrength     float64  // 0..0.75 strength of Moving Leash steering weave
	hasThreat        bool     // true when threatPos is valid (enables front-armor protection)
	threatPos        vec.Vec2 // active combat threat position to keep inside directional front armor
}

func (w *World) unitClass(u *Unit) data.SizeClass {
	if uDef, ok := w.gd.Units.Units[u.TypeKey]; ok && uDef.Class != "" {
		return uDef.Class
	}
	return data.SizeS
}

func (w *World) unitWheeled(u *Unit) bool {
	if uDef, ok := w.gd.Units.Units[u.TypeKey]; ok {
		return uDef.IsWheeled()
	}
	return false
}

func (w *World) unitNavClass(u *Unit) int {
	if uDef, ok := w.gd.Units.Units[u.TypeKey]; ok && uDef.Class != "" {
		return terrain.UnitNavClass(uDef)
	}
	return terrain.NavS
}

func (w *World) navSubject(u *Unit, ci int, finalApproaching bool) nav.SubjectState {
	uDef := w.gd.Units.Units[u.TypeKey]
	maxSl := w.gd.Physics.MaxSlopeFor(uDef.EffectiveLocomotion())
	return nav.SubjectState{
		ID:               u.ID,
		Team:             u.Team,
		ClassIdx:         ci,
		Pos:              u.Pos,
		Angle:            u.Angle,
		Radius:           u.Radius,
		Mass:             u.Mass,
		MaxSpeed:         uDef.Speed,
		WadeDepth:        uDef.WadeDepth,
		MaxSlope:         maxSl,
		FinalApproaching: finalApproaching,
	}
}

func (w *World) repathUnit(u *Unit, dest vec.Vec2, forced bool) {
	w.tickRepaths++
	u.pathPending = true
	u.repathForced = forced
	u.lastPathTick = w.tick
	u.pathGoal = dest
	u.hasPathGoal = true
	w.pathfinder.Enqueue(path.Request{
		ID:      u.ID,
		Class:   w.unitClass(u),
		Wheeled: w.unitWheeled(u),
		Start:   u.Pos,
		Goal:    dest,
	})
}

// stepPathfindingAndSteering drains the per-tick HPA* budget, updates tactical FSM behaviors,
// and drives all living mobile vehicles through the unified locomotion pipeline.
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
			ci := gp.navClass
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
				u.pathGoal = u.order.Target
				u.hasPathGoal = true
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
			if u.hasTacticalGoal {
				// Autonomous excursion goal unreachable: abort excursion cleanly without dropping strategic order.
				u.hasTacticalGoal = false
				u.tacticalGoalKind = BehaviorIdle
				u.waypoints = u.waypoints[:0]
				continue
			}
			if len(u.waypoints) == 0 {
				w.emitEvent(SeverityWarn, "path_unreachable", u.Team, u.ID, u.Pos,
					fmt.Sprintf("%s path unreachable to (%.1f,%.1f)", u.TypeKey, u.order.Target.X, u.order.Target.Y))
				w.advanceOrClearOrder(u)
			}
			continue
		}
		newWPs := nav.TrimPassedLeadingWaypoints(u.Pos, res.Waypoints)
		ci := w.unitNavClass(u)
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
		if u.repathCooldown > 0 {
			u.repathCooldown--
		}
		if u.lofProbeCD > 0 {
			u.lofProbeCD--
		}
		if u.kiteProbeCD > 0 {
			u.kiteProbeCD--
		}
		w.stepUnitBehavior(u)
	}
}

// driveToGoal is the single unified locomotion controller shared by strategic orders and
// autonomous tactical maneuvers. Short unobstructed legs steer directly; longer or obstructed
// legs use HPA* pathfinding + local avoidance + cliff/water guards + stuck reverse-unwedge.
// Returns true when u has arrived within stopRadius of goal.
func (w *World) driveToGoal(u *Unit, goal vec.Vec2, opts driveOptions) bool {
	if u.waitTicks > 0 {
		u.waitTicks--
		w.phys.ClearDrive(u.BodyID)
		return false
	}

	ci := w.unitNavClass(u)
	uDef := w.gd.Units.Units[u.TypeKey]

	// Active reverse-unwedge recovery takes priority over forward path following.
	if u.unwedgeTicks > 0 {
		u.unwedgeTicks--
		if !u.Airborne && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
			u.behavior = BehaviorUnwedging
			w.phys.SetDrive(u.BodyID, -uDef.Speed*0.72, u.unwedgeHeading)
			if u.unwedgeTicks == 0 {
				u.progressPos = u.Pos
				u.progressBestDist = 0
				if u.hasUnwedgeBypass {
					bp := u.unwedgeBypass
					u.hasUnwedgeBypass = false
					if bp.Dist(u.Pos) > 1.5 && (len(u.waypoints) == 0 || u.waypoints[0].Dist(bp) > 2.5) {
						u.waypoints = append([]vec.Vec2{bp}, u.waypoints...)
						u.segStart = u.Pos
					}
				} else {
					w.repathUnit(u, goal, true)
				}
			}
			return false
		}
		u.unwedgeTicks = 0
		u.hasUnwedgeBypass = false
	}

	stopR := opts.stopRadius
	if stopR <= 0 {
		stopR = math.Max(1.8, u.Radius*1.10)
		if u.inFormation && opts.isStrategic {
			stopR = math.Max(2.4, u.Radius*1.35)
		}
		if opts.passThrough {
			stopR = math.Max(stopR, math.Max(3.4, u.Radius*1.65))
		}
		if opts.onUnownedFlag {
			capStop := math.Max(1.8, w.flagCaptureRadius()*0.72)
			if stopR > capStop {
				stopR = capStop
			}
		}
	}

	// Invalidate cached waypoints whenever the active locomotion goal has changed
	// (e.g. transitioning from tactical pursuit/kite/LOF sidestep back to strategic order.Target).
	goalTol := 2.5
	if opts.repathDrift > goalTol {
		goalTol = opts.repathDrift
	}
	goalChanged := u.hasPathGoal && u.pathGoal.Dist(goal) > goalTol
	if goalChanged || (len(u.waypoints) > 0 && !u.hasPathGoal) {
		u.waypoints = u.waypoints[:0]
		u.hasPathGoal = false
		if u.pathPending {
			u.pathPending = false
			if w.pathfinder != nil {
				w.pathfinder.Cancel(u.ID)
			}
		}
	}

	// Fast short-line path for unobstructed local tactical steps (LOF sidestep, kite, yield, short return/pursue)
	directDist := u.Pos.Dist(goal)
	if directDist <= stopR && (len(u.waypoints) <= 1 || opts.allowDirectShort) {
		return true
	}
	if opts.allowDirectShort && directDist <= 26.0 && w.nav.HasLineOfSight(ci, u.Pos, goal) {
		if len(u.waypoints) == 0 || u.waypoints[len(u.waypoints)-1].Dist(goal) > 2.0 {
			u.waypoints = []vec.Vec2{goal}
			u.segStart = u.Pos
			u.pathGoal = goal
			u.hasPathGoal = true
		}
	} else {
		// Ensure HPA* path exists toward goal (and refresh when a dynamic goal has drifted)
		needPath := len(u.waypoints) == 0
		if !needPath && opts.repathDrift > 0 && u.waypoints[len(u.waypoints)-1].Dist(goal) > opts.repathDrift {
			needPath = true
		}
		if needPath && !u.pathPending && (u.repathCooldown == 0 || goalChanged) {
			if opts.repathDrift > 0 {
				u.repathCooldown = 36
			} else {
				u.repathCooldown = 24
			}
			w.repathUnit(u, goal, true)
		}
	}

	if u.pathPending && len(u.waypoints) == 0 {
		if directDist < 12.0 && w.nav.HasLineOfSight(ci, u.Pos, goal) {
			w.phys.SetDrive(u.BodyID, uDef.Speed*0.6, goal.Sub(u.Pos).Angle())
		}
		return false
	}
	if len(u.waypoints) == 0 {
		return directDist <= stopR*1.6
	}

	// Trim intermediate waypoints already reached or safely skippable via line-of-sight
	uCX, uCY := w.nav.WorldToCell(u.Pos)
	uOnRoad := w.nav.IsFastRoadCell(uCX, uCY)
	for len(u.waypoints) > 1 {
		wp := u.waypoints[0]
		wcx, wcy := w.nav.WorldToCell(wp)
		wpOnRoad := w.nav.IsFastRoadCell(wcx, wcy)
		reachR := math.Max(3.0, u.Radius*1.65)
		if wpOnRoad {
			if !uOnRoad {
				reachR = math.Max(1.4, u.Radius*1.1)
			} else {
				reachR = math.Max(2.2, u.Radius*1.45)
			}
		}
		if u.Pos.Dist(wp) <= reachR {
			u.waypoints = u.waypoints[1:]
			u.segStart = u.Pos
			continue
		}
		skipped := false
		maxLook := len(u.waypoints) - 1
		if maxLook > 4 {
			maxLook = 4
		}
		for k := maxLook; k >= 1; k-- {
			prevWP := u.waypoints[k-1]
			targetWP := u.waypoints[k]
			if (u.Pos.Dist(targetWP) < prevWP.Dist(targetWP) || u.Pos.Sub(prevWP).Dot(targetWP.Sub(prevWP)) > 0) &&
				w.nav.HasLineOfSight(ci, u.Pos, targetWP) {
				skippedRoad := false
				for j := 0; j < k; j++ {
					scx, scy := w.nav.WorldToCell(u.waypoints[j])
					if w.nav.IsFastRoadCell(scx, scy) {
						skippedRoad = true
						break
					}
				}
				if skippedRoad {
					tcx, tcy := w.nav.WorldToCell(targetWP)
					targetOnRoad := w.nav.IsFastRoadCell(tcx, tcy)
					if uOnRoad && targetOnRoad {
						if !w.nav.IsAllFastRoadSegment(u.Pos, targetWP) {
							continue
						}
					} else {
						viaOff := w.nav.SegmentOffRoadDistance(u.Pos, wp)
						for j := 0; j < k; j++ {
							viaOff += w.nav.SegmentOffRoadDistance(u.waypoints[j], u.waypoints[j+1])
						}
						if w.nav.SegmentOffRoadDistance(u.Pos, targetWP) > viaOff+1.5 {
							continue
						}
					}
				}
				directCost := w.nav.SegmentTravelCost(ci, u.Pos, targetWP)
				viaWPCost := w.nav.SegmentTravelCost(ci, u.Pos, wp)
				for j := 0; j < k; j++ {
					viaWPCost += w.nav.SegmentTravelCost(ci, u.waypoints[j], u.waypoints[j+1])
				}
				if directCost <= viaWPCost*1.02 {
					u.waypoints = u.waypoints[k:]
					u.segStart = u.Pos
					skipped = true
					break
				}
			}
		}
		if skipped {
			continue
		}
		break
	}

	wp := u.waypoints[0]
	toWP := wp.Sub(u.Pos)
	dist := toWP.Len()
	isFinal := len(u.waypoints) == 1
	if isFinal && dist <= stopR {
		return true
	}

	// Progress & stuck tracking with safe reverse-unwedge and dynamic repathing
	if u.Airborne {
		u.stuckTicks = 0
		u.progressPos = u.Pos
		u.progressWP = wp
		u.progressBestDist = dist
	} else {
		if u.progressWP.DistSq(wp) > 4.0 || u.progressBestDist <= 0 {
			u.progressWP = wp
			u.progressBestDist = dist
		}
		// Require genuine closing progress toward wp (or a full >=3.2u obstacle bypass) so
		// back-and-forth bouncing against a slope/rock/ally cannot reset stuckTicks forever.
		if dist <= u.progressBestDist-0.85 || u.Pos.Dist(u.progressPos) >= 3.2 {
			u.progressPos = u.Pos
			u.progressBestDist = dist
			u.stuckTicks = 0
			u.consecutiveStucks = 0
		} else {
			u.stuckTicks++
			crowdMult := 2.4
			if opts.passThrough {
				crowdMult = 4.2
			}
			if isFinal && opts.isStrategic && !opts.onUnownedFlag && dist <= stopR*crowdMult && u.stuckTicks >= 36 {
				return true
			}
			stuckThresh := 32
			if terrain.NavBaseSizeIndex(ci) >= terrain.NavL {
				stuckThresh = 42 // slower-accelerating L/XL vehicles need slightly longer before declaring stuck
			}
			if u.stuckTicks >= stuckThresh && u.repathCooldown == 0 && !u.pathPending {
				u.stuckTicks = 0
				u.consecutiveStucks++
				if opts.isStrategic && (u.consecutiveStucks == 4 || (u.consecutiveStucks > 4 && u.consecutiveStucks%4 == 0)) {
					w.emitEvent(SeverityWarn, "unit_stuck", u.Team, u.ID, u.Pos,
						fmt.Sprintf("%s stuck %d cycles near (%.1f,%.1f) goal=(%.1f,%.1f) slope=%.2f",
							u.TypeKey, u.consecutiveStucks, u.Pos.X, u.Pos.Y, goal.X, goal.Y, w.ter.SlopeAt(u.Pos.X, u.Pos.Y)))
				}
				slopeHere := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)
				blockerPos, blockerR, frontBlocked := w.findFrontBlocker(u, ci)
				if (frontBlocked || u.consecutiveStucks >= 2) && slopeHere <= 0.35 && w.isRearReverseSafe(u, ci, u.Radius+2.2) {
					u.unwedgeTicks = 20
					if u.consecutiveStucks >= 2 {
						u.unwedgeTicks = 26
					}
					u.unwedgeHeading, u.unwedgeBypass, u.hasUnwedgeBypass = w.planUnwedgeManeuver(u, ci, wp, blockerPos, blockerR, frontBlocked)
					u.repathCooldown = 52
					u.behavior = BehaviorUnwedging
					return false
				}
				if slopeHere > 0.25 || w.hasCloseStaticOrBoulder(u) {
					if clearPt, ok := nav.HighestClearanceNeighbor(w.ter, w.nav, ci, u.Pos, u.Z, 4); ok && clearPt.Dist(u.Pos) > 1.5 {
						dup := len(u.waypoints) > 0 && u.waypoints[0].Dist(clearPt) <= 2.5
						if !dup && u.consecutiveStucks%2 == 1 {
							u.repathCooldown = 45
							u.waypoints = append([]vec.Vec2{clearPt}, u.waypoints...)
							u.segStart = u.Pos
							return false
						}
					}
				}
				u.repathCooldown = 65
				u.waitTicks = 3 + int(u.ID%4)
				w.repathUnit(u, goal, true)
				return false
			}
		}

		// Off-corridor or newly-blocked segment check (skip when MoveRoam is intentionally weaving inside movingLeash)
		if u.repathCooldown == 0 && !u.pathPending && w.tick-u.lastPathTick > 45 && dist > 16.0 {
			hardBlocked := !nav.HasPassableSegment(w.nav, ci, u.Pos, wp)
			corridorTol := 6.5
			if opts.movingLeash > 0 {
				corridorTol = math.Max(corridorTol, opts.movingLeash+4.0)
			}
			offCorridor := nav.PointToSegmentDist(u.Pos, u.segStart, wp) > corridorTol
			if hardBlocked || offCorridor {
				u.repathCooldown = 75
				w.repathUnit(u, goal, hardBlocked)
			}
		}
	}

	w.steerTowardPoint(u, ci, wp, dist, stopR, isFinal, opts)
	return false
}

// steerTowardPoint computes local collision/traffic/cliff-safe velocity & heading toward wp.
func (w *World) steerTowardPoint(u *Unit, ci int, wp vec.Vec2, dist, stopR float64, isFinal bool, opts driveOptions) {
	uDef := w.gd.Units.Units[u.TypeKey]
	curCX, curCY := w.nav.WorldToCell(u.Pos)
	curPass := w.nav.Passable(ci, curCX, curCY)

	// 1. Over-depth water self-rescue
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

	// 2. Off-grid recovery & tight flat crease squeeze
	if !curPass {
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
			if angErr > 2.45 && w.isRearReverseSafe(u, ci, u.Radius+1.8) && w.ter.SlopeAt(safePt.X, safePt.Y) <= w.gd.Physics.MaxSlopeFor(uDef.EffectiveLocomotion())*0.88 {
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
	if opts.isStrategic && u.cohortSpeedCap > 0 && spd > u.cohortSpeedCap {
		spd = u.cohortSpeedCap
	}
	cruiseSpd := spd
	if surf := w.ter.SurfaceAt(u.Pos.X, u.Pos.Y); uDef.EffectiveSurfaceSpeed(surf, w.gd.Physics) > 0 {
		cruiseSpd *= uDef.EffectiveSurfaceSpeed(surf, w.gd.Physics)
		if depth := w.ter.WaterLevel - w.ter.HeightAt(u.Pos.X, u.Pos.Y); depth > 0 {
			wd := uDef.WadeDepth
			if wd <= 0 {
				wd = w.gd.Physics.DefaultWadeDepthFor(uDef.EffectiveLocomotion())
			}
			cruiseSpd *= data.ShallowWaterSpeedScale(depth, wd)
		}
	}
	if isFinal && !opts.passThrough && dist < stopR*2.6 {
		spd *= vec.Clamp(dist/(stopR*2.6), 0.35, 1.0)
	}

	wantDir := wp.Sub(u.Pos).Norm()

	// Optional Moving Leash tactical weave (OrderMove + MoveRoam): gently bias path closer to
	// weaker foes or further from stronger/firing foes without exceeding opts.movingLeash off route.
	if opts.movingLeash > 0 && opts.biasStrength > 0.01 && dist > stopR*2.5 {
		corridorDist := nav.PointToSegmentDist(u.Pos, u.segStart, wp)
		if corridorDist < opts.movingLeash*0.85 {
			right := wantDir.Perp()
			latComp := opts.biasDir.Dot(right)
			if math.Abs(latComp) > 0.08 {
				// Project bias laterally so forward progress toward destination never stalls.
				fade := vec.Clamp(1.0-corridorDist/(opts.movingLeash*0.90), 0, 1)
				latShift := right.Scale(latComp * opts.biasStrength * fade)
				blended := wantDir.Add(latShift)
				if blended.LenSq() > 1e-4 {
					wantDir = blended.Norm()
				}
			}
		}
	}

	// Smooth front-facing curve during strategic OrderMove when a directional-armor tank is actively
	// shooting an enemy on a forward/side-forward flank (keeps uncapped cruise speed while angling front armor).
	var moveCombatThreat vec.Vec2
	hasMoveCombatThreat := false
	if uDef.DirectionalArmor && opts.isStrategic && u.order.Kind == OrderMove && u.targetID != 0 {
		if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			moveCombatThreat = tu.Pos
			hasMoveCombatThreat = true
		}
	}
	if hasMoveCombatThreat && dist > 10.0 && opts.movingLeash == 0 {
		corridorDist := nav.PointToSegmentDist(u.Pos, u.segStart, wp)
		if corridorDist < 7.5 {
			frontAng := w.preferredFrontFacingAngle(u, moveCombatThreat)
			diff := nav.WrapAngle(frontAng - wantDir.Angle())
			absDiff := math.Abs(diff)
			// Gently angle up to ~20 deg toward the attacked enemy so it stays inside the ±75 deg front arc
			if absDiff > 0.15 && absDiff < 1.48 {
				shift := vec.Clamp(diff*0.28, -0.35, 0.35)
				curved := vec.FromAngle(wantDir.Angle() + shift)
				if w.nav.Passable(ci, curCX, curCY) {
					probe := u.Pos.Add(curved.Scale(u.Radius + 4.0))
					px, py := w.nav.WorldToCell(probe)
					if w.nav.Passable(ci, px, py) {
						wantDir = curved
					}
				}
			}
		}
	}

	finalApproaching := isFinal && !opts.passThrough && dist < stopR*2.2
	subj := w.navSubject(u, ci, finalApproaching)
	subj.MaxSpeed = cruiseSpd
	wantDir, trafficSpdScale := nav.ApplyTrafficPassing(w.ter, w.nav, subj, wantDir, dist, w.trafficActors)
	// Robots weaving through dense forests smoothly deflect around individual standing tree trunks.
	if uDef.Robot && dist > 1.2 && len(w.coverObstacles) > 0 {
		right := wantDir.Perp()
		var treeDeflect float64
		for _, obs := range w.coverObstacles {
			if obs.PartKind != PartTree {
				continue
			}
			combR := u.Radius + obs.Radius + 0.35
			look := combR + 2.4
			dx := obs.Pos.X - u.Pos.X
			if dx > look || dx < -look {
				continue
			}
			dy := obs.Pos.Y - u.Pos.Y
			if dy > look || dy < -look {
				continue
			}
			rel := vec.V2(dx, dy)
			ahead := rel.Dot(wantDir)
			if ahead <= -0.25 || ahead > look {
				continue
			}
			lat := rel.Dot(right)
			if math.Abs(lat) >= combR+0.55 {
				continue
			}
			prox := vec.Clamp(1.0-ahead/look, 0, 1)
			side := -1.0
			if lat < 0 || (math.Abs(lat) < 0.05 && u.ID%2 == 0) {
				side = 1.0
			}
			treeDeflect += side * (0.65 + 0.85*prox) * (1.0 - math.Abs(lat)/(combR+0.65))
		}
		if math.Abs(treeDeflect) > 0.02 {
			treeDeflect = vec.Clamp(treeDeflect, -1.35, 1.35)
			wantDir = wantDir.Add(right.Scale(treeDeflect)).Norm()
		}
	}
	spd *= trafficSpdScale
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, wantDir.Angle(), w.trafficActors)

	slope := w.ter.SlopeAt(u.Pos.X, u.Pos.Y)

	// Front-armor discipline on tactical combat moves (LOF sidestep, kiting, backoff):
	// if driving forward toward desiredHeading would turn our side/rear (>105 deg) to the enemy we are
	// fighting, reverse into position instead so our 150° front arc stays pointed at the threat!
	if uDef.DirectionalArmor && !opts.isStrategic && opts.hasThreat && slope <= 0.25 {
		frontAng := w.preferredFrontFacingAngle(u, opts.threatPos)
		if math.Abs(nav.WrapAngle(desiredHeading-frontAng)) > 1.83 && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
			w.phys.SetDrive(u.BodyID, -spd, nav.WrapAngle(desiredHeading+math.Pi))
			return
		}
	}

	angDiff := math.Abs(nav.WrapAngle(desiredHeading - u.Angle))
	if opts.allowReverse && angDiff > 2.0 && slope <= 0.25 && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
		// Reverse directly away while keeping frontal armor oriented toward the threat ahead.
		w.phys.SetDrive(u.BodyID, -spd*0.80, nav.WrapAngle(desiredHeading+math.Pi))
		return
	}

	// Smooth arrival transition from OrderMove heading into front-facing toward the attacked enemy
	// without capping speed along the arrival glide.
	arrivalBlending := false
	if hasMoveCombatThreat && isFinal && !opts.passThrough && dist <= stopR*2.8 {
		frontAng := w.preferredFrontFacingAngle(u, moveCombatThreat)
		blend := 1.0 - vec.Smoothstep(stopR*0.9, stopR*2.8, dist)
		desiredHeading = nav.WrapAngle(desiredHeading + nav.WrapAngle(frontAng-desiredHeading)*blend)
		arrivalBlending = blend > 0.15
	}

	if !arrivalBlending && !uDef.Robot {
		if slope > 0.12 {
			if angDiff > 1.25 {
				spd *= 0.80
			} else if angDiff > 0.65 {
				spd *= 0.90
			}
		} else {
			if !uDef.IsWheeled() && angDiff > 1.45 {
				spd *= 0.14
			} else if angDiff > 1.1 {
				spd *= 0.35
			} else if angDiff > 0.55 {
				spd *= 0.72
			}
		}
	}
	w.phys.SetDrive(u.BodyID, spd, desiredHeading)
}

// pivotFrontTowardThreat turns u's hull in place (zero forward speed) so its 150° frontal armor covers
// primaryThreatPos (biasing within frontal slack toward secondary threats). Only applies to units
// with DirectionalArmor; skipped for MoveHold, airborne, sinking, or non-directional-armor units
// (buggies, artillery, etc.).
func (w *World) pivotFrontTowardThreat(u *Unit, threatPos vec.Vec2, hasActiveTarget bool) {
	if u.moveStance == MoveHold || u.Airborne || u.Sinking {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	if !uDef.DirectionalArmor {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	traits := w.unitTacticalTraits(u)
	if traits.FreeStrafe || (traits.StationaryFire && hasActiveTarget) {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	delta := threatPos.Sub(u.Pos)
	if delta.LenSq() < 1.0 {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	desiredAngle := w.preferredFrontFacingAngle(u, threatPos)
	if math.Abs(nav.WrapAngle(desiredAngle-u.Angle)) > 0.10 {
		w.phys.SetDrive(u.BodyID, 0, desiredAngle)
		return
	}
	w.phys.ClearDrive(u.BodyID)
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
	maxSafeSlope := w.gd.Physics.MaxSlopeFor(uDef.EffectiveLocomotion()) * 0.82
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
