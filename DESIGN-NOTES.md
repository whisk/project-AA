# Design Notes

## Phase 1 — Milestone 1: Foundations

### Implemented
- **`vec`**: Pure stdlib `float64` `Vec2` and `Vec3` helpers (`Clamp`, `Lerp`, `Smoothstep`, rotations, projections).
- **`data`**: Plain-struct JSON definitions embedded from `data/files/` (`physics.json`, `surfaces.json`, `obstacles.json`, `units.json`, `weapons.json`, `economy.json`, `ai.json`) plus embedded built-in maps (`phase1_main`, `phase1_tiny`; `phase1_huge` lives on disk under `data/files/maps/phase1_huge` to keep the binary lean). Validated once on load; zero game logic inside `data`.
- **`mapfmt`**: Coarse text sketch parser/writer with symmetry expansion (`none`, `mirror-x`, `mirror-y`, `rot180`) and 3-file map package reader/writer (`height.png` 16-bit grayscale, `surfaces.png` 8-bit indexed at 2-unit cells, `map.json` with RLE-encoded 2-unit sector grid).
- **`mapgen` & `cmd/mapgen`**: Deterministic seeded refiner (Phase 1 steps 1–4 and 8–9 plus Phase 1 rock formations):
  - Symmetric domain-warped level upsampling (so mirrored maps remain geometrically symmetric and cliff borders follow organic non-staircase curves).
  - Narrow separable blur across non-ramp level boundaries to guarantee continuous cliff-class slopes (`> maxSlope`).
  - Oriented smooth elliptic ramps (`/` and roads `=` crossing height levels) with harmonic interior relaxation (`halfWidth = max(0.80 * cellSize, 14.0)`) so ramps connect plateaus cleanly without seams and with XL-safe clearance.
  - Low-amplitude fBm detail noise (`h` cells amplified), water carving with sloping banks, flattened marker pads.
  - Multi-source Dijkstra Voronoi sectors seeded from flagless home HQs and capturable flags, with high traversal penalty across cliffs/water so sector borders naturally align to terrain breaks.
  - Validation computing exact boundary clearance via 2D squared Euclidean distance transform, verifying marker clearance/hazards and BFS reachability for all four size classes (`S`, `M`, `L`, `XL`), reporting issues with sketch-cell coordinates.
  - `mapgen refine` and `mapgen preview` subcommands.
- **`sim/terrain` & `sim/view.go`**:
  - Bilinear `HeightAt`, central-difference `GradientAt` / `NormalAt`, `SlopeClassAt`, `SurfaceAt`, `SectorAt`, `Raycast`.
  - Dual-layer 2-unit occluder raster (`SolidOccluder` kept separate from `CanopyOccluder` for Phase 3 forest visibility rules).
  - Marching-squares + Ramer-Douglas-Peucker cliff contour tracing producing oriented `CliffSegment`s with downhill normals (ready for Milestone 2 one-way cliff contacts).
  - Read-only `sim.View` interface and `sim.Command` struct from day one; `sim/arch_test.go` enforces forbidden import boundaries (`sim` never imports raylib/`client`/`ai`, `mapgen` never imports `sim`, physics libraries restricted to `sim/phys/`).
- **`client` & `client/render` & `cmd/rts`**:
  - Chunked 3D terrain mesh (`64x64` units per chunk, initially 2 LODs: 1u and 2u, 2D frustum culling; *extended with 4u `LOD 2` in Milestone 2B*).
  - GLSL `#version 330` core terrain shader combining height bands, screen-space `fwidth` minor/major contour lines, NW directional hillshading, precomputed cast-shadow texture, cliff crest outlines + base ambient occlusion, biome surface grain, shoreline cues, and Z-style sector tints/borders (*opaque shader water later replaced by a real underwater bed + translucent water plane in Milestone 2C*).
  - Low-poly 3D HQ, factory, and sector-flag markers (*initial baked rock batch + blob shadows later upgraded to real-time `ShadowMap` and per-entity destructible rocks in Milestone 2B/2C*).
  - Top-down orthographic north-up camera (default 90° pitch, configurable via `-pitch`), WASD/arrows, edge scrolling, cursor-anchored zoom, Retina HiDPI framebuffer picking (`FLAG_WINDOW_HIGHDPI`, unprojection at 90°, terrain raymarch for tilted pitches).
  - Mouse and trackpad input (`-input auto|mouse|trackpad`, `F6` toggle, auto-detect on fractional/horizontal scroll deltas), `F5` performance/picking overlay, and `-screenshot out.png` using `FLAG_WINDOW_HIDDEN` + `RenderTexture2D` + `ImageFlipVertical`.

