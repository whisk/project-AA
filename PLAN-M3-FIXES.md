# Milestone 3 Polish & Pathfinding Sub-Plan (`PLAN-M3-FIXES.md`)

> **Status: Completed** (`9b80341` .. `d994e9a`). All fixes, follow-on proving grounds (`path_wild`, `path_city`, `path_maze`, `path_huge`), vehicle dynamics, personal-space steering, and test-suite hardening have been implemented, verified, and folded into `PLAN.md` and `DESIGN-NOTES.md`.

Focused mini-plan addressing playtest feedback across trackpad selection, minimal HUD, rectangular selection & unoccluded path overlays, and cliff/slope/traffic pathfinding reliability.

---

## 1. MacBook Trackpad Selection & Instant Box-Drag
**Files:** `client/input.go`, `client/selection.go`

### Root Causes
1. **Missed single taps:** Any tiny trackpad finger drift `>= 6 px` during a tap switched from single-click picking to `applyBoxSelect`, which only checked whether a unit's **1-pixel screen center** fell inside that tiny rectangle — missing the unit unless tapped dead-center with zero finger motion.
2. **Delayed green drag rectangle:** Box-drag waited for `IsMouseButtonPressed` plus a `6` logical px (`12` Retina px) threshold before appearing, while tiny two-finger scroll deltas could pan the camera mid-touch.

### Fixes
- Track raw `LeftDown` edge transitions (`!prevLeftDown && LeftDown`) so drag tracking starts on the exact frame a touch/press begins and draws the green rectangle immediately (`>= 2 px` motion).
- Intersect the drag rectangle against each unit's **full projected screen-space bounding box** (scaled from its world radius at the current zoom) rather than a 1-pixel center point.
- For small drags (`< 10 px`) that don't catch multiple units, fall back to `pickUnitAt` at both press-start and release positions so slightly sliding single taps always select the unit on the first tap.
- Suppress trackpad two-finger scroll panning while `LeftDown` is held so box-dragging never jitters the camera.

---

## 2. Minimal HUD, Non-Jittering Debug Bar & `?` Controls Help
**Files:** `client/app.go`, `client/selection.go`, `client/ui/ui.go`

### Changes
- **Remove bottom Selection Strip:** Delete the bottom-center unit cards and command buttons completely so the battlefield stays clean.
- **Eliminate `F5` debug-bar text jitter:**
  - Throttle FPS and frame-time display updates to a smoothed `0.25 s` interval (EMA) so numbers don't flicker at 60 Hz.
  - Render each stat field (`FPS`, `Tick/Speed`, `Units/Wrecks`, `Phys/LOD`, `Cursor X/Y/Z`) at **fixed pixel column X-offsets** (with monospace digit spacing for numeric readouts) instead of one concatenated proportional-font string, so pipe separators and labels never shift horizontally when digit widths change.
  - Remove the wide bottom hotkey banner from the `F5` bar, keeping only a compact `? = Help` hint.
- **`?` Controls Help overlay:** Bind `?` (`Shift+/` or `/`) to toggle a clean centered dark reference card listing camera, selection, orders, control groups, pause/speed, and sandbox keys (`Esc` or `?` closes it; avoids `F1`–`F4`, which are reserved in `PLAN.md` for Phase 5 AI debug overlays).

---

## 3. Tactical Corner-Bracket Selection & Always-On-Top Path Traces
**Files:** `client/selection.go`, `client/app.go`

### Changes
- **Rectangular unit selection:** Replace 3D circular cylinder rings with crisp **2D screen-space tactical corner brackets** framing each selected unit's projected screen footprint (team-colored, with inner amber ticks when `Hold Position` is active).
- **Unoccluded path & waypoint lines:** Move all active movement paths, Shift-queued multi-leg lines, target markers, and order click feedback out of the depth-tested 3D pass into a **2D projected screen-space overlay pass after `EndMode3D`** (`rl.DrawLineEx` + clean geometric waypoint markers) so hills, cliffs, water, and tank hulls **never** overlap or clip order lines.

