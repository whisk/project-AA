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