### Simplifications & Engineering Decisions
- **Non-indexed GPU terrain chunks:** `buildChunkMesh` uploads non-indexed triangle VBOs with `runtime.Pinner` scoped strictly to `rl.UploadMesh`, then immediately nils Go-owned pointers on `rl.Mesh`. This avoids Go 1.24+ cgo pointer-check panics in `rl.DrawMesh`/`rl.UnloadMesh` and prevents C `free()` from touching Go heap slices.
- **Secondary shader texture binding:** The precomputed shadow/cliff-AO/water cue texture is bound via `material.GetMap(rl.MapSpecular).Texture` (`uniform sampler2D texture1`) rather than `rl.SetMaterialTexture` (which triggers Go's strict cgo pointer check on nested struct pointers in `raylib-go v0.63.0`).
- **Sector grid storage:** Stored inside `map.json` as compact run-length encoding (`sectorGridRle`) rather than adding a fourth file to the map package, keeping the exact 3-file package spec while ensuring identical sector boundaries across `mapgen` and `sim/terrain`.
- **Phase 1 maps & scale:** Updated `PLAN.md` to support up to `2048x2048` (keeping `128–256` maps for tests/sandbox and `1024–2048` for playable matches, with HPA* pulled into Milestone 3). Refined `phase1_main`, `phase1_tiny`, and `phase1_huge` with rolling hills/dells, natural stone clusters, harmonic elliptic ramps (isotropic Red-Black SOR + rim feathering centred on exact cliff boundaries), continuous per-pixel slope-rock blending, and thin vector sector-border polylines (`client/render/sectors.go`).

---

## Phase 1 — Milestone 2 (Part A): Physics Backend Spike (`cmd/physbench`)

Evaluated two pure-Go 2D physics libraries behind the `sim/phys.Backend` interface + our custom 2.5D vertical layer (`sim/phys/phys.go`):
1. **`box2d`** (`github.com/neguse/gox2d` — pure-Go Box2D v3.1.1 port, `float32` internals, MIT). Chosen over `oliverbestmann/box2d-go` to avoid pulling in `modernc.org/libc` (`ccgo`).
2. **`chipmunk`** (`github.com/jakecoffman/cp/v2` v2.4.0 — pure-Go Chipmunk2D port, native `float64` internals, MIT).

Both adapters run with `CGO_ENABLED=0` inside `sim/...` and expose zero backend types outside `sim/phys/<backend>`. Tanks, wrecks, and vehicle debris use **oriented box hulls** (`ShapeBox`) so off-centre collisions and blasts impart realistic yaw spin (dynamic boulders and stone chunks use `ShapeCircle`).

### Benchmark & Determinism Results (Apple Silicon, 2000 ticks/run, 2 substeps/tick = 4000 solver steps)

- **Sequential determinism:** 3 independent 2000-tick runs per scene -> **100% identical SHA-256 `StateHash()`** on all 6 scenes for **both** backends.
- **Parallel goroutine safety & determinism:** 8 concurrent goroutines stepping independent `chokepoint` and `bench400` worlds simultaneously for 2000 ticks -> **100% identical SHA-256 `StateHash()`** matching sequential runs on **both** backends.
  - *Implementation catch:* `gox2d` stores worlds in a package-global `var worlds [128]World` without synchronization; `sim/phys/box2d` serializes `CreateWorld`/`DestroyWorld` with a mutex (stepping distinct world slots concurrently is race-free, up to 128 simultaneous worlds). `cp/v2` allocates `*cp.Space` on the Go heap with per-space `shapeIDCounter` (unlimited simultaneous worlds, GC-managed); `sim/phys/chipmunk` serializes `NewBody` with a mutex because `cp/v2` increments a non-atomic debug `bodyCur` counter.

| Scene | Bodies | `box2d` mean / p95 / max (ms/tick) | `chipmunk` mean / p95 / max (ms/tick) | Notes |
|---|---:|---|---|---|
| `push` | 22 | `0.074` / `0.088` / `0.492` | `0.070` / `0.103` / `0.267` | 2 heavies shoving through 20 light tanks (`0.00` overlap on both) |
| `blast` | 22 | `0.040` / `0.046` / `0.203` | `0.027` / `0.032` / `0.163` | Airborne inner ring flies cleanly over outer ring |
| `cliff` | 10 | `0.038` / `0.044` / `0.222` | `0.037` / `0.044` / `0.147` | Upper tanks launch/fall off cliff; lower tanks blocked |
| `wrecks` | 11 | `0.054` / `0.067` / `0.271` | `0.042` / `0.051` / `0.211` | Heavies clear 6 wrecks blocking a canyon ramp |
| `chokepoint` | **300** | **`1.920`** / **`2.232`** / `19.31` (`ovlp 0.02`) | `2.172` / `2.745` / **`3.139`** (`ovlp 0.00`) | 150 vs 150 piled into narrow pass: 0 NaNs/explosions on both |
| `bench400` | **300 + 100 wrecks** | **`2.337`** / **`2.803`** / **`3.296`** | `3.007` / `4.412` / `25.88` | Full terrain + cliffs + rocks + blasts every 200 ticks (budget < 5–6 ms) |

### Expressiveness & Feel Comparison
- **One-way cliffs & airborne pass-over:** Clean and concise in both (~25 lines). `box2d` uses `World_SetPreSolveCallback` (requires `EnablePreSolveEvents: true` on dynamic `ShapeDef`s); `chipmunk` uses typed `NewCollisionHandler(collTypeBody, collTypeCliff)` / `(collTypeBody, collTypeBody)` `PreSolveFunc`s.
- **Visual feel:** Remarkably close across all 4 scenes (`push`, `blast`, `cliff`, `wrecks`). `box2d`'s Soft Step solver feels slightly heavier/damped when shoving dense packs; `chipmunk`'s impulse solver has slightly crisper zero-overlap separation in tight 300-unit chokepoints and slightly faster small-world step times (`0.027–0.042 ms`, nice for Phase 5 `NewRegionWorld` lookahead).

### Recommendation
- **Primary recommendation: `box2d` (`neguse/gox2d`) as default**, **while keeping `chipmunk` (`jakecoffman/cp/v2`) wired behind `-phys chipmunk`**.
  - *Why `box2d` default:* ~22% faster mean step time and tighter p95 (`2.34 ms` / `2.80 ms` vs `3.01 ms` / `4.41 ms`) on the 400-body full-map benchmark, leaving more headroom in the 5–6 ms sim tick budget for pathfinding and AI on `1024x1024`–`2048x2048` maps, plus built-in speculative CCD.
  - *Why keep `chipmunk` adapter too:* It is only ~330 lines of pure Go (`sim/phys/chipmunk/chipmunk.go`) with zero external transitive deps, uses native `float64` end-to-end with unlimited GC-managed worlds (no 128-world global pool limit), and has zero overlap in 300-body chokepoints — making it a valuable cross-check and fallback if 128+ concurrent lookahead worlds or `2048x2048` `float64` precision ever matter.


---

## Phase 1 — Milestone 2 (Part B): `sim.World`, Real-Time Shadows, Interpolation & Sandbox

### Implemented
- **Authoritative `sim.World` (`sim/world.go`, `sim/sandbox.go`, `sim/view.go`):**
  - Runs deterministically at 30 Hz (`2` physics substeps/tick) using `box2d` by default (`-phys chipmunk` supported), own SplitMix64 seeded PRNG, strictly ascending `UnitID` slice order, and SHA-256 `StateHash()`.
  - All mutations (including sandbox unit spawning, blasts, and clear) route through `sim.Command` applied deterministically at tick start.
  - **Weight, friction & 5-part progressive breakup:** Rebalanced tank masses (`light_tank` 18, `medium_tank` 38, `heavy_tank` 95, `super_heavy_tank` 380) and gravity (`30 u/s²`), and added anisotropic Coulomb dry ground friction + touchdown impact damping in `sim/phys/phys.go` so sliding tanks/wrecks bite into the ground and stop crisply instead of drifting indefinitely. Every tank is explicitly composed of 5 modular parts (`MaskHull`, `MaskTrackLeft`, `MaskTrackRight`, `MaskTurret`, `MaskGun`), each rendered as an independent cached GPU `rl.Mesh`. Destruction breaks tanks down progressively across 3 tiers: **Tier 1** (persistent scorched wreck hull + detached tumbling turret + detached track/gun) → **Tier 2** (persistent medium hull/turret/track chunks) → **Tier 3** (small non-blocking scrap shards that alone gradually shrink & disappear).
  - **60+ fps render interpolation:** every `UnitSnapshot` carries previous-tick state (`PrevPos`, `PrevZ`, `PrevAngle`, `PrevTurretAngle`, plus `PrevPitch`, `PrevRoll`, `PrevSuspZ`, `PrevSuspPitch`, `PrevSuspRoll`, `PrevScale`) snapshotted before each tick and interpolated with wrap-safe shortest-arc angles in `client/app.go`.
- **Unified GPU `rl.Mesh` & Real-Time Orthographic Shadow Map (`client/render/meshbuilder.go`, `shadow.go`, `shaders.go`, `units.go`, `terrain.go`):**
  - Replaced immediate-mode `DrawTriangle3D`/`DrawCube` unit/rock/building rendering with cached GPU VBO meshes (`MeshBuilder`, cgo-safe `runtime.Pinner`) rendered with a shared GLSL `#version 330` lit + shadowed shader.
  - Added a `2048×2048` texel-snapped directional depth FBO (`ShadowMap`) rendering closed solid casters (`HQs`, `factories`, `flags` via `TerrainRenderer`; `tanks`, `wrecks`, `rocks`, `boulders`, `debris` via `UnitRenderer`) with front-face culling (`GL_FRONT`) and 4-tap bilinear PCF filtering.
  - Terrain chunks are excluded from the dynamic depth map (static terrain self-shadowing comes cleanly from `cueTex.r`, with 3D cliff shadow ceiling height stored in `cueTex.a` so grounded units darken inside cliff shadows while airborne tanks brighten above them). This eliminates both grazing-slope shadow acne and rock/HQ Peter Panning while cutting shadow-pass triangles ~90%.
  - Tight main-camera orthographic clip planes (`rl.SetClipPlanes(5.0, 260.0)`) eliminate depth-buffer Z-fighting on tilted tank decks/turrets.
- **Interactive Sandbox & `2048×2048` Support (`cmd/rts/main.go`, `mapfmt/`, `terrain.go`):**
  - `./rts -sandbox` supports free-play spawning (`1–3` Light/Medium/Heavy, `Shift` opposite team, `T` toggle team, `X` blast at cursor, `Space/P` pause, `.` single-step, `C` clear, `R` reset) plus `-scene push|blast|cliff|wrecks|water` and `-screenshot out.png -ticks N`.
  - Extended `mapfmt` limits to `2048×2048` (cell sizes `8..64`) and added chunked terrain `LOD 2` (`4`-unit step for strategic zoom `> 720`).

---

## Phase 1 — Milestone 2 (Part C): Suspension, Directional Breakup, Destructible Rocks & Water

### Implemented
- **Vehicle Suspension & Terrain Roughness (`surfaces.json`, `units.json`, `sim/world.go`, `client/render/units.go`):**
  - Added per-surface `roughness` (`road: 0.08` .. `rubble: 1.0`) and per-unit `suspension` profiles (`stiffness`, `damping`, `travel`) so tracks stay planted on the terrain while the sprung upper chassis (`hull` + `turret` + `gun`) bounces and rocks (`SuspZ`, `SuspPitch`, `SuspRoll`).
  - Unified suspension impulses across all physical events: continuous speed × roughness chatter, sudden braking nose-dive, acceleration squat, obstacle/ramming jolts, hill/ramp crest rock, landings, and blast overpressure waves.
  - Added `UnitSnapshot.SuspensionInstability()` (ready for Milestone 4 moving-shot sway / stabilizer rules), right-click move & `B` hard-brake in `-sandbox`, and a 3-lane `-scene suspension` proving ground.
- **Distance-Dependent Outward Blast Splash & `BreakCause` (`sim/world.go`):**
  - `splashVelocity` launches detached parts, medium chunks, and scrap shards strictly along the outward ray from the external blast epicenter (with cone width tightening smoothly with distance and lighter parts splashing faster/farther than heavy hulls), plus non-overlapping sibling spawn offsets so the 2D contact solver never ejects debris backward toward an explosion.
  - Added `BreakCause` (`BreakImpact`, `BreakExternalBlast`, `BreakInternalCookOff` radial 360° hook ready for Milestone 4 ammo cook-offs) and skipped wreck-on-wreck overrun crushing so flying debris doesn't self-destruct on neighboring wreckage.
- **Destructible Fractured Rocks, Rolling Boulders & Shadow Fixes (`client/render/rocks.go`, `obstacles.json`, `sim/world.go`, `sim/phys/phys.go`):**
  - Replaced the static pyramid rock batch in `TerrainRenderer` with 3 asymmetric watertight low-poly stone meshes (sloped **crag**, cleaved **slab**, chunky **weathered boulder**) + angular stone shard, rendered per-entity via `UnitRenderer` across 3 natural mineral palettes.
  - Large map outcrops (`Scale > 2.4`) spawn as anchored destructible bodies (`HP ~ 600`, scaled by size) that shatter into 3 persistent dynamic boulders + fading gravel shards; smaller stones (`Scale <= 2.4` or sandbox hotkey `4`) spawn as dynamic boulders (`mass ~ 85`, `HP ~ 250`, `Rolling: true` isotropic rolling resistance) pushable by heavy/medium tanks, rollable down slopes/cliffs (dealing impact damage), and destructible into medium stone chunks → fading Tier-3 gravel shards (*intentional divergence from `PLAN.md`'s initial indestructible rocks/boulders*).
  - *Shadow fixes:* Tucked rock bases (`Y = -0.16`, `0.80×` width on crag/slab under a `Y = 0.19..0.32` shoulder; `0.86×` on boulder under its `Y = 0.36..0.52` belly) and switched `terrainFS` to a tiny positive bias (`+0.00018`) to eliminate front-face-culled underground-skirt PCF bright seams; clamped `objShadow = 0` when `dot(N, L) <= 0` (ramping via `smoothstep(0.0, 0.06, dot(N, L))`) in `unitLitFS` to eliminate discrete shadow-texel stair-step acne on shaded back-faces.
- **Translucent Animated Water, Depth-Based Wading/Flooding & Plunge Cushioning (`client/render/water.go`, `units.json`, `sim/phys/phys.go`, `sim/world.go`, `sim/sandbox.go`):**
  - Removed the `WaterLevel` clamp from terrain chunk meshes and vehicle ground sampling so riverbeds render at true depth with wet sandy-to-silty albedo, topped by a translucent GLSL `#version 330` water plane featuring depth-based clarity, domain-warped animated ripples, sun glints, lapping shoreline foam, and real-time directional shadows.
  - Added per-unit `wadeDepth` in `units.json` (`0.55` scout buggy, `0.75` light tank/engineer, `0.95` artillery, `1.05` medium tank, `1.45` heavy tank, `2.15` super-heavy tank): units wade across shallows (`depth <= wadeDepth`) with depth-scaled hydrodynamic drag (plus a `MaxAccel >= 18` low-gear climbing floor and wet-shoreline handling for coarse 2×2 `"water"` cells above `WaterLevel` so tanks climb banks cleanly), while over-depth water gradually stalls engine power (~0.95 s) and floods living vehicles into intact submerged wrecks resting visibly on the riverbed rather than vanishing (*intentional refinement over `PLAN.md`'s initial 3 s vanish rule*).
  - Plunging off cliffs into water cushions entry velocity, applies buoyancy-reduced sinking drag onto the riverbed, and triggers white-cyan `SplashEvent` spray plumes; explosions on/in water have damped horizontal impulse/damage and render rising water plumes + concentric wave rings (`-scene water` upgraded to a 3-lane ford / deep-channel / cliff-plunge proving ground).

---

## Phase 1 — Milestone 3: Orders, HPA* Pathfinding, Vehicle Dynamics & Proving Grounds

### Implemented
- **Structural Refactor & Typed Entities (`sim/entity.go`, `sim/breakup.go`, `sim/world.go`, `sim/orders.go`, `sim/sandbox.go`, `sim/sandbox_gauntlets.go`):**
  - Split `sim.World` cleanly by responsibility and introduced typed `EntityKind` (`KindVehicle`, `KindWreck`, `KindDebris`, `KindScrap`, `KindObstacle`) plus `PartBuilding` for static rectangular structures.
  - Split newer large proving grounds (`path_maze`, `path_huge`) into `sim/sandbox_gauntlets.go` to keep `sim/sandbox.go` well under the ~3k-line package split guideline.
- **Navigation Grid & Budgeted HPA* (`sim/terrain/nav.go`, `sim/path/astar.go`, `sim/path/hpa.go`):**
  - 2-unit `NavGrid` rasterizing exact obstacle polygons/circles, computing exact 2D Euclidean clearance per size class (`S`, `M`, `L`, `XL`), connected components (`O(1)` reachability & `NearestInComponent` goal snapping), conservative cliff margin (`maxSlope * 0.92`) with a ~4u cliff-proximity cost skirt, quadratic slope traversal penalty (`1 + 3.2*(slope/maxSlope)^2`), per-class depth wading limits, and dynamic soft-occupancy layers (wrecks, loose boulders, stationary/holding living units).
  - `HPAStar` (`path.Pathfinder`): `16×16`-cell cluster portal graph, deterministic FIFO per-tick expansion budget (`pathNodesPerTick = 2800`), fast bounded direct A* for short queries (`<= 34` cells), abstract portal search + corridor A* refinement + clearance-margined `SmoothPath` for long cross-map paths up to `2048×2048` (`~2.79 ms/op` on `1024×1024`), and local `InvalidateRect` updates whenever static rocks/buildings are destroyed or placed.
- **Vehicle Acceleration, Braking, Turn Rates & Pre-Solve Impact Speeds (`data/files/units.json`, `sim/phys/phys.go`, `sim/phys/box2d/box2d.go`):**
  - Added per-unit `accel`, `brake`, and `turnRate` in `units.json` (Light snappy, Medium balanced, Heavy weighty ~1.4 s takeoff). Separated the governed throttle ramp (`CmdSpeed` ramped by `MaxAccel`/`MaxBrake`) from full low-gear drawbar pull (`max(18.0, maxAcc*2.0) + uphillComp`) so heavy tanks feel weighty starting up while still shoving `85t` boulders and climbing steep mud/ramps reliably.
  - Captured pre-solve relative approach speeds in `sim/phys/box2d/box2d.go` (`preSolveSpeed` merged into `contacts`) because Box2D v3 post-step velocities are zeroed for inelastic impacts; fast-rolling boulders and hard rams now deal accurate impact damage while stationary boulders (`Vel < 4.5 && !Airborne`) remain safe.
- **Orders, Formations, Local Avoidance & Personal Space (`sim/orders.go`):**
  - Implemented `CmdMove`, `CmdAttackMove`, `CmdAttack` (standoff hook ready for Milestone 4 weapons), `CmdStop`, `CmdHoldPosition`, Shift-queued `OrderQueue`, control groups `0–9`, active pause (`Space`), and game speed (`[`/`]`).
  - Mixed groups form class-ordered ranks (`XL > L > M > S` front-to-back) and share one HPA* path per size class with `0.85×`/`0.45×` passable intermediate waypoint offsets.
  - Local steering combines cliff-heading guarding, uphill ramp traction retention, bounded-hysteresis repathing (`clamp(12%, 8..24u)` savings), steep-rim `highestClearanceNeighbor` stuck recovery, reverse-out-of-deep-water self-rescue, passable-flank oncoming traffic passing, **clearance-aware personal-space separation** (`~1.35u` hull cushion in open ground that smoothly relaxes to `0` inside narrow bridges/canyons), and gentle convoy tailgating speed matching.
- **Trackpad-First UX, Minimal HUD, 2D Overlays & Buildings (`client/input.go`, `client/input_darwin.go`, `client/selection.go`, `client/ui/ui.go`, `client/render/units.go`):**
  - Added a native macOS Cocoa `NSEvent` monitor (`input_darwin.go`) to capture same-frame tap-to-click pulses and Frame-0 drags that GLFW misses on MacBook trackpads; extracted pure testable selection/input logic into `chooseTeamBoxHits` and `resolveLeftButtonActions` (`client/selection_test.go`).
  - Removed the bottom unit-selection strip in favor of a clean battlefield, fixed-column non-jittering `F5` debug bar, `?` controls help overlay (keeping `F1`–`F4` free for Phase 5 AI overlays), 2D tactical corner-bracket selection rectangles, and unoccluded border-clipped translucent dashed 2D path traces.
  - Added watertight concrete rectangular `PartBuilding` meshes (recessed roof parapet, HVAC details, real-time shadows) backed by exact polygon `NavGrid` and physics footprints.
- **Test Suite Hardening & 5 Pathfinding Proving Grounds (`sim/path_gauntlet_test.go`, `sim/world_test.go`, `data/data_test.go`, `sim/path/path_test.go`):**
  - Refactored all pathfinding gauntlets onto a shared parallel `runGauntlet` harness checking pre-flight multi-class connectivity, sequential waypoint completion, 100% survival, `>= 98%` arrival health, and bit-exact 64-bit FNV-1a `worldStateHash` determinism (`-short` skips the largest `512×512`/`2048×2048` maps):
    1. **`-scene path`** (`256×256`): 6-turn mixed expedition + opposing canyon convoy + Heavy-ford vs Light-bridge class split check.
    2. **`-scene path_wild`** (`512×512`): organic rough terrain, cliffs/ramps, lakes/rivers, rocks, boulders, wrecks, and 2 opposing convoys.
    3. **`-scene path_city`** (`512×512`): 44 rectangular `PartBuilding` blocks, diagonal motorways, terraced cliffs, and urban water pools.
    4. **`-scene path_maze`** (`448×448`): `11×11` braided cliff labyrinth with narrow corridors, variable surfaces, and multi-seed center-to-deepest-corner escape (`DefaultCLISeed` = 35+ turns, zero interim waypoints).
    5. **`-scene path_huge`** (`2048×2048`): full-scale natural RTS landscape with rolling hills, 4 plateaus with ramps, sweeping river (2 bridges + 2 fords), 2 lakes, 4 outpost villages (22 buildings), rocks/boulders/wrecks, and a 4-corner cross-map tour (`SW → SE → NW → NE`).
  - Added targeted regression tests (`TestVehicleAccelerationByWeightClass`, `TestGroupMovementPersonalSpace`, `TestBoulderCrushStationaryVsFastRolling`, `TestRepathStabilityNoOscillation`, `TestDynamicRockBreachRepathing`, `TestUnreachableDestinationSettlesGracefully`, `TestDataSchemaInvariants`) and `BenchmarkWorldStep_50Units` (`~0.27 ms/tick` on M1 Pro).

### Simplifications & Notes Going Into Milestone 4
- **Group speed matching:** Deferred to Phase 2 per `PLAN.md` (fast tanks currently overtake slower cohorts cleanly on open ground while matching speed gently only when tailgating in a column).
- **Wrecks, debris & suspension hooks already ready:** Milestone 4 weapons can build directly on Milestone 2/3's 3-tier `breakApart` + `BreakInternalCookOff`, `UnitSnapshot.SuspensionInstability()`, `OrderAttackUnit`/`OrderAttackMove`, and `NavGrid` + `SolidOccluder` raycasting.

---

## Phase 1 — Milestone 4: Weapons, Long-Range Ballistics, Recoil & Zeroing-In

### Implemented
- **Isolated `sim/combat` Subsystem (`sim/combat/combat.go`, `sim/combat/combat_test.go`):**
  - Pure headless package importing only `vec` and `data` (enforced by `sim/arch_test.go` with zero sibling `sim/*` cross-imports).
  - `EffectiveRange`: data-driven high-ground bonus (`+1.5%` per unit above target, capped at `+30%` in `weapons.json`).
  - `SolveBallistic`: 3D parabolic trajectory solver (low-arc direct fire and high-arc artillery) with 3-pass iterative moving-target lead.
  - `CheckLineOfFire`: samples predicted arcs at `<= 0.5u` steps against terrain heightmap, static obstacles/buildings, and Tier-1/2 wrecks.
  - `ApplyBallisticSpread` & `ZeroInMultiplier`: speed-preserving azimuth/elevation dispersion and static bracketing curve.
  - `StepProjectile`: 60 Hz substep flight with `<= 0.45u` swept collision intervals (zero tunneling even at `155 u/s`) against terrain, water, bounds, and entity hit volumes.
- **Long-Range High-Velocity Combat, Dispersion & Static Zeroing-In (`data/files/weapons.json`, `data/files/units.json`, `sim/combat.go`, `sim/orders.go`, `sim/world.go`):**
  - Scaled weapon ranges ~2.7–3× (`light_cannon: 60`, `medium_cannon: 76`, `heavy_cannon_tank: 92`, `super_heavy_twin: 108`, `turret_gun: 88`, `static_heavy_cannon: 118`, `howitzer: 165`) and sight radii proportionally, with high-velocity tank shells (`130–155 u/s`) suited to `1024–2048` battlefields.
  - Peak-centered triangular dispersion (`spreadRad` per weapon in `weapons.json`) with moving/suspension-instability penalty (`+65%` at full speed, up to `~1.98×` while bouncing on rough terrain).
  - **Bracketing / Zeroing-In:** When both shooter and target stay within `zeroInMoveTolerance` (`4.0u`) of where the firing streak started, consecutive shots tighten dispersion by `0.62×` per shot down to `0.14×` (`100% → 62% → 38% → 24% → 15% → 14%`), resetting when either relocates `> 4.0u` or switches targets.
  - **Turret Aiming & Stability:** Independent class-scaled turret rotation (`TurretAngle`) with ballistic solve computed along the target bearing (breaking the muzzle-offset feedback oscillation at close range) and a `1.6 s` `turretHoldTimer` before smoothly recentering to hull angle.
  - **Dual-Cannon Modes (`salvo` + `salvoDelaySec`):** Supports both simultaneous strictly-parallel twin salvos (`salvoDelaySec == 0` sharing one rolled spread, e.g. `super_heavy_twin`) and staggered alternating barrels (`salvoDelaySec: 0.45s` on `heavy_cannon_tank`, independent left/right barrel aiming + independent `Recoil`/`Recoil2` animations).
  - **3-Layer Recoil & Exact Barrel-Tip Alignment:** Firing applies a physical backward Box2D impulse (`phys.World.ApplyBodyImpulse`, safe-guarded near cliff edges/deep water), boosted suspension rock (`kickRecoilSuspension`), and hydraulic gun-barrel stroke (`0.62u`/`0.95u`/`1.35u`). Muzzle flashes, gun smoke, and shells spawn at the exact rendered gun barrel tips (`2.60u` Light, `3.71u` Medium, `5.46u` Heavy, `±0.38u` twin offset).
  - **Artillery (`artillery` / `howitzer`, pulled forward into M4):** Distinct self-propelled howitzer 3D mesh (long narrow hull, front cab, rear recoil spade, open-top rear casemate, `36°`-elevated barrel with cradle-axis recoil), variable-charge `~50°` high-arc ballistic solver (soaring cleanly over hills/cliffs without hitting the camera clip plane), `FireWhenStopped`, `MinRange = 35u` with reverse-gear backoff when enemies close in, sandbox key `5`, starter squads, and `TestArtilleryHighArcOverHillMinRangeAndFireWhenStopped`.
  - **Orders & Impacts:** Nearest-enemy Phase 1 auto-targeting, `CmdAttack` (repositions if out of range or LOF-blocked), `CmdAttackMove` (pauses to engage, then resumes), and **`CmdAttackGround`** (`G` + click force-fire ground ignoring LOF). Direct hits trigger full damage + `BreakInternalCookOff` on kill, plus radial blast knockback & friendly-fire splash; destroyed `PartBuilding` obstacles shatter into rubble and update `NavGrid`/`HPAStar`.
- **Combat Visuals (`client/render/effects.go`, `client/render/units.go`, `client/selection.go`, `client/app.go`):**
  - Interpolated 3D glowing shells with velocity-scaled tracer streaks clamped to traveled distance from `StartPos` (never poking behind turrets) plus ground-projection altitude shadow dots.
  - Crisp short muzzle flashes + drifting gun smoke (`RecentShots()`), land explosion fireballs/shockwaves/rising dark smoke, independent left/right Heavy gun barrel recoil, amber-orange `G` Attack-Ground reticle/order traces, and a single-selected-unit weapon range ring of translucent red dots (terrain-draped with live high-ground `EffectiveRange` extension, plus an inner amber-red `minRange` ring for Artillery; hidden when 2+ units are selected).
- **`-scene ballistics` & Two-Layer Combat Test Suite (`sim/sandbox_gauntlets.go`, `sim/combat_test.go`, `data/data_test.go`):**
  - 3-lane `320×256` proving ground (zero scripted `onTickHook`s — North hill occlusion uses genuine `CmdAttackGround`, Center `+14u` plateau vs valley tank at `84u`, South live 7v7 mixed firefight with Artillery).
  - **Layer 1 (synthetic fixtures, immune to JSON balance edits):** `TestCombatMechanicsTurretAimRecoilFriendlyFireAndDeterminism`, `TestCombatMechanicsHillOcclusionHighGroundAndAttackGround`, `TestCombatMechanicsAccuracyMovingPenaltyAndZeroIn`, `TestCombatMechanicsDualCannonParallelAndStaggered`, `TestCombatMechanicsHighArcMinRangeAndFireWhenStopped`, and `TestCombatMechanicsAttackMoveEngagesAndResumes`.
  - **Layer 2 (universal live-roster sweeps):** `TestRosterBallisticReachabilityAndWeaponContracts` (dynamically verifies ballistic reachability and live firing/salvo/minRange/FireWhenStopped contracts for every armed unit & weapon in `units.json`/`weapons.json`) and `TestRosterAllCombatUnitsBrawlAndBallisticsSceneDeterminism`.
  - `BenchmarkWorldStep_50Units` with live 25v25 combat: `~0.43 ms/tick` on Apple M1 Pro.

### Simplifications (Phase 1 Scope)
- Per `PLAN.md`, Phase 1 uses nearest-enemy targeting with clear LOF (no overkill avoidance, target scoring, stances, or facing-armor multipliers yet — deferred to Phase 2).

---

## Phase 1 — Milestone 5: Sectors, Economy, Factories & Turrets

### Architecture & Implementation
- **Isolated `sim/capture` & `sim/econ` packages (`sim/capture/capture.go`, `sim/econ/econ.go`, verified by `TestArchitectureImports`):**
  - `sim/capture`: tracks sector ownership (`-1` neutral, `0` blue, `1` red), home sector immunity, `4u` flag capture radius, `3.0 s` uncontested capture, contested pause, progress reset on leave, and direct enemy-to-player flips.
  - `sim/econ`: deterministic flow economy (`300` start / `1000` cap, `+8/s` home / `+4/s` capturable sectors) with proportional slowdown (`ratio = min(1, available / demand)`) granted in ascending deterministic consumer ID order with clamping so stored resources never go negative.
- **Authoritative Structures, Factories & Turrets (`sim/structures.go`, `sim/world.go`, `sim/combat.go`, `sim/breakup.go`):**
  - Map HQs (`hq`, destructible, also act as factories) and sector factories (`factory`, indestructible, flip ownership and clear queue when their sector flips) spawn as real `EntityStructure` static bodies stamped into `NavGrid`.
  - Factory commands (`CmdQueueUnit`, `CmdDequeueUnit`, `CmdSetRally`, `CmdToggleRepeat`) support up to 5 queued units (`light_tank`, `medium_tank`, `heavy_tank`, `artillery`), least-busy factory dispatch when multiple factories are selected, automatic clear-spot exit spawning + rally march, and repeat looping.
  - Defence placement (`CmdBuildDefence` + shared `View.CanPlaceDefence`) enforces passable gentle ground, owned sector, outside flag no-build radius (`8u`), max 3 friendly defences per sector, and clearance from obstacles/enemies. `gun_turret` starts at `10%` HP (`UnderConstruction = true`), gains HP proportionally as flow is invested, and only aims/fires once complete; turrets retain their owner if the sector flips.
- **Client Visuals & Phase 1 Match HUD (`client/hud.go`, `client/render/terrain.go`, `client/render/units.go`, `client/selection.go`, `client/app.go`):**
  - **Adjustable Camera Pitch (`60°–80°`, default `70°`) & Tilt-Compensated Chunky Z-Style Buildings/Flags:** `physics.json` defaults to `70°` north-up orthographic view (clamped `60°–80°` with dynamic clip planes & pitch-compensated cursor zoom/pan); `V` / Top Bar `[V] 70d` button cycles `70° → 60° → 80°` and `Q`/`E` (or `PgDn`/`PgUp`) tilt smoothly. Ground-locked northward shear (`NorthShearMatrix` / `BuildingShearFactor` / `FlagShearFactor`) keeps building foundations 100% flush on terrain while preserving readable facades (`60°→60°`, `70°→65°`, `80°→70°` on HQs, Factories, Gun Turrets, and urban buildings) and tall unmistakable translucent waving/hoisting Flags across the entire tilt range.
  - **Border-Post Striped Sector Boundaries (No Terrain Tinting):** Removed sector terrain tinting so biome colors stay clean and natural. `client/render/sectors.go` builds GPU-resident even/odd alternating stripe strips (`0.44u` thin ribbon, `3.0u` border-post bands, resampled every `1.2u` to hug hills and cliffs) colored dynamically by the two adjacent sectors' owners (Blue/White, Red/White, Blue/Red on rival frontlines, muted slate/off-white on neutral borders).
  - **Gun Turret 3D Mesh:** Added `UnitGunTurret` (`chassisGunTurret`: concrete pillbox foundation pad, ring mount, rotating armored turret + autocannon barrel with recoil; rises vertically with cyan blueprint highlight while under construction).
  - **Thin Top Bar & Contextual Factory Popup:** Full-width top bar shows stored/cap bar, `+income` / `-demand` / efficiency `%` (red below 100%), sector count, match clock, `[B] Turret (200)` placement toggle, and `? Help`. Selecting friendly HQs/Factories opens a screen-clamped contextual popup alongside the structure with 2×2 unit build buttons, 5-slot clickable/right-clickable queue with progress bar, Repeat toggle, live flow draw, and cyan dashed rally line.
  - **Turret Placement Ghost & Flag Capture Overlays:** Armed turret placement previews valid (green) / invalid (red + reason) footprint and live terrain-draped `88u` weapon range dots; flags display 2D circular capture progress rings and `CONTESTED` badges.
  - **Default Phase 1 Match Map:** Embedded `phase1_huge` (`1024×1024`, 10 sectors: 2 home, 4 factory, 4 plain, mirrored) as the default `./rts` match map (keeping `phase1_main` and `phase1_tiny` for tests & fast skirmishes).
- **Tests:** `sim/capture/capture_test.go`, `sim/econ/econ_test.go`, and `sim/structures_test.go` (`TestSectorCaptureFlipsFactoryClearsQueueKeepsTurretOwner`, `TestFactoryProductionFlowSlowdownRepeatRallyAndDeterminism`, `TestTurretPlacementValidationConstructionAndFiring`).
- Pure Milestone 2 physics proving grounds (`push`, `blast`, `cliff`, `wrecks`, `water`, `suspension`) set `WorldConfig.DisableCombat = true` so their Blue/Red visual-contrast units remain isolated physics tests.

---

## Phase 1 — Milestone 6: Basic AI, Minimap & Full Match

### Architecture & Implementation
- **Swappable AI Interface (`ai/player.go`):**
  - Defined `ai.Player` (`Name`, `Team`, `Step(sim.View) []sim.Command`, `Reset(seed)`) and `ai.ScriptPlayer` (deterministic tick-scheduled command stream player for tests and future replays).
  - Strictly preserves `cmd -> client, ai -> sim` modularity (`client` never imports `ai`, receiving AI hooks via `AppConfig.OnBeforeStep` / `OnReset`; `sim/arch_test.go` enforces zero forbidden imports).
- **Scripted Baseline AI with Two-Axis Personality (`ai/basic/basic.go`, `data/files/ai.json`):**
  - Strictly deterministic (own SplitMix64 RNG seeded from match seed + team, ascending-ID slices with explicit tie-breakers, zero Go map iteration in logic, read-only `sim.View` input and `sim.Command` output).
  - Extensible orthogonal personality axes in `data/files/ai.json` (zero cheating — same economy & build rates across all profiles):
    - **Mastery (`-ai-mastery novice|standard|veteran`):** controls decision cadence (`3.5s` / `2.0s` / `1.0s`), factories queued per tick (`1` / `2` / unlimited), queue depth (`1` / `2` / `2`), turret caps (`1` / `2` / `3`), home defense radius, and unit production mix.
    - **Aggression (`-ai-aggression coward|calm|aggressive`):**
      - `coward`: `15s` opening delay, expands slowly (1 squad) only up to 50% of sectors closest to its HQ, never captures enemy sectors, and never launches offensive waves.
      - `calm`: `10s` opening delay, expands steadily (1 squad), attacks in structured waves **zone by zone** with `75s` consolidation cooldowns between pushes.
      - `aggressive`: `0s` delay, expands on 3 fronts simultaneously, and launches relentless flank/HQ waves once army value reaches `attackArmyValue` (`2000`).
  - Human matches (`./rts`) default to `novice`/`calm` and start paused with a non-blocking `[Space] Start Match` banner plus clickable top-bar Idle Factory (`.`) and Idle Army (`,` / `Shift+,`) counters; `-ai-vs-ai` defaults to `veteran`/`aggressive`.
- **Interactive Phase 1 Minimap (`client/minimap.go`, `client/app.go`, `client/hud.go`):**
  - Top-right panel below the top bar (`M` cycles `small → large → hidden`), aspect-preserving for arbitrary map dimensions.
  - Bakes static terrain elevation bands, NW hillshading, cliff outlines, and water once into a GPU texture (`<= 256px`), compositing subtle team territory tint + striped sector borders only when sector ownership changes.
  - Renders live flag pins (with capture/contested rings), HQs, factories, turrets, class-sized mobile unit dots (`S/M/L/XL`), and pitch-compensated camera viewport rectangle.
  - Supports left-click / left-drag camera panning and right-click Move / Attack-Move / Factory-Rally orders; factory popup automatically avoids covering the minimap.
- **CLI Match & Headless Runner (`cmd/rts/main.go`):**
  - Normal `./rts` matches pit Human Blue (0) against Basic AI Red (1) (`-no-ai` disables Red AI).
  - Added `-headless` and `-ai-vs-ai` flags (`./rts -headless -ai-vs-ai -seed 1 -ticks 54000`) printing winner, final tick, match clock, sector split, unit/wreck counts, average `sim_ms`/`ai_ms`, and SHA-256 `StateHash()`; `F5` telemetry overlay also reports live `Sim` and `AI` ms/tick.
- **Sim & Render Performance Optimizations (`sim/world.go`, `sim/combat.go`, `sim/orders.go`, `sim/terrain/nav.go`, `sim/path/hpa.go`, `client/app.go`, `client/render/terrain.go`, `client/render/units.go`):**
  - Added per-tick deterministic ascending-ID pointer caches (`trafficUnits`, `lofBlockers`, `hittableUnits`, `aliveTeam`) plus 2D segment/AABB pre-filtering in `solveShotToTarget` and projectile substeps (~12× faster AI-vs-AI sim; `BenchmarkWorldStep_150Units50Wrecks` on `phase1_huge` = **`3.14 ms/tick`** on Apple M1 Pro).
  - Replaced full-map connected-component BFS in `NavGrid.UpdateStaticObstacles` with mathematically exact local window BFS (`updateComponentsLocal`, falling back to full BFS only when topology splits/merges) and replaced full-graph discard in `HPAStar.InvalidateRect` with local 1–4 cluster border/intra-cluster repair (`repairDirtyClusters`), eliminating 50–150 ms hitches when rocks shatter or turrets are built/destroyed.
  - Added `O(1)` `View.HQAlive(player)` and reused `snapsPre` on non-step frames in `client/app.go`, cutting per-frame `view.Units()` allocations by ~4–8×; skipped tiny Tier-3 scrap in the directional shadow depth pass; added a graceful `maxVehicleWrecks = 220` high-water cap in `sim/world.go` so long matches never pile up 700–900+ stale wreck bodies.

### Phase 1 Acceptance Verification
- **Headless AI-vs-AI (`phase1_huge`, 6 seeds, max 54,000 ticks):** 6/6 finished decisively via HQ destruction (`Blue`: seeds 3 & 6; `Red`: seeds 1, 2, 4, 5), durations `08:15`–`21:14` (median ~15 min), average `sim_ms` `1.06–2.01 ms`, `ai_ms` `0.005–0.008 ms`.
- **Determinism:** `TestHeadlessAIvsAIDeterminism` and `TestHeadlessScriptedCommandDeterminism` verify bit-identical `StateHash()` every 100 ticks; repeated CLI run of `-headless -ai-vs-ai -seed 6` produced identical final tick (`14861`) and SHA-256 hash.
- **Tests:** `ai/basic/basic_test.go`, `sim/arch_test.go`, `BenchmarkWorldStep_150Units50Wrecks`.

---

## Phase 1 Post-Milestone: Runtime Telemetry, Anomaly Logging & Lossless Replay

### Implemented
- **Observational Sim Profiling & Anomaly Detection (`sim/events.go`, `sim/world.go`, `sim/orders.go`, `sim/structures.go`, `sim/path/hpa.go`):**
  - Added `sim.TickProfile` (`TotalUS`, `PathUS`, `PhysUS`, `CombatUS`, `EconUS`, `NavUpdates`, `Repaths`, `HPAFallbacks`, `LivingUnits`, `Wrecks`, `Projectiles`), `sim.SimEvent` (`info`/`warn`/`error`), `World.DrainEvents()`, `World.DrainAppliedCommands()`, and `World.LastTickProfile()`. Strictly excluded from sim decisions and `StateHash()`.
  - Detects unexpected runtime conditions automatically: `entity_nan`, `entity_oob`, `entity_z_anomaly`, `speed_blowup`, `projectile_nan`, `missing_phys_body`, `econ_invariant`, `unit_stuck` (4+ consecutive repath cycles), `path_unreachable`, `hpa_fallback`, and `defence_rejected`, plus sparse match events (`sector_flip`, `turret_started`, `turret_complete`, `match_end`).
- **Stdlib `telemetry` Package (`telemetry/telemetry.go`, `telemetry/telemetry_test.go`):**
  - Always-on by default in `./rts` (disable via `-no-log`, configure directory via `-log-dir`, gitignored `.rts-logs/latest.json` so the last run is always inspectable).
  - Fixed-size in-memory ring buffers (`300` sim ticks, `300` client frames) computing rolling `avg`/`p95`/`max` + culprit attribution, dedicated `anomalies` and `spikes` logs (`> 8 ms` sim, `> 5 ms` AI, `> 33.3 ms` frame), 5-second `MatchStatsPoint` history, and complete deterministic command stream.
  - Non-blocking background atomic flushes (`.tmp` → `os.Rename`) every `15 s`, synchronous flushes on normal exit, `SIGINT`/`SIGTERM` abort, and `panic` recovery (capturing full `debug.Stack()`), plus `F9` manual timestamped snapshots (`.rts-logs/snapshot-YYYYMMDD-HHMMSS.json`).
- **Upgraded `F5` Telemetry HUD & `-replay` (`client/app.go`, `cmd/rts/main.go`):**
  - `F5` cycles `Off → Compact → Detailed` showing live Sim (`path/phys/comb/econ`, `p95/max[culprit]`), Render (`shad/3D/ovl/ui`, `p95/max[culprit]`), `Heap/GC`, anomaly count, and latest anomaly.
  - `-replay .rts-logs/latest.json` deterministically restores map, seed, backend, and commands via `ai.ScriptPlayer` and verifies bit-exact `replay_hash=MATCH`.
- **First Bug Caught by Telemetry (`sim/path/hpa.go`, `sim/orders.go`):**
  - First telemetry run immediately exposed three `~300 ms` `path` freezes at ticks `0`, `540`, and `1442` from lazy initial HPA* cluster builds for classes `S`, `M`, and `L`. Added parallel `HPAStar.Prebuild()` at world init (for maps `> 64×64` nav cells), dropping `max_ms` across a 3,600-tick match from **`304.5 ms` → `5.92 ms`** (`0` spikes, `0` anomalies).

---

## Phase 1 Post-Milestone: 9-Workstream Modularization, Modernized Balance, UI & Navigation Hardening

### 1. Parallel Workstream Architecture (`STREAM-GUIDE.md`, `sim/arch_test.go`)
Decoupled the repository into **9 conflict-free workstreams** so parallel agents can work on separate branches/worktrees without colliding on shared files or breaking unrelated suites:
- **Per-Domain `data` Loaders, Map Auto-Discovery & Frozen Fixtures (`data/*.go`, `data/fixture/*.json`):** Split `data/data.go` into domain files (`physics`, `surfaces`, `obstacles`, `units`, `weapons`, `economy`, `ai`, `maps`, `testfixture`), switched to `//go:embed files` auto-discovery (`ListEmbeddedMaps()`, `ListEmbeddedSketches()`), and migrated Engine/Physics/Pathfinding tests onto `data.LoadFrozenFixture()` so live Balance JSON tuning never breaks mechanical regression tests.
- **Per-Map Scenario Rules (`mapfmt/rules.go`, `sim/rules.go`):** Added optional `rules` in `map.json` and `.txt` sketches supporting asymmetric/custom `startUnits` & `noDefaultSquad`, claimable neutral `abandonedVehicles`, multi-mode `winConditions` (`hq_destroy`, `domination`, `sector_hold`, `survive`, `eliminate_all`), and economy/roster/escalation overrides.
- **Economy & Navigation Package Boundaries (`sim/econ/production.go`, `sim/nav/`):** Consolidated buildable roster gating, escalation/cap rules, least-busy factory selection, and construction damage/stall formulas into `sim/econ`; extracted formation slot layout, route hysteresis, cliff/water guards, stuck clearance search, and local traffic/boulder/wreck passing out of `sim/orders.go` into `sim/nav`.
- **Self-Registering 3D Model Catalog & Factory Rollout (`client/render/models/*.go`, `client/model_sheet.go`, `sim/sandbox_factory.go`):** Moved all 15 3D models (including `hq`, `factory`, `sector_flag`, turrets, vehicles, `rock`, `building`, `scrap_debris`) out of `TerrainRenderer`/`UnitRenderer` into self-registering `models.Spec` files with `Icon2DSpec` driving 2D HUD silhouettes, added GPU `ModelMeshes.Unload()` VBO deduplication, headless `./rts -model-sheet` (`-model-filter`) inspection gallery, and physical/visual HQ & Factory bay-door lift (`DoorOpen`) + vehicle rollout choreography (`RolloutProgress`, `./rts -scene factory`).
- **AI Registry, Debug Overlay Contract & Tournament Runner (`ai/registry.go`, `ai/debug.go`, `client/ai_debug.go`, `cmd/tourney/`):** Added self-registering `-ai <spec>` factory catalog, raylib-free `ai.DebugProvider` primitives rendered on `F1–F4`/`F7` without AI importing `client`, and a parallel headless `cmd/tourney` runner (`-frozen-balance` supported).
- **Client Stability & Decomposition (`client/{app,telemetry_hud,help_overlay,tactical_overlays,trackpad_darwin.m}`):** Extracted HUD/overlay modules out of `client/app.go`, added zero-alloc `World.FillUnits`, polled live macOS AppKit `[NSEvent modifierFlags]` to prevent stuck GLFW Shift state, disabled raylib `ESC`-quit (`rl.SetExitKey(0)`), and guarded `StateHash()` after `World.Destroy()` on `Cmd+Q`.

### 2. Modernized Roster, Compact Tank Proportions, Economy & Combat Mechanics
- **Active 5-Unit Mobile Roster + Gun Turret (`data/files/{units,weapons,economy}.json`):**
  - Streamlined active live roster to `Scout buggy` (`scout_buggy`), `Light tank` (`light_tank`), `Battle tank` (`medium_tank`), `Assault tank` (`heavy_tank`), `Artillery` (`artillery`), plus `Gun turret` defence (`engineer`, `super_heavy_tank`, `heavy_cannon` removed from live `units.json` for now while kept in frozen fixtures & model registry).
  - **Slower build times & tighter flow economy:** `homeSectorIncome: 8/s`, `sectorIncome: 3.5/s`, `startStored: 300`, `storageCap: 1200`; build times & costs scaled (`Scout buggy` 160 / 22s, `Light tank` 360 / 40s, `Battle tank` 640 / 58s, `Artillery` 800 / 72s, `Assault tank` 1200 / 88s, `Gun turret` 300 / 25s) so sustaining 2+ active factories demands holding multiple sectors.
  - **Compact heavy chassis & mobility:** Rescaled Battle (`r=1.75`, `mass=52`, `speed=9.8`, `accel=11.5`) and Assault (`r=2.05`, `mass=95`, `speed=8.5`, `accel=9.0`) tanks in both `units.json` and `client/render/models/{medium_tank,heavy_tank}.go` (matching `barrelSpacing: 0.54` in `sim/combat.go`) so heavy armor is dense and fast rather than oversized; raised Artillery mobility (`speed=8.2`, `fireWhenStopped: true`) and boosted `howitzer` `shellSpeed` by 10% (`108 → 119`).
- **50/50 Hull + Turret Directional Armor & Small-Arms Bullets (`sim/combat/combat.go`, `sim/combat.go`, `data/{units,weapons}.go`, `client/render/effects.go`):**
  - Wired `combat.FacingArmorMultiplier` averaging `0.5 × hullArc + 0.5 × turretArc` (`front: 0.75×`, `side: 1.60×`, `rear: 2.20×`) on vehicle direct hits so both hull and turret orientation govern flanking damage.
  - Added `"armor": "soft"` (on `scout_buggy` and future robots) and `"kind": "bullet"` + `"armoredMult": 0.10` on `buggy_mg` (`11 dmg / 0.20s`, `shellSpeed: 280`): lethal against soft targets, minimal scratch against armored tanks, skips explosive land fireballs, and renders as ultra-thin high-velocity tracer needles with crisp micro-spark muzzle flashes.
- **Starter Crews, HQ Turret & Z-Style Factory Steal (`sim/rules.go`, `sim/structures.go`, `ai/basic/basic.go`):**
  - Default starter squads are `1 buggy + 1 light` (`2 buggies + 1 light` on huge maps `>= 900` units) plus **1 fully built starter Gun Turret** guarding each HQ.
  - Capturing an enemy sector factory now **preserves its active in-progress unit (`buildQueue[0]`) and `buildSpent` progress** (dropping trailing queue entries & repeat, resetting rally to the apron). Updated `ai/basic` to scout/cap with buggies, throttle extra factories under tight income, and fortify captured forward sectors with surplus income.

### 3. Tactical HUD, Docked Inspector & Flag-Capture QOL
- **2-Tier Status Bar Hierarchy & Full-Width Building Bars (`client/tactical_overlays.go`, `client/hud.go`):**
  - Standardized world-space bars: **Health** is the wider top bar (`4px`, green/yellow/orange over black); **Reload (`>= 2.0s` weapons), Construction, and Factory Progress** are thinner secondary bars (`2px`, white over black).
  - HQ and Factory bars scale with projected on-screen model width (`rect.W * 0.84` / `rect.W * 0.96`, clamped `44..180 px`), with universal `M:SS` build countdown pills visible to **every party** below HQ & sector Factory bars.
  - Removed the top-bar idle-units counter/hotkey (keeping `[.] Fac N`), dynamically sized the factory popup for 5 buildable units, added always-visible control group number badges (`1–9, 0`), and added a fixed **bottom-left hover/selection inspector dock** (zero battlefield overlap; hides enemy factory unit types while keeping countdown visible).
- **Flag-Capture QOL (`sim/capture/capture.go`, `sim/orders.go`, `data/files/economy.json`):**
  - Capture now counts hull overlap (`dist <= flagCaptureRadius + unit.Radius`) with `flagCaptureRadius: 5.0`.
  - Move / Attack-Move clicks within `capR + 3.0` of an unowned flag snap directly onto `FlagPos`, placing the closest unit of a group dead-center (`offset = 0`), and Shift-queued orders decelerate cleanly and pause inside unowned flag rings until capture finishes before continuing.

### 4. Navigation, Unwedge Recovery & Glacis Boulder Sweeping
- **Glacis Rock Sweep & Tank Crushing (`sim/world.go`, `sim/breakup.go`):** Heavy/battle tanks pushing dynamic boulders or medium stone chunks impart a lateral glacis sweep after an initial `0.30 s` weighty shove so rocks peel off the front corner instead of rolling dead-center across the map, crumble pinned/prolonged boulders laterally (`BreakImpact`), and prevent tank-swept boulders from triggering false overrun damage (`boulderApproaching`).
- **Reverse-Unwedge & Pocket Escape (`sim/orders.go`, `sim/path/hpa.go`, `sim/terrain/nav.go`, `sim/nav/steering.go`, `sim/structures.go`):**
  - Added `NavGrid.CanSqueezeBetween` + `HPAStar` isolated-pocket escape, `planUnwedgeManeuver` / `findFrontBlocker` / `isRearReverseSafe` reverse-and-bypass recovery when nose-blocked, two-tier inner/outer wreck/boulder cost skirts, boulder-aware `GuardCliffHeading` & `HighestClearanceNeighbor`, wider `CanPlaceDefence` factory apron clearance (`+4.5u`), and rally-component validation in `spawnProducedUnit`.

---

## Phase 2 (Smart Units): Tactical Behavior FSM, Stances & Leashes, Patrol, Directional Armor & Combat Maneuvering

### 1. Orders / Locomotion / Behavior Split & Smart Target Scoring
- **3-Layer Architecture (`sim/orders.go`, `sim/locomotion.go`, `sim/behavior.go`, `sim/view.go`):**
  - **`sim/orders.go`**: Command dispatch, formation slot planning, Shift-queueable multi-point Patrol loops, and order/tactical-goal lifecycle.
  - **`sim/locomotion.go`**: Single unified `driveToGoal` controller shared by strategic orders and autonomous tactical maneuvers (fast direct LOS for short `<= 26u` steps, budgeted HPA* for long/obstructed paths, `pathGoal` invalidation on goal switches so stale excursion waypoints never prematurely clear strategic orders, Moving Leash lateral weave, smooth `OrderMove` front-facing transition, and reverse-unwedge).
  - **`sim/behavior.go`**: Deterministic per-tick `SituationAwareness`, data-driven `TacticalTraits`, and explicit 10-state `UnitBehavior` FSM (`Idle`, `Transit`, `Capturing`, `Engaging`, `RepositionLOF`, `Pursuing`, `Kiting`, `Yielding`, `Returning`, `Unwedging`), included in `UnitSnapshot` and `StateHash()`.
- **Smart Target Scoring (`sim/combat/combat.go`, `sim/combat.go`):** `combat.ScoreTarget` combines effective damage, overkill avoidance (tracking `inFlightDmg` across friendly projectiles), current-target stickiness, threat DPS, and artillery splash-cluster density.

### 2. 2×3 Stances, Two Leash Types, Patrol & Mixed-Stance UI
- **Fire Stances (2):** `FireAtWill` (default) and `HoldFire` (plus `ManualFireOnly` on `UnitDef` for future manual-fire-only units, and clean unarmed support when `Weapon == ""`). Explicit `CmdAttack` overrides `HoldFire`.
- **Move Stances (3) & Data-Driven Leashes (`baseLeash: 18.0`, `X = 18u` in `data/files/units.json`):**
  - **`MoveManeuver` (default):** Idle Leash = `X` (`18u`), Moving Leash = `0`.
  - **`MoveHold`** (unified with `H` / `CmdHoldPosition`, removing duplicate `OrderHoldPosition`): Idle Leash = `0`, Moving Leash = `0`; stays strictly put except briefly yielding (`BehaviorYielding`) to let a passing friendly vehicle through, then returning to `guardPos`.
  - **`MoveRoam`:** Idle Leash = `2X` (`36u`), Moving Leash = `X` (`18u` lateral corridor weave during `OrderMove`: away from stronger/firing foes or closer to weaker foes without stepping into shorter-range enemy fire).
- **Patrol Command (`CmdPatrol` / `OrderPatrol`):** Dedicated `P` hotkey (`Space` reserved exclusively for Active Pause), Shift-queueable multi-point continuous loops (`A → B → C → A`), minimap Patrol click, cyan dashed loop overlays, and golden `MoveHold` inner selection brackets (`client/{app,selection,minimap,hud,help_overlay}.go`).
- **Mixed-Stance Inspector Pills (`client/tactical_overlays.go`):** Selecting units with differing fire or move stances renders muted gray `[F] Mixed` / `[J] Mixed` pills that unify the selection cleanly onto `FireAtWill` / `MoveManeuver` when clicked or toggled with `F`/`J`.

### 3. Situation Awareness, Standoff & Outrange Rules (`sim/behavior.go`)
- **`SituationAwareness`:** Evaluates shared team sight (`isSpottedByTeam`), recent under-attack state + attacker visibility/reachability (`weaponRange + idleLeash`), local relative combat strength (`Advantage` / `Even` / `Disadvantage` / `Overwhelming`), nearby reachable unowned flags inside Idle Leash, and blocked passing friendlies.
- **Idle Autonomous Priorities:**
  1. Polite friendly yielding across all stances (including `MoveHold`).
  2. Artillery `MinRange` retreat and evasion (`BehaviorKiting`) of unseen or out-of-reach attackers (e.g. distant artillery, even when spotted by a forward scout) within Idle Leash.
  3. Visible threats: kite within leash if unarmed/`HoldFire`/overwhelmed/non-firing artillery under attack; otherwise engage, sidestep blocked LOF, or pursue reachable targets up to Idle Leash (skipping suicidal pursuit of `StrengthOverwhelming` foes or armored structures when wielding anti-soft weapons).
  4. Capture unowned flags inside Idle Leash, then calmly return to `guardPos` via unified HPA* once excursions finish.
- **Range-Advantage Standoff & Backoff:** `preferredStandoffRange` holds strictly outside a shorter-range armed enemy's firing range yet inside our own range; `shouldBackOffToOutrange` + `stepOutrangeBackoff` reverses out of shorter-range fire while keeping frontal armor forward, skipping enemies that deal negligible damage (`armoredMult <= 0.25` vs armor, `< 8 DPS`, or `< 3%` max HP/s), are too fast (`> 1.25×` speed), or are relatively very weak (`> 2.8×` power ratio or one shot from death).

### 4. Directional Armor Refinement, Reverse Speed Cap & Vehicle Dynamics
- **Explicit Tank Directional Armor (`data/units.go`, `data/files/{units,weapons}.json`, `sim/combat/combat.go`, `sim/combat.go`):**
  - Added explicit `"directionalArmor": true` on tanks only (`light_tank`, `medium_tank`, `heavy_tank`); buggies and artillery take uniform `1.0×` damage from all sides and never hull-pivot in place.
  - Tuned directional armor multipliers to `front: 0.75×`, `side: 1.30×`, `rear: 1.75×` with arc widths **`150°` front (`±75°`), `60° + 60°` sides (`75°..135°`), `90°` rear (`±45°`)** (`frontDeg: 150`, `rearDeg: 90`).
- **Reverse Speed Cap, Tank Acceleration & Small-Arms Recoil Fix (`sim/phys/phys.go`, `data/files/units.json`, `sim/combat.go`):**
  - Enforced `MaxReverseSpeed` (`EffectiveReverseSpeed()`, default `45%` of forward `Speed`) inside `phys.World.SetDrive` so no behavior can reverse faster than reverse gear.
  - Fixed `rampCmdSpeed` so accelerating into reverse from standstill uses engine acceleration (`0.85 × maxAcc`) instead of `maxBrake`, and tuned vehicle `accel`/`brake` (`light_tank` 9.8, `medium_tank` 7.0, `artillery` 5.6, `heavy_tank` 5.2 ~`1.6 s` 0→top speed; `scout_buggy` 19.0) for weightier armored ramp-up.
  - Gated Box2D chassis firing recoil impulses on `wDef.Kind != "bullet" && wDef.BlastImpulse >= 10` so rapid-fire small-arms MGs don't propel stationary buggies backward.

### 5. Periodic Combat Maneuvering & Front-Armor Discipline (`sim/behavior.go`, `sim/locomotion.go`)
- **Blocked LOF vs. Clear-LOF Repositioning:** Blocked shots (`!ThreatHasLOF`) sidestep promptly via `findClearLOFPosition` (preferring higher ground and front-facing angles for tanks). Engaged mobile units with clear LOF (`armed`, `!StationaryFire`, `!MoveHold`, actively attacking via `FireAtWill` or explicit `OrderAttackUnit`) scan every **`1.5–2.2 s`** via `stepCombatManeuver`:
  - Evaluates positive exponential position quality `combatPositionQuality` (high ground, standoff fit, friendly uncrowding, and secondary-threat directional armor coverage) and **never chooses a worse position (`candQuality / curQuality < 0.95`)**.
  - **Equal/not-worse spot (`0.95..1.05`):** `25%` probability, `25%` speed.
  - **Good spot (`>= 1.50`):** `100%` probability, `100%` speed (linearly interpolated between `1.05` and `1.50`, always capped by `MaxSpeed` forward and `EffectiveReverseSpeed` in reverse).
  - **Front-armor discipline (`directionalArmor: true`):** `preferredFrontFacingAngle` keeps the primary attack target strictly inside the `150°` (`±75°`) front arc while using angular slack (`<= ±62°`) toward same-side secondary threats (ignoring opposite-side pincers); tanks sample only angled forward/reverse cones (never `70°..110°` broadsides), reverse on tactical LOF/kiting moves away from threats, and smoothly transition into front-facing at uncapped speed during `OrderMove`.
  - **Free 360° maneuvering (`directionalArmor: false`):** Buggies and future non-directional-armor mobile units sample the full 360° (including pure `±90°` lateral strafing), drive forward or reverse as convenient, and call `ClearDrive` instead of `pivotFrontTowardThreat` when holding between maneuvers.
- **Behavioral Contract Test Suite (`sim/behavior_test.go`):** Added 21 deterministic contract tests verifying stances, leashes, flag capture & return, `MoveHold` friendly yielding, rock-routed pursuit, unseen & scouted artillery evasion, overwhelmed kiting, `MoveRoam` corridor weave, `AttackMove`, 3-point Patrol loops, unit traits, outrange standoff & backoff filters, reverse-speed capping, tank-only directional armor, `>= 0.95` hilltop holding & multi-enemy front-armor discipline, free 360° buggy maneuvering, and bit-exact `StateHash()` determinism.

## Phase 2 (Procedural Map Generation): Direct Graph-First Watershed Generator, Hydrology, Shoreline Rendering & Isolines

### 1. Direct Native `1u` Graph-First Generator (`mapgen/{generate,zones,graph,hydrology,terrain_gen,roads,settlements,battles_flora,validate}.go`)
- **Replaced Naive `rot180` Sketch Generation:** Procedural maps now synthesize directly at native `1u` heightmap / `2u` surface resolution via a two-tier parallel candidate tournament (`MacroN` fast macro-graph layouts → `FullK` full terrain/road/fairness candidates scored on real-terrain HPA*/Dijkstra parity, strict factory half-balance & factory-kind parity, and zero validation errors; completes within 5–15 s on Apple Silicon for `large`/`huge` presets).
- **Calibrated Parameters (`GenerateParams`):** `Preset` (`small` 512×512, `medium` 1024×1024, `large` 1536×1536, `huge` 2048×1536), `ZoneCount` (3–25), `WaterAmount`, `WaterStyle` (`auto`/`rivers`/`lakes`/`mixed`), `MountainAmount`, `MountainHeight` (impassable rocky mountains above `0.55`, smooth hills below), `FeatureScale`, `TreeAmount`, `CityAmount`, `RoadAmount`, `Humidity` (`0` dry sand → `0.5` green grass → `1` marsh/swamp), `WreckAmount`, `EconomyRichness`, plus optional `FactoryCount`, `CapturableVehicles`, `ArtifactCount`. All sliders are calibrated around the `0.50` midpoint for the default `"abandoned_earth"` biome.
- **Cadastral Sectors & River Borders (`mapgen/zones.go`, `mapgen/hydrology.go`):** Hybrid H/V BSP zone partition with subtle convexity-preserving bevels (`~80%+` crisp H/V borders). Interior borders running closely parallel to a main river (`dMid <= 44u`, `d0/d1 <= 52u`) snap cleanly onto the river centerline inside the two-zone envelope (`alignRiverSectorBorders`), eliminating stranded cross-river slivers.

### 2. Elevation-First Watershed Hydrology (`mapgen/{hydrology,zones,terrain_gen}.go`)
- **Macro Relief & Piedmont Aprons:** A shared `16u` coarse elevation field (`evalCoarseMacroHeight`) combines a gentle cross-map watershed tilt, mountain massifs, and broad piedmont `foothillApron` links with navigable saddles before water routing begins.
- **Valley-Routed Rivers & Map-Size Scaling:** Primary rivers route through lowland valleys around massifs (`routeValleyPath`), resample into broad European S-bends with smoothed control vertices (no V-kinks), and scale strongly with map size (`small ~1×`, `medium ~1.7×`, `large ~2.6×`, `huge ~3.1–4×`, reaching ~`70–120u` total width on `2048×1536` maps).
- **Directed Flow, Acute Y-Confluences & Discharge Widening:** All rivers and creeks are strictly oriented upstream (`Points[0]`) → downstream (`Points[len-1]`), with zero waterway `+`/`X` crossings (`TestNoWaterwayXCrossings`). Tributary rivers and creeks use pinned acute downstream Y-approach collars (`30°–52°`), bank-anchored mouth funnel flares (`MouthInset`), smooth rounded confluence basins (`carveConfluenceFillets`), and monotonic downstream widening (`applyConfluenceWidening`). Natural river fords (`carveRiverFords`) stay well clear of hubs and confluences.
- **Meander Asymmetry, Mid-River Eyots & Detached Oxbows:** Curvature-driven cross-sections carve deeper outer cut-banks and shallower inner point-bars; wide straight reaches spawn streamlined vegetated mid-river islands (eyots), and gentle bends occasionally add detached ~140° C-shaped crescent oxbow lakes (`>= 13u` clear dry levee from the river bank).
- **Connected & Spring-Fed Lakes + Long Creeks:** Non-arid lakes naturally mix uphill inflow / downhill outlet drainage brooks (`450–980u` scaled by map size, originating off-map or at rocky/mossy springheads) with secluded underground-spring woodland pools.

### 3. Single-Bridge Road–Water Harmony (`mapgen/roads.go`)
- **Strict Lake Keepout:** Direct chords, 1-bend highway detours, A\* routing (`+300` penalty), and RDP simplification strictly avoid lake basins (`lakeNormalizedDist < 1.24`, verified by `TestNoRoadsCutAcrossLakes`).
- **Single-Bridge River Discipline:** `analyzeRiverHarmony`, `countRoadRiverCrossings`, `findSingleBendHighway`, and `routeRiverHarmoniousAStar` (targeted single-crossing river-gate A\* retry) prevent roads from crossing the same river twice across a meander loop or grazing/pinching riverbanks (`TestNoDoubleRiverCrossingsByRoads`). Bridge-span validation scales dynamically with local river half-width.
- **Causeways vs. Wet Splash Fords:** Tier-1 asphalt highways stay engineering-straight and build dry causeway embankments ("dams" until 3D bridge structures are added); Tier-2 wiggly gravel roads dip through shallow brooks (`depth <= 0.58u`) as continuous wet splash fords. Multi-road hubs receive flared turning aprons and concrete roundabout islands.

### 4. Unified Moisture, Distinct Lake/River Beaches & Flora (`mapgen/{terrain_gen,battles_flora,settlements}.go`)
- **No Procedural Mud & Strict Dry/Wet Separation:** Dropped `SurfMud` from Abandoned Earth generation; added vegetated `SurfSwamp` (ID `13` in `data/files/surfaces.json`) alongside `SurfMarsh` (ID `10`). A single coherent moisture field plus `enforceDryWetSeparation` guarantees dry `SurfSand` never borders `SurfMarsh`/`SurfSwamp`.
- **Coherent Per-Lake Shore Archetypes & River Beaches:** Each lake receives one consistent `ShoreType` (`"marsh"`, `"sand"`, or `"rock"`). At average humidity (`0.25–0.77`), multi-lake maps naturally pair distinct sandy, rocky, and swampy lakes on the same map while strictly forbidding sand+marsh mixing on any single lake (`TestDistinctLakeShoreTypesAndBeaches`). Main rivers similarly develop broad sandy beaches (especially on sunny inner point-bars) and stony cobble banks separated from wet marsh reaches by green grass; rocky beaches spawn coastal boulders and keep bushes/trees off open waterline strands.
- **Structured Towns, Enclaves & Reclaiming Vegetation:** Zones vary from empty countryside and small outposts to structured 1–8 building industrial/office compounds aligned to fronting streets and plazas (`minBuildingGap = 14.5u` for XL vehicles, concrete/asphalt aprons), plus occasional off-road hidden woodland enclaves with higher artifact/vehicle odds, tactical battle remnants near chokepoints/overlooks, destructible ruins/props/bushes, riparian gallery groves, and swamp hummock tree clustering.

### 5. Terrain Shoreline Rendering, Water Readability & Isolines (`client/render/{terrain,water}.go`, `client/{hud,help_overlay}.go`)
- **Seamless `C¹` Shoreline Albedo Blending (`client/render/terrain.go`):** Across dry ground and shallow water (`>= waterLevel - 1.45u`), `evalTerrainAlbedo` replaces hard 2×2 cell-grid `surfWater` cutoffs with a compact-support `C¹` radial kernel (`kernelR = 2.2` cells) and smooth depth fade, eliminating both dark axis-aligned 2u shoreline staircase steps and green grass/silt rims along rocky and sandy waterlines. `evalRiverbedColor` blends shallow beds to golden sand off `SurfSand`, wet slate cobble off `SurfRock`, and neutral damp river-silt off vegetated banks.
- **Shallow-Ford Water Shader (`client/render/water.go`):** Retained a single flat `WaterLevel` plane while adding organic domain-warped riffle shimmer and clearer translucency specifically across fordable depths (`0.12–0.55u`).
- **Dashed Semi-Transparent Isolines (`client/render/terrain.go`, `client/hud.go`, `cmd/rts/main.go`):** Upgraded terrain contour lines to dashed, terrain-blended semi-transparent lines with exact Euclidean screen-space thickness (`length(vec2(dFdx(relH), dFdy(relH)))`), equal thickness between major (`0.36` alpha) and minor (`0.24` alpha) lines, flat-ground suppression, and live cycling (`1x / 2x / Off`) via the `I` hotkey, top-bar pill, and `-isolines` CLI flag.
- **Property Test Suites (`mapgen/mapgen_test.go`, `client/render/terrain_test.go`):** Added `TestHydrologyAndShorelineProperties`, `TestDistinctLakeShoreTypesAndBeaches`, `TestNoDoubleRiverCrossingsByRoads`, `TestNoWaterwayXCrossings`, `TestNoRoadsCutAcrossLakes`, and `TestShorelineAlbedoContinuityProperties` verifying zero mud, exact height↔`SurfWater` parity, dry/wet separation, intact sandy/rocky waterlines, smooth single-texel shoreline albedo continuity, monotonic river widening, single-bridge routing, and bit-exact seed determinism.

---

## Phase 2 (Geomorphology Engine & 3D Bridges): Standalone `"geomorph"` FastScape Generator, 3D Destructible Bridges, Flora & Uniform CLI

### 1. Dual Independent Generators (`"geomorph"` default vs. `"classic"` frozen)
- **Strict Separation:** Kept the existing Graph-First generator frozen under `Generator = "classic"` (only mechanical dispatch and shared `GenerateParams` / `SurfGravelRoad` compatibility) while implementing `"geomorph"` completely from scratch in `mapgen/geomorph_{hydro,zones,terrain,roads,settlements,ecology,generate}.go`. Both generators share only `abandoned_earth` surface/obstacle IDs, `GenerateParams` / `RefineConfig`, `*mapfmt.MapPackage`, and `Validate(pkg, nil, cfg)` so they can be compared side-by-side (`mapgen compare` or `./rts -mapgen geomorph|classic`).
- **4u Tectonics + Priority-Flood + Implicit $\mathcal{O}(N)$ FastScape (`mapgen/geomorph_hydro.go`):**
  - Synthesizes tectonic uplift belts, cuesta scarps, differential caprock resistance, and optional `"estuary"` coastal embayments on a `4u` grid.
  - Runs Priority-Flood depression filling & drainage-receiver extraction followed by Braun–Willett $\mathcal{O}(N)$ implicit FastScape stream-power incision + hillslope sediment fill (`Erosion` controls dissection & floodplain breadth, orthogonally decoupled from post-erosion `MountainHeight` relief normalization!).
  - Extracts a 3-order dendritic stream network ($W \propto A^{0.44}$), Kinoshita floodplain meanders, contour basin lakes with 4 coherent per-lake shore identities (`sandy`, `grassy`, `swampy`, `rocky`), detached ~140° C-shaped oxbows, mid-river eyots, occasional large playable bifurcated river-trunk islands (`~65–145u` with wading fords/bridges), and braided estuary distributaries.
- **Geography-First Sectors, `1u` Catmull-Rom Terrain & Physical TWI Soils (`mapgen/geomorph_{zones,terrain}.go`):**
  - Partitions playable land via river-snapped staggered H/V BSP sectors, seats hubs on natural fluvial terraces, builds the planar road graph first, and assigns strictly distance-matched paired neutral factories via road-graph shortest-path distances (`facParity` & `flagParity` scored directly in Tier 1).
  - Upsamples `4u → 1u` via Catmull-Rom bicubic interpolation + analytical-derivative `UberFBM2D` bedrock crags (`mapgen/noise.go`) + fluvial terraces, and classifies `2u` soils using exact Topographic Wetness Index ($\text{TWI}$), sediment thickness, nonlinear `RockAmount` (`0.50` = normal temperate ~3–6% scree/talus, `0.85–1.0` = rugged karst), `Humidity <= 0.10` true arid desert mode (sand + scree + rock with narrow riparian oasis ribbons), and strict dry/wet separation.

### 2. End-to-End 3D Destructible Segmented Bridges (`mapfmt/package.go`, `sim/terrain/bridges.go`, `sim/bridges.go`, `client/render/bridges.go`)
- **Two `XL`-Passable Archetypes + Ruined Spans:** `"highway"` (`20.0u` weathered concrete box-girder viaducts, `1500 HP`/seg) and `"country"` (`16.0u` rusted steel-truss bridges, `900 HP`/seg) plus pre-collapsed ruined spans (`Destroyed: true`) with protruding rusty rebar and bare riverbed piers.
- **Dual-Height Architecture & Strict No-Underpass Rule:** `ter.RawHeightAt` / `RawNormalAt` preserve the continuous flowing riverbed underneath for `TerrainRenderer`, `WaterRenderer`, and `sectors.go`, while `ter.HeightAt` / `GradientAt` / `SurfaceIDAt` seamlessly lift physics, suspension, wading, projectiles, picking, and 3D unit rendering onto active cambered bridge decks. Lateral parapet/underpass barriers seal bridge sides in both `NavGrid` (`RefreshBridgeRegion`) and 2D physics so units never drive underneath bridges; `Ctrl+Right-Click` force-fires `CmdAttackGround` onto bridge segments, and segment collapse drops units into the river with splash FX, debris, dynamic `NavGrid`/`HPA*` invalidation, and minimap refresh (`TestBridge3DXLCrossingAndCollapsePhysics`).

### 3. New Surfaces, 6-Species Flora, Roads/Roundabouts, Hidden Enclaves & Calibrated Devastation
- **Surfaces & 3D Flora (`data/files/{surfaces,obstacles}.json`, `client/render/models/{tree,bush,reeds}.go`, `mapgen/geomorph_ecology.go`):**
  - Renamed `dirt_road` → `gravel_road` (ID `9`); added `scree` (ID `14`, cliff talus/gullies/stony beaches with `C¹` cobble shoreline blending) and `forest_floor` (ID `15`, mossy woodland loam painted beneath mature forest interiors).
  - Added 3D waterside `reeds` (3 variants: cattails, marsh sedge, bulrushes), expanded `tree` to 6 habitat-matched species via `TreeSpec.Species` (`pine`, `oak`, `cypress`, `willow`, `birch`, `snag` — dead snags skip canopy stealth, and tall trees avoid `SurfRock`/`SurfScree` while hardy bushes thrive), and added 2 arid `bush` variants (`Arid Sage`, `Desert Thorn`).
- **Roads, Roundabouts, Hidden Spots & `WreckAmount` Calibration (`mapgen/geomorph_{roads,settlements,ecology}.go`):**
  - Branch-aware `4u` A\* routing with `< 50°` acute-leg T-junction pre-merges, orthogonal `90°` town crossroads, true `XL`-passable annular asphalt ring roundabouts (`r_in = 7.5u, r_out = 23.0u`), and 1–3 off-map arterial highway stubs with derelict border checkpoints.
  - Terrain-adaptive secluded enclaves (1–3 buildings in woods, rocks, deserts, or playable river islands) with matched **50% no road / 30% gravel spur / 20% asphalt spur** access and boosted powerup/artifact priority.
  - Exact 3-point `WreckAmount` calibration: `0.0` = zero wrecks & all buildings/bridges intact; `0.5` = wrecks in ~every second zone + ~25% ruined buildings + intact bridges; `1.0` = wrecks in 100% of zones + 100% non-factory buildings ruined/foundations + 100% of bridges pre-collapsed with automatic `XL`-passable shallow gravel bypass wading fords (`depth = 0.36u`, matched to `sim/terrain/nav.go` universal wading depth in `Validate`).

### 4. Uniform 1:1 CLI Parameters, `mapgen compare` & Structured Mapgen Telemetry (`mapgen/telemetry.go`, `telemetry/telemetry.go`, `cmd/{rts,mapgen}/main.go`)
- **Uniform Naming:** `GenerateParams.BindFlags(fs, prefix)` enforces 1:1 `PascalCase` Go ↔ `-kebab-case` (`cmd/mapgen`) ↔ `-map-kebab-case` (`./rts`), plus `-mapgen <geomorph|classic>` shortcut in `./rts` (passing `-mapgen` or any `-map-*` flag without `-map <named>` automatically implies random map generation). Merged `CapturableVehicles` + `ArtifactCount` → `PowerupCount`, renamed `TreeAmount` → `Vegetation`, added `Generator`, `Erosion`, `RockAmount`, and `WaterStyle = "estuary"`.
- **Structured Telemetry & Benchmarks:** Both `"geomorph"` and `"classic"` emit `MapgenTelemetry` (per-tier/per-stage ms timings, fairness, elevation quantiles, surface `%`, bridge/roundabout/building/enclave/flora species counts) into `pkg.Meta.Parameters["mapgenTelemetry"]`, `telemetry.MapSummary.Mapgen` (`.rts-logs/latest.json`), startup logs, and `mapgen compare` side-by-side PNG + comparison tables. `medium` (`1024×1024`) completes in `~1.3–1.8 s` and `huge` (`2048×1536`) in `~3.2–6.6 s` on Apple Silicon (`TestGeomorph*` property & benchmark suite in `mapgen/geomorph_test.go`).

### 5. WIP Status & Next Iteration Targets
- **Geoformation & Hydrology:** FastScape tectonics/erosion, 3-order dendritic rivers, contour basin lakes with coherent shores, estuaries, TWI soils, and arid/rocky calibration are solid and committed as the baseline.
- **City Planning *(WIP — next pass)*:** Town street grids, block frontage coherence, plaza/compound composition, and multi-building factory clusters need dedicated urban-planning refinement so settlements read as intentional abandoned districts rather than loosely offset lots.
- **Bridges *(WIP — next pass)*:** Bridge crossing-site selection (perpendicular river crossings, span length discipline, avoiding oblique approaches), bank abutment transitions, and 3D bridge visual/structural detailing need another polish pass.

### 6. Universal `F9` Commented Snapshots & Persistent Per-Session Game Logs (`telemetry/telemetry.go`, `client/snapshot_modal.go`, `client/app.go`)
- **Persistent Session Logs:** Every `telemetry.Session` and every in-game match/sandbox restart (`ResetForNewMatch`) allocates a collision-free permanent log file `.rts-logs/session-YYYYMMDD-HHMMSS-NN.json` (while still updating `.rts-logs/latest.json` as a convenience mirror for `-replay` and tooling). `SessionMeta` records `sessionId`, `sessionFile`, and a `snapshots` index cross-linking all `F9` snapshots captured during that game.
- **Universal `F9` Commented Snapshot Modal:** Pressing `F9` in any mode (`match`, `ai-vs-ai`, `replay`, `sandbox`/`scene`, `-static`) freezes exact world/client state at that tick, captures a clean pre-modal framebuffer image (`rl.LoadImageFromScreen`) before the dialog renders, pauses simulation, isolates all gameplay hotkeys, and opens a compact comment input modal (`Enter` saves paired `snapshot-YYYYMMDD-HHMMSS-NN.{json,png}`, `Esc` cancels and restores prior pause state).
- **Rich Context & `±N`-Second Extension Seam:** Each snapshot JSON keeps full `-replay` compatibility (`SessionDump`) and attaches `SnapshotDetails` containing the user's `comment`, `screenshotFile`, `ClientSnapshotContext` (camera `x/y/zoom/pitch`, cursor terrain/surface/slope/sector/bridge pick, active overlays, selected/hovered/nearby unit digests), and `ClipWindow` (`Mode: "instant"` now; `PastSec`/`FutureSec`/`StartTick`/`EndTick`/`KeyframeFile` reserved for future past/future `±N`-second rolling clip recording).
- **Telemetry Hygiene:** `client/app.go` excludes synchronous `F9` framebuffer capture / PNG export frames from `Telemetry.RecordFrame` so diagnostic tooling I/O never injects spurious `frame_hitch` anomalies into session performance logs.

### 7. Geomorph Naturalness, Bridge Earthwork & Coplanar Mesh Refinements
- **Coplanar Parametric Highway Bridge Decks (`client/render/bridges.go`):** Partitioned sloped highway bridge deck top faces into exact coplanar quads on $z(u) = \text{lerp}(z_0, z_1, u)$ (left lane, center dashed strip, right lane) with flush `seg.HalfL` endpoints and compact foundation end-blocks, eliminating floating/shadow-casting lane dashes, inter-segment Z-fighting creases, and bulky protruding abutment walls.
- **Economic Benefit–Cost Road Network, Extensible `N`-Class `gmRoadClass` & Bridge Invariants (`mapgen/geomorph_{zones,road_econ,roads,settlements}.go`):**
  - Pre-road continuous settlement sizing (`gmZone.PlannedBuildings`, `gmZone.Demand`) runs in Stage 4 with dry-terrace setback clearance across **all** waterways (`Rivers`, `Lakes`, **and `Brooks`** `>= halfW + 26u`), so settlements/anchors are known before Stage 7 and wilderness zones (`Demand == 0`) never attract dead-end highways.
  - Replaced hardcoded 2-tier routing with an extensible `[]gmRoadClass` registry (`"highway"`, `"gravel"`, easily extended to `N` classes) and a reusable `O(1)`-reset stamped `gmRoadAStarEnv` that decouples fast geometry search (affordable passable hill slopes `1.0..4.8/u`, narrowest-crossing water weights, bridge-reuse discounts & flanking exclusion halos) from true real-world economic build costing (`17–30×` per-unit bridge costs + high fixed abutment capital costs; huge asphalt brook penalty vs. tiny gravel ford cost).
  - `planAndBuildGeomorphRoadNetwork` routes `1–2` continuous **through-battlefield** regional highways between opposing dry map-border portals, then runs greedy best-first benefit-minus-cost selection (`NetScore = Benefit(Demand, DetourSavings) - EconCost * CostWeight * eta`) — naturally yielding through-battlefield highways, town-to-town gravel links across brooks/ridges, roadless wilderness sectors, and shared bridgeheads.
  - `extractBridgesAndFordsForPath` determines bridge vs. splash ford purely from `rc.FordMaxDepth` (no arbitrary span-length downgrade cliffs), merges narrow mid-river sandbars/eyots (`< 28u`) into continuous bank-to-bank viaducts, probes full chords for off-center channels, anchors full-width dry abutments with soffit clearance (`gmApplyBridgeCorridorEarthwork`), and enforces pairwise 2D SAT `gmBridgeOBBsOverlap` + interior bridge continuity (`TestGeomorphNaturalnessAndBridgeInvariants`).
- **Coupled Fluvial Bank Profiles, Downslope Talus & Meandering Brooks (`mapgen/geomorph_{hydro,terrain}.go`):** Added slope-damped organic sinuosity (`applyBrookMeanders`) to Order-1 brooks; replaced flat-footed Smoothstep bank walls with a concave profile (`1 - (1-v)^1.65`) whose steepest slope meets the waterline; separated pre-carve `MacroSlope2u` (upland bedrock/talus) from post-carve fluvial bank classification (giving all non-marshy rivers & brooks coherent rocky/scree, sandy, or pebble waterline strands instead of bare grass abutting water); and added `enforceGeomorphDownslopeTalus` (re-verified inside `syncGeomorphWaterSurfaces`) to make grass-below-rock bank inversions impossible.
- **Continuous Canopy-Cover Forest Floor (`mapgen/geomorph_ecology.go`):** Removed per-tree `SurfForestFloor` stamping completely in favor of sharpened woodland grove clustering and a post-placement `2u` canopy-cover kernel (`paintGeomorphForestFloorFromCanopy`, flat-topped crown disc `r = 5.5..14.5u`, threshold `>= 2.45 + 0.35*noise`), guaranteeing `SurfForestFloor` forms exclusively beneath closed-canopy groves (`>= 3` overlapping living trees) with zero dark halos under lone meadow trees (`TestGeomorphNaturalnessAndBridgeInvariants`).

### 8. Data-Driven Multi-Class Geodesic Fairness (`mapgen/geomorph_geodesic.go`, `mapgen/geomorph_{zones,settlements,ecology,generate}.go`)
- **Data-Driven Multi-Class Mobility (`loadGeomorphMobilityProfiles`, `computeMultiClassGeodesicField`):** `mapgen` loads embedded `data/files/surfaces.json` + `data/files/physics.json` directly (cached via `sync.Once`) to build three live locomotion profiles — **Tracked** (`M`, `0.50` weight), **Wheeled** (`wheeled`, `0.30` weight), and **Robot** (`XS` + `EffectiveRobotMaxSlope()`, `0.20` weight) — complete with passable hillslope slowdowns (`1 + 0.45*((sl-gentle)/(max-gentle))²`), shallow wading fords, intact 3D bridges, and automatic per-class surface impassability (`speed <= 0`, e.g., future wheeled bans in marshes/swamps without touching mapgen code).
- **End-to-End Geodesic Layout & Post-Road Objective Equalization:** Replaced Euclidean HQ/factory/vehicle selection with `4u` Stage-4 geodesic Dijkstra HQ & optimal factory pairing (`matchBalancedZonePairs` + balanced BSP + zero-factory guard), added Stage 7.5 post-road multi-class geodesic evaluation & post-HQ exact factory/flag equalization (`rebalancePostRoadObjectives`, `gmFindHQPadNear`, `gmFindBalancedFactoryPadNear`, `gmFindBalancedFlagPadNear`), upgraded `placeAbandonedVehicles` to pair enclaves & neutral zones by exact geodesic travel time, split Tier-2 retry budgets between fairness (`Score < 0.90`) and hard errors/mismatches, and exposed `ReachParity` / `FlagParity` in `MapgenFairnessStats` (`TestGeomorphDataDrivenMultiClassMobilityAndFairness`).
- **200-Map Parallel Benchmark Verification (19 parameter groups across baseline, water/estuary, mountains, roads & stress extremes):** Mean fairness rose **`0.803 → 0.951`** (`p50: 0.837 → 0.965`, `p10: 0.665 → 0.932`), maps `>= 0.90` rose **`14.0% → 96.5%`**, maps `>= 0.95` rose **`1.0% → 76.5%`**, `FlagParity` rose **`0.671 → 0.941`**, `VehicleParity` rose **`0.566 → 0.852`**, `MaxFacRelDiff` dropped **`12.8% → 3.4%`** (`p50: 11.8% → 2.2%`), and 200-map wall time improved **`496.5 s → 430.9 s`** (`-13.2%`).