---

## 4. Cliff/Slope Navigation, Traffic Yielding, `-scene path` & Gauntlet Test
**Files:** `sim/terrain/nav.go`, `sim/path/astar.go`, `sim/orders.go`, `sim/sandbox.go`, `sim/path_gauntlet_test.go`

### Root Causes Around Cliffs, Slopes & Traffic
1. **Cliff-brink hugs & accidental cliff launches:** `NavGrid` allowed paths right up to the exact `maxSlope` cell edge, and `SmoothPath` (`HasLineOfSight`) pulled straight chords tight across curved cliff corners/ramp mouths — so a slight turn overshoot pushed tanks onto `slope > maxSlope`, triggering cliff launch/slide.
2. **Steep-slope vs. ramp blindness:** `MoveCost` ignored terrain slope, so A* treated scraping across steep `0.60` cliff cheeks the same as taking a smooth `0.22` ramp.
3. **Uphill turn throttle cut:** `steerUnit` cut target speed to `0.35×` during turns (`angDiff > 1.1`), starving uphill climbing thrust on ramps so gravity pulled turning tanks backward into oscillation.
4. **Parked units & head-on passes:** Stationary friendly units weren't represented in nav costs, and opposing friendly units meeting head-on in narrow passes had no right-hand passing deflection.

### Fixes
- **Cliff safety buffer & slope-aware costs (`sim/terrain/nav.go`):**
  - Add a conservative cliff margin (`maxSlope * 0.92` nav threshold) plus a **cliff-proximity penalty skirt** within `~4` world units of cliff cells so paths stay safely centered in valleys, plateaus, and ramp mouths.
  - Add smooth quadratic **slope traversal cost** (`1 + 3.2 * (slope / maxSlope)^2`) so A*/HPA* strongly prefers gentle ramps over steep hillsides.
  - Require extra clearance margin (`ClassRadius + 0.6` world units) in `HasLineOfSight` so `SmoothPath` never string-pulls chords tight against cliff brinks or rock corners.
- **Uphill ramp steering (`sim/orders.go`):**
  - Preserve full climbing drive speed on slopes (`slope > 0.12`) instead of throttling down on heading error, keeping steady forward traction up curved ramps and switchbacks.
- **Parked-unit avoidance & head-on passing (`sim/terrain/nav.go`, `sim/orders.go`):**
  - Stamp stationary/holding living vehicles (`OrderNone` / `OrderHoldPosition`) into the dynamic occupancy penalty layer alongside wrecks so moving units route around parked friendlies.
  - Add local right-hand passing heading deflection when two moving friendly vehicles approach head-on within `~3.5×` combined radius, plus staggered yield/repath recovery.
  - Never shortcut across separate `OrderQueue` legs — units must physically reach each queued interim waypoint in sequence before starting the next leg.
- **New `-scene path` & Automated `TestPathfindingGauntlet` (`sim/sandbox.go`, `sim/path_gauntlet_test.go`):**
  - Build `-scene path` and deterministic `TestPathfindingGauntlet` covering all 4 sub-tests:
    1. **Multi-waypoint cliff-ramp & rock slalom** (plateaus, switchback ramps, rock clusters; every unit must hit every interim waypoint in order and reach the final goal).
    2. **Head-on narrow canyon pass swap** (two squads crossing opposite ways through a narrow cliff pass without deadlocking or falling).
    3. **Stationary unit & wreck obstacle lane** (moving squad routing cleanly past parked friendly tanks and wrecks).
    4. **Mixed-size squad split** (Heavy wades shallow ford while Light automatically detours via dry ramp, both hitting interim + final waypoints).
  - Hard assertion: **100% of units must survive, visit every interim waypoint in order (tracked per tick), and settle at their final destination within the tick limit.**
