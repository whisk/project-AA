# rts-demo - build plan
 
## Goal
 
Build an RTS inspired by Z (1996) and Rusted Warfare, with BAR-style physics. The player fights one AI on one large map. Rounds last 15-25 minutes.
 
The game is built in **phases** (see Phases near the end). Phase 1 is a small playable core. Everything else in this document describes the full game, and is built in later phases.
 
## Concept
 
What the game is:
- Z-like gameplay overall: territory control, factories in sectors, fast and aggressive.
- Larger maps (128x128 to 2048x2048 world units, ~1 m per unit; small 128–256 maps are kept for tests and sandbox scenes, while playable matches target 1024–2048) and much richer terrain than Z: a detailed heightmap with plateaus, hills and cliffs, roads, rough ground, snow, sand, lava, destructible bridges, trees, rocks, boulders, ruins, walls and tank traps.
- Maps from a coarse sketch: hand-drawn, procedurally generated, or converted from existing RTS maps, refined into detailed terrain.
- Diverse units that vary greatly in size, from a buggy up to a heavy tank.
- Defensive structures.
- Land units only in the demo. Air units and tactical rockets come later.
- A very, very basic economy, plus building (defences only) and repairs.
- Smart units: good pathfinding and target selection for everyone's units, the player's included.
- A smart AI opponent (later milestones).
What the game is not:
- Not thousands of units. A few hundred on the map at most.
- No unit abilities that are too unique (StarCraft-style). Units differ through stats, size, weapons and physics.
- No base-building except defences.
- Not hundreds of unit types. About 7 units and 2 defences in the demo.
Design pillars:
- **Territory is the economy.** The map is split into sectors. Capturing a sector's flag gives you its income and any factory in it.
- **No base-building, no research.** The only things you can build are defences. Engineers also repair units and buildings and rebuild bridges.
- **One flow resource.** Income and spending are rates. When demand runs higher than income, everything slows down in proportion.
- **Physics is gameplay.** Tanks shove each other, explosions knock units around and off ledges, shells fly real arcs and hit terrain, and wrecks are physical obstacles.
- **Rich terrain.** A continuous heightmap with plateaus, ramps, cliffs, hills and valleys, plus physical obstacles: trees, rocks, boulders, ruins, walls, tank traps. High ground, cover and chokepoints matter.
- **Top-down view, low-poly 3D.** The camera looks straight down (orthographic, north-up, like Rusted Warfare), but units and terrain are simple flat-shaded 3D meshes. Lighting and shadows show height, and blasted tanks and debris tumble for real.
- **Size matters.** Four size classes (S, M, L, XL). Size decides which ramps and bridges a unit fits through, how it handles rough ground, whether it crushes trees and fences, and how hard it shoves.
- **A strong AI.** A single-player game against an opponent that wins through good decisions, not cheating.
This is a single-player game first. Multiplayer is a distant maybe, and if it comes it will be server-authoritative or need a sim rework. The sim must still be deterministic on one machine (replays, bug repro, AI self-play, combat lookahead) and kept separate from rendering from day one.
 
## Decisions
 
- **Language and rendering:** Go (1.24+) with raylib-go (`github.com/gen2brain/raylib-go/raylib`, raylib 5.5). Stdlib only beyond that, unless a dependency clearly pays for itself.
- **Platforms:** macOS on Apple Silicon is the primary target. Linux and Windows are nice to have. No browser build. Use raylib-go in cgo mode (needs Xcode Command Line Tools on the Mac). Enable `FLAG_WINDOW_HIGHDPI`, and convert mouse coordinates to framebuffer coordinates for picking on Retina screens. Write shaders as GLSL `#version 330` core, because macOS caps OpenGL at 4.1.
- **Hybrid physics.** A third-party 2D physics library handles the horizontal plane: collision detection, the contact solver, broadphase, mass and friction. A thin custom **vertical layer** handles height: terrain, slopes, cliffs, airborne bodies, falling and the vertical part of blasts. The library is hidden behind our own `sim/phys` interface, so it can be swapped (see Physics).
- **Modular by design.** Every subsystem is its own package with a small interface, and the pieces that are likely to change sit behind interfaces with swappable implementations (see Modularity).
- **The sim is headless and deterministic on one machine.** Package `sim` must not import raylib. It uses `float64` and a small vector package (a physics backend behind `sim/phys/<backend>` may use `float32` internally if deterministic). Determinism means the same binary on the same machine, given the same seed and commands, produces the same result bit for bit. Cross-machine determinism is not required. Rules: an own seeded RNG; never iterate over Go maps in logic; process entities and collision pairs in stable ID order; no goroutines inside a sim step; no wall-clock time anywhere in the sim.
- **Worlds are cheap to build and clone.** `World.Clone()` deep-copies the dynamic state and shares immutable data (terrain, unit definitions) by pointer. Physics backends can't snapshot themselves, so cloning rebuilds the backend world from our own body state (shapes, positions, angles, velocities). A clone doesn't carry cached contacts, so its future can differ slightly from the original's. That's fine for lookahead; replays always run from the start. `NewRegionWorld(terrain, bodies, center, radius)` builds a small world from a given list of bodies. The AI's combat lookahead builds these from its belief state.
- **Gameplay physics vs cosmetic effects.** Anything that has a physical body or progressive breakup (unit bodies, 3-tier modular wrecks/turrets/chunks/fading shards, rocks, boulders, projectiles, blasts) lives deterministically in `sim`. Purely visual effects (sparks, smoke, dust, track marks, water ripples, camera shake) live in `client`, are not deterministic, and never feed back into `sim`.
- **Commands are the only way to change the world.** Player input and the AI both produce `Command` values (`{Tick, Player, Kind, UnitIDs, Target, Arg}`), applied at the start of a tick. This is the seam for replays, the AI's action cap, and any future networking.
- **Fixed tick:** the sim runs at 30 ticks/s with 2 physics substeps per tick. Rendering runs at 60+ fps and interpolates between the last two ticks.
- **Data-driven:** unit, weapon, physics, economy and AI numbers live in JSON under `data/files/` (embedded by package `data`). Balancing and AI tuning never need a code change.
- **No external art.** Units, buildings and props are built in code from primitives (boxes, wedges, cylinders), flat-shaded, with team colors. That means no asset pipeline.
## Layout
 
```
cmd/rts/            main, flags (-seed, -map, -mapgen, -map-*, -scene, -sandbox, -static, -phys, -input, -screenshot, -ticks, -headless, -ai-vs-ai, -difficulty)
cmd/tourney/        headless AI-vs-AI tournaments for tuning
cmd/mapgen/         generate, compare, refine, import, coarsen and preview maps
cmd/physbench/      the milestone 2 physics spike and benchmarks
vec/                small float64 vector helpers
data/               embedding, loading and validating data/files/ (defs only, no logic)
mapfmt/             map package and sketch formats: read/write
mapgen/             procedural layout, sketch refiner, importers, validation
sim/                World, tick loop, Commands, entity storage, events, stats; wires the subsystems together
sim/terrain/        heightmap, surfaces, bridges, occluder raster, clearance map
sim/obstacles/      rocks, boulders, ruins, walls, tank traps, trees
sim/phys/           the Physics interface + vertical layer
sim/phys/box2d/     backend: a Box2D v3 Go port
sim/phys/chipmunk/  backend: jakecoffman/cp
sim/path/           Pathfinder interface + HPA* / budgeted A* implementation
sim/combat/         weapons, projectiles, blasts, damage, target scoring
sim/econ/           flow economy, factories, production, escalation
sim/capture/        sectors, flags, abandoned vehicles, win conditions
sim/fog/            visibility grids and line of sight
ai/                 Player interface, shared analysis, belief state
ai/basic/           the scripted baseline AI
ai/strong/          strategy, operations, tactics, lookahead, adaptation
client/             app loop, screens, input -> Commands, camera, picking
client/render/      terrain, units, effects, overlays (raylib)
client/ui/          the immediate-mode UI toolkit and HUD widgets
data/files/         units.json, weapons.json, surfaces.json, obstacles.json, physics.json, economy.json, ai.json, maps/
```
 
## Modularity
 
- **Dependency direction:** `cmd` -> `client`, `ai` -> `sim` -> `sim/*` subsystems -> `vec`, `data`, `mapfmt`. `mapgen` depends on `mapfmt` and `vec`, never on `sim`. Subsystems don't import each other; `sim` wires them together and passes in what each one needs (narrow interfaces or plain data). No import cycles. A test enforces the forbidden imports: `sim` must not import raylib, `client` or `ai`; `ai` must not import `client`; nothing outside `sim/phys/<backend>` imports a physics library.
- **Swappable implementations behind interfaces:**
  - `phys.Physics`: the physics backend (Box2D or Chipmunk now; our own solver later if ever needed)
  - `path.Pathfinder`: A* now; flow fields or hierarchical pathfinding later
  - `ai.Player`: basic and strong AI, plus a "replay" player that feeds recorded commands
  - layout sources in `mapgen`: procedural, hand-made sketch, imported heightmap; all produce a sketch for the same refiner
  - The client only reads sim state through a read-only `sim.View` and writes through Commands, so the renderer can be replaced without touching the sim.
- **Each package has its own tests.** Subsystems can be tested without a window and mostly without a full World (feed them small fixtures).
- **Data definitions are plain structs** in `data`, loaded and validated once and shared read-only. Logic never lives in `data`.
- When a package grows past about 3k lines or picks up a second responsibility, split it and note why in `DESIGN-NOTES.md`.
## Terrain
 
- **Variable map size:** any width and height from 128 to 2048 units (1 unit is roughly 1 m), non-square allowed. Small sizes (128–256) are used for unit tests and sandbox scenes; playable match maps target 1024–2048. Everything that depends on map size (heightmap, grids, fog, minimap, camera bounds, sector count) is derived from the map. Nothing assumes a fixed size.
- **Continuous heightmap** as the source of truth: 1 sample per unit, stored as `float32`, height range about 0-60 units. Height is bilinearly interpolated, and the normal comes from the gradient. There are no fixed levels. Plateaus, terraces, hills, valleys and gentle or steep slopes all come from the heightmap itself.
- **Slope classes** come from the gradient, with thresholds in `physics.json`:
  - **gentle:** full speed
  - **steep:** drivable but slow; uphill speed falls with slope, through the gravity force
  - **cliff:** above `maxSlope`, impassable when driving up; you can still fall or be pushed off
- **Surface layer:** a grid of surface types at 2-unit cells: ground (the biome's base), road, gravel_road, mud (hand-authored sketches/biomes; omitted on procedural `abandoned_earth`), marsh, swamp, sand, snow, rock (bare stone on steep slopes & rocky beaches), scree (cliff talus, dry gullies & stony shorelines), forest_floor (mossy woodland loam), rubble, concrete, scorched, water, and lava.
- **Biomes** (`abandoned_earth` default, plus temperate, desert, arctic, volcanic, Z-style) set the palette, base surface, and generator/refiner profiles.
- **Surfaces** are defined in `data/files/surfaces.json`. Each one has a speed multiplier per size class, ground friction (low friction means longer slides after pushes and blasts), surface roughness (driving chassis suspension bobbing), damage per second, a passability flag, and render colours. Starting values:
  - **Road:** x1.3 speed for all classes, smooth (`roughness` 0.08).
  - **Mud:** x0.6 for S/M, x0.5 for L/XL.
  - **Sand:** x0.75. Wheeled units suffer more (x0.6).
  - **Snow:** x0.8, and friction 0.5 of normal, so knocked-back units slide further.
  - **Rubble:** x0.7, high roughness (1.0), left behind by destroyed ruins and walls.
  - **Water:** depth-based (`WaterLevel - bedHeight` vs each unit's `wadeDepth` in `units.json`). Units can wade across shallow water/fords (`depth <= wadeDepth`) with hydrodynamic drag; over-depth water floods the engine over ~3 s, stalling the unit into an intact submerged wreck resting on the riverbed. Plunging into water cushions fall speed, and water blasts throw up spray plumes with damped impulse.
  - **Lava:** impassable for pathfinding. A body that ends up in it (pushed, blasted, falling off a bridge) takes 300 HP/s, and no wreck is left. Lava glows.
- **Bridges:** each bridge is a chain of destructible 3D segments (`highway` 20u concrete viaducts and `country` 16u steel-truss bridges, both `XL`-passable, plus pre-collapsed ruined spans), every segment with HP and continuous flowing water underneath. Units cannot pass underneath bridges (lateral parapet/underpass sealing in `NavGrid` and physics).
  - A destroyed segment drops: the cells under it become the water, lava or gap below, and bodies on it fall (physics) while `NavGrid`/`HPA*` and the minimap refresh locally.
  - Engineers rebuild a segment, drawing flow (cost per segment in `economy.json`).
  - Bridge width decides which size classes can cross: narrow (5.5 units, S/M only) and wide (14–20 units, all classes up to XL), enforced both physically and as an explicit size-class filter on bridge cells.
- **Occluder raster:** a grid at 2-unit cells storing solid occluder height (terrain height plus rock formations, ruins and walls) separately from tree-canopy height (`+6` to `+14` units). Line-of-sight checks (fog, targeting) march over this raster: solid occluders block rays immediately, while canopy cells accumulate forest traversal distance so units inside or at a forest edge can see out without treating adjacent trees as solid walls. Updated locally when an obstacle is destroyed or a tree falls.
- **Passability:** for pathfinding, a navigation grid at 2-unit cells with a **clearance map**: for each cell, the distance from the cell centre to the boundary of the nearest impassable cell or obstacle (cliff slope, water deeper than the class `wadeDepth`, lava, static obstacles, destroyed bridge segments), rather than centre-to-centre distance. A size class can use a cell only if the clearance is at least its radius. Trees count as passable for L/XL (they crush them) and as a high-cost blocker for S/M. The grid also maintains **connected-component IDs per size class** so unreachable goals fail or snap to the nearest reachable cell in `O(1)`, and pathfinding uses a **deterministic FIFO per-tick search budget** (ordered by request ID) so burst repathing on 1024x1024–2048x2048 maps stays within the tick budget. Clearance and components are rebuilt locally when the terrain changes (a bridge falls or is rebuilt, trees are flattened, an obstacle is destroyed, a building appears), and affected units repath.
- **Rendering, and how height reads from straight above.** Vertical cliff faces are invisible from directly overhead, so height has to come from other cues:
  - **Height bands & isolines:** subtle colour bands every N units of height, plus dashed, semi-transparent, uniform-thickness terrain-blended isolines with live `I` / HUD cycling (`1x` / `2x` / `Off`, `-isolines`).
  - **Hillshading:** a low directional light from the north-west lights up slopes and hills.
  - **Cliff edges:** a dark outline along the top of every cliff-class slope, plus a darkened band (fake ambient occlusion) at its base.
  - **Cast shadows:** a shadow texture precomputed at load by marching the heightmap toward the light, updated locally when terrain changes.
  - Surface colours and textures per biome with `C¹` compact-kernel shoreline blending (smooth dry-to-submerged transitions on sandy, rocky, and marshy beaches), plus translucent water (with shallow-ford riffles) and emissive lava planes.
  - **Terrain mesh in chunks** (e.g. 64x64 units) with frustum culling and coarser levels of detail when zoomed out, since a 2048x2048 map has four million height samples.
- Sector ownership is shown as a team-colour tint on the terrain, Z-style, with border lines.
## Obstacles
 
Obstacles are map objects with a type, position, rotation, scale and shape (convex polygons, or a few convex pieces for complex shapes). Each one is a body in the physics backend, plus a height used for shells and line of sight. Types are defined in `data/files/obstacles.json`.
 
- **Rock formations:** large static outcrops (`Scale > 2.4`), from a 3-unit rock to a 40-unit ridge. They block movement, direct-fire shells and vision, have high HP, and shatter under heavy blasts into dynamic boulders and fading stone gravel.
- **Boulders:** loose heavy rocks (mass 40-200) that are dynamic bodies with rolling resistance. L/XL tanks (and M tanks slowly) can shove them, blasts roll and push them, they can block a ramp or roll off a cliff onto units below (dealing impact damage), and heavy blasts fracture them into medium stone chunks and gravel shards.
- **Ruins and buildings:** static polygons with HP. They block movement, shells and vision. When destroyed they collapse: the body is removed, the area becomes rubble surface, and cosmetic debris flies. They give cover to units behind them.
- **Walls and fences:** chains of short static segments with HP.
  - **Fences** are low: shells and vision pass over them, and L/XL tanks crush them on contact.
  - **Walls** are high: they block shells and vision. Only XL tanks crush them; others have to shoot through.
- **Tank traps** (dragon's teeth, hedgehogs): small static bodies with HP. They block all vehicles but are low, so shells and vision pass over them. Destructible by fire. Big blasts can scatter hedgehogs.
- **Trees:** individual trees, each a small static body (trunk radius 0.4-1.0) with a canopy height (6-14 units) and low HP. Trees are placed in clusters (forests) and alone.
  - **Movement:** S/M units are blocked by trunks and have to path between them; dense forest is effectively impassable to them except on paths and clearings. L/XL units knock trees over on contact, with a small slowdown per tree.
  - **Combat:** direct-fire shells that fly low hit trunks, so forest edges give real cover. High-arc artillery shells pass through the canopy and hit the ground.
  - **Blasts** knock down trees within a radius that depends on blast strength.
  - **Vision:** the canopy blocks line of sight through the occluder raster's canopy layer once a ray has traversed more than 10 units of canopy, so units inside a forest are visible to enemies only within 10 units while units near a forest edge can still see out.
  - A fallen tree leaves a cosmetic trunk and a stump. Its cell stops blocking vision and becomes passable for every class, so heavy tanks literally open lanes through forests. All of this is sim state, so it's deterministic.
  - Rendering: low-poly trees with instanced drawing (thousands per map), a slight sway, and a fall animation.
- **Projectile heights:** a shell hits an obstacle only if its height at that point is below the obstacle's top. Low shells hit fences, tank traps, trunks and walls; arcing shells clear them.
- **Size-class rules** for crushing (fences, trees, walls) and pushing (boulders, wrecks) live in `obstacles.json`, so they're easy to tune.
## Physics (sim)
 
`sim` and the `phys.Physics` interface use `float64` (a backend inside `sim/phys/<backend>` may use `float32` internally if it passes the determinism and stability gates), and everything must be deterministic on one machine.
 
**Architecture.** `sim/phys` exposes a `Physics` interface that the rest of the sim uses: add/remove bodies, set drive forces, apply impulses, step, query positions/velocities/contacts, overlap and ray queries in the plane. Behind it:
- A **2D backend** (a third-party library, wrapped in `sim/phys/<backend>`) simulates the horizontal plane: bodies, shapes, contacts, friction, mass, continuous collision for fast movers.
- The **vertical layer** (our code, in `sim/phys`) tracks each body's height, vertical velocity and `Grounded`/`Airborne` state, applies terrain and slope effects as extra 2D forces, and decides which contacts are allowed, through the backend's contact filter or pre-solve callback.
- Nothing outside `sim/phys/<backend>` imports the library. Backend-specific types never leak through the interface.
**Choosing the backend (start of milestone 2).** Before the rest of milestone 2, do a short spike in `cmd/physbench`: implement the `push`, `blast`, `cliff` and `wrecks` scenes on two backends, a Box2D v3 Go port (prefer pure-Go `github.com/neguse/gox2d`; note `github.com/oliverbestmann/box2d-go` pulls in `modernc.org/libc` via `ccgo`) and Chipmunk (`github.com/jakecoffman/cp/v2`). Compare them on:
- **determinism:** identical state hashes over 3 runs of 2000 ticks each (a hard requirement; disqualifies a backend if it fails, e.g. through Go map iteration order inside the library)
- **parallel safety and determinism:** stepping multiple independent worlds concurrently in goroutines produces state hashes identical to sequential runs (required for Phase 5 parallel lookahead rollouts; disqualifies backends with shared package-level state)
- stability with 300 bodies piled into a chokepoint
- step time with 300 bodies plus 100 wrecks
- how easily one-way cliffs and airborne filtering can be expressed
- feel (record GIF-like screenshot sequences for the user)
Write up the results in `DESIGN-NOTES.md`, recommend one, and wait for the user's choice. Keep the losing backend's adapter only if it's cheap to maintain; the interface must not depend on either.
 
**Bodies.** Every unit, wreck, building and rock is a body with: a 2D shape (circle for most units, rocks and buildings; an oriented box for tanks if the backend handles it well, so off-centre hits spin them), mass, friction and restitution in the backend, plus height above ground, vertical velocity, body height (for the vertical overlap check) and state in the vertical layer. Buildings and rocks are static.
 
**Each substep:**
1. **Drive.** A grounded unit ramps its commanded speed toward the target velocity using per-unit `accel` and `brake` rates (`units.json`), applies a drive force with full low-gear drawbar pull (so heavy tanks accelerate weightily while still pushing boulders and climbing slopes), and applies a turning torque limited by `turnRate` toward its desired heading. Drive is a force, not a velocity override, so pushes and blasts actually move units.
2. **Slopes and surfaces.** The vertical layer adds the downhill component of gravity as a 2D force (units slow down uphill, slide on slopes above `maxSlope`), scales drive by the surface's speed multiplier for the size class, sets friction from the surface, and applies surface damage (lava) and sinking (water).
3. **Backend step** in the plane. The contact filter allows a contact between two bodies only if their vertical extents overlap, so airborne units fly over others and land on whatever is below.
4. **Vertical update.** Airborne bodies fall under gravity and land when they reach the ground (fall damage above an impact-speed threshold). A grounded body whose ground drops away faster than `stepHeight` (driven or pushed off a ledge) becomes airborne.
5. **Cliffs** are oriented static edge segments in the backend (with a normal pointing downhill), traced at load from the cliff-class slopes of the heightmap (contour tracing plus polyline simplification), and retraced locally if the terrain changes. In the contact filter, a cliff segment only blocks bodies on the low side trying to move into the cliff (`z + stepHeight < cliff top` and relative motion opposing the downhill normal), and ignores `Airborne` bodies moving downhill, so units above can drive or get blasted cleanly off the brink without snagging or getting ejected mid-fall as their height drops.
6. **Contact effects** read from the backend's contact events: ramming above a relative-speed threshold damages both bodies. When a unit at least 4x heavier runs into another one, it deals overrun damage to the lighter one each substep they're in contact, so XL units can grind down S units.
**Explosions.** Every body within the blast radius gets a radial impulse with linear falloff. The direction runs from the blast centre to the body centre, plus a configurable upward component. Velocity change is impulse / mass, so a light tank can be lifted (becoming airborne) and thrown, while a heavy tank barely rocks. Off-centre impulses spin box-shaped bodies through the backend; circle-shaped bodies get a small yaw kick from the sim RNG instead. Damage falls off with distance. Blasts don't pass through terrain: skip any body when the line from the blast centre to the body is blocked by terrain.
 
**Projectiles.** Point particles with gravity. In each substep, the segment travelled is tested against the heightmap (sampled at no more than half a heightmap cell), against any shell-blocking obstacle whose top exceeds the shell's height at that point, and against body cylinders (units, buildings, wrecks). A hit explodes. Water hits splash with reduced effect.
- **Direct fire** (tanks, turrets): high-velocity shells (`130–155 u/s`) over long battlefield ranges (`46–118 u`) with a subtle ballistic drop and simple moving-target lead. Shots have real data-driven angular dispersion (`spreadRad` in `weapons.json`, higher while moving or bouncing on rough suspension) and can miss; when both shooter and target stay within `zeroInMoveTolerance` (`4 u`), consecutive shots bracket/zero-in (`0.62x` per shot down to `0.14x`). Firing applies physical backward chassis recoil, suspension rock, and hydraulic barrel stroke. Multi-barrel weapons support both strictly parallel simultaneous salvos (`salvoDelaySec: 0`) and staggered alternating barrels (`salvoDelaySec > 0`, e.g. `0.45 s` on `heavy_tank`).
- **Artillery:** a slow shell on a high arc, aimed at a ground point.
- **Line of fire:** before firing, trace the predicted arc against terrain and any shell-blocking obstacles or static/wreck bodies whose top exceeds the arc at that point. If it's blocked, don't fire. Units that are ordered to attack reposition.
- **High ground:** weapon range gets +X% per height unit above the target, capped, set in `weapons.json`.
- **Facing armour:** damage to tanks is multiplied by the angle of the hit relative to the hull's heading: front x1.0, side x1.25, rear x1.5 (configurable). For direct hits, the angle comes from the projectile's direction; for splash damage, from the direction to the blast centre. Buildings have no facing.
**Friendly fire.** Blasts damage and push every body, own units included. The AI has to account for this when placing artillery fire.
 
**Map edges** are solid walls for bodies. Projectiles that leave the map are removed.
 
**Wrecks & progressive breakup.** Vehicles have 5 modular parts (hull, left/right tracks, turret, gun) and damped spring suspension (`units.json`). When a unit dies, it breaks progressively across 3 tiers in `sim`: Tier 1 leaves a persistent wreck hull (`80%` mass, high friction) while popping off the turret/track as physical debris; Tier 2 shatters wrecks/parts into medium chunks; Tier 3 breaks medium chunks into small non-blocking scrap shards that gradually shrink and disappear. Wrecks can be pushed, block movement (S/M detour around them; L/XL push through) and shells, and take blast/impact damage.
 
## Units and buildings (starting numbers, tunable)
 
**Size classes.** S (radius up to 1.5), M (up to 2.2), L (up to 3.2) and XL (up to 6). The class decides clearance for pathfinding, surface speed multipliers, and crushing of trees and fences (L/XL) and walls (XL). A unit is also visible from further away the bigger it is: an enemy is spotted if it's within sight + 2 x its radius.
 
| | Class | Cost | Build s | HP | Mass | Radius | Speed u/s | Range | Sight | Damage / reload | Unlock | Notes |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Scout buggy | S | 40 | 5 | 70 | 10 | 1.2 | 12 | 46 | 115 | 6 / 0.3 s | 0:00 | wheeled: fast on roads, worse on sand and mud |
| Light tank | S | 60 | 6 | 100 | 18 | 1.5 | 9 | 60 | 100 | 10 / 0.6 s | 0:00 | small blast, low impulse |
| Engineer | S | 80 | 8 | 150 | 18 | 1.5 | 7 | - | 65 | - | 0:00 | builds defences, repairs, rebuilds bridges |
| Medium tank | M | 150 | 12 | 320 | 38 | 2.0 | 6 | 76 | 90 | 35 / 1.5 s | 0:00 | main unit |
| Artillery | M | 240 | 16 | 160 | 42 | 2.2 | 4 | 165 (min 35) | 55 | 70 / 4 s | 5:00 | blast radius 4, high arc, fires only when stopped, needs others to spot |
| Heavy tank | L | 320 | 22 | 900 | 95 | 3.0 | 4 | 92 | 102 | 2 x 48 (0.45 s stagger) / 3 s | 3:00 | staggered twin cannons, big impulse, shoves M and S units |
| Gun turret | M | 200 | 15 | 700 | static | 2.0 | - | 88 | 100 | 30 / 1.2 s | 0:00 | defence, only in sectors you own |
| HQ | - | - | - | 3000 | static | 6.0 | - | - | 90 | - | - | also works as a factory |
 
**Escalation.** There's no research. Instead, each unit type unlocks at a fixed match time (the Unlock column, in `units.json`). Rounds start fast and light and get heavier as they go. Locked units show in the factory panel with a countdown.
 
- Hulls turn toward their movement direction. Turrets rotate toward targets on their own and fire while moving (except artillery).
- No special abilities. Units differ only through stats, size, weapons and physics.
## Smart units
 
These behaviours live in `sim` and apply to every unit, the player's included. The AI player builds on top of them; it doesn't replace them.
 
**Target selection.** Each armed unit scores the visible enemies in range that it has a line of fire to, and picks the best one. The score takes into account:
- damage it can deal, including the facing-armour bonus (rear and side shots score higher)
- how close the target is to dying
- how much threat the target poses to this unit
- a counter bonus from `weapons.json` (for example, artillery prefers clumps and static targets, heavy guns prefer L/XL)
It also **avoids overkill:** the sim tracks damage already in flight toward each target, and units stop picking targets that are already going to die. Targets are re-scored every 0.5 s, with a stickiness bonus for the current target so turrets don't flip back and forth. A player's focus-fire order overrides all of this.
 
**Friendly-fire check.** A splash weapon holds fire if its predicted impact would catch own units in the blast radius, unless the stance is aggressive.
 
**Stances** (per unit, set from the HUD or with hotkeys):
- **Fire:** fire at will (default), return fire, or hold fire.
- **Movement:** hold position, defensive (the default: chase within a 15-unit leash, then return), or aggressive (pursue).
**Line of fire.** A unit that has a target in range but no clear shot repositions within its leash, toward higher ground first.
 
**Artillery** backs off to stay outside its minimum range.
 
**Group movement.**
- A group moves at the speed of its slowest member, unless the player orders "move at full speed" (Alt+right-click).
- Formations keep the larger units at the front.
- At chokepoints, units queue instead of jamming. Units can briefly yield to one another, and blocked units wait, then repath.
**Size-aware routing.**
- Each unit paths on the clearance map for its size class. A mixed group splits its route where needed and joins up again at the destination.
- L/XL units can push through wrecks lighter than themselves. Smaller units route around them.
## Game rules
 
**Capture.** Home sectors have no flag and cannot be captured (they belong permanently to their HQ's player). Every other sector has a flag with a small no-build radius around it. Any unit whose hull overlaps the capture ring (`5.0 u` radius + `unit.Radius`, with click-snap and Shift-queue pause-until-captured) captures it in 3 s while no enemy is within that radius. A contested capture pauses, and leaving resets progress. Enemy flags flip straight to your side. A flipped sector's factory flips with it while **preserving its active in-progress unit and build progress** (clearing trailing queued items & repeat and resetting its rally point to the apron). Turrets keep their owner. Flags and factories can't be destroyed; the HQ can.
 
**Abandoned vehicles (Z-style).** The map places neutral tanks and turrets around the map (a mirrored set, a few per side, some in exposed spots). Neutral units don't move or fire, but they are physical bodies that can be pushed and damaged. The first player whose unit touches one (body contact) takes it over immediately. If both touch it in the same tick, the lower unit ID wins. Neutral units are not visible through fog: like other units, they are only seen while inside current vision.
 
**Fog of war.**
- Each player has a visibility grid (2-unit cells), recomputed every 5 ticks in the sim. Every unit and building sees up to its sight radius.
- Line of sight is traced over the occluder raster (terrain, blocking obstacles, and the 10-unit forest-canopy rule) from an eye height above the unit: hills, obstacles and deep woods block vision, and high ground sees over lower obstacles. To keep it cheap, cast rays to the cells on the perimeter of the sight circle.
- **Cell states:** unexplored (black), explored (terrain shown greyed out, last-seen buildings shown as ghosts, no units), visible (everything).
- **Always visible to everyone:** terrain shape once explored, sector ownership, and capture progress (Z-style territory info).
- Muzzle flashes reveal the firing unit to the other player for 2 s. Shells are only shown in cells you can see.
- Direct fire needs vision of the target. Artillery can fire at any ground point, but only gets target positions from units that see them.
- `-reveal` turns fog off in the player's view (for debugging and screenshots).
**Economy (flow).**
- One resource. Default live balance: `300` stored start, `1200` storage cap, `+8/s` home sector income, `+3.5/s` per captured sector (tight flow economy where running 2+ factories demands capturing multiple sectors; slower ~22–88 s vehicle build times). Income above the cap is lost.
- Each active consumer draws `cost / build_time` per second. Consumers are: a factory building a unit, an engineer building a defence, an engineer repairing, and an engineer rebuilding a bridge segment.
- Every tick: `available = stored + income`, `demand = sum of draws`, `ratio = min(1, available / demand)`. Each consumer progresses by its draw x ratio. Grant in ID order and clamp the last grant, so the sum never exceeds `available`. Then subtract what was spent and cap storage.
- Top bar shows: stored / cap, +income, -demand, efficiency % (red below 100).
**Engineers.**
- **Build defences:** defensive turrets, only in sectors you own (outside the flag no-build radius), max 3 friendly defences per sector. A defence under construction starts at 10% of max HP, gains HP proportionally as flow is invested, and only fires once complete.
- **Repair:** right-click a damaged friendly unit or building. 25 HP/s, and a full repair from 0 HP costs 40% of the target's price, drawn as flow.
- **Rebuild bridges:** right-click a destroyed bridge segment.
- There's no other repair: no auto-repair, and factories don't repair.
**Factories.** Select a factory or HQ to see unit buttons with their costs. Click to queue (max 5), right-click to dequeue. A repeat toggle loops the queue. Right-click on the ground with a factory selected sets its rally point.
 
**Win.** Either destroy the enemy HQ, or hold every non-home sector for 60 s without interruption (domination). Losing any sector resets the domination timer. The HUD shows the countdown to both players. Show a victory/defeat screen with a restart key.
 
## Client
 
- **Camera:** orthographic, straight down, north-up, no rotation. Arrow keys, drag, and edge scrolling pan, and zoom changes the ortho size (see the input bullet below for mouse and trackpad; `A`/`S`/`H` are reserved for unit orders rather than WASD pan). The pitch is a config value (default 90 degrees). If cliffs read poorly, try 75-80 degrees, but straight down is the target.
- **Picking:** at 90 degrees, the ground point is just the unprojected mouse position. For any other pitch, march the mouse ray against the heightmap. Units are picked and box-selected against their projected screen footprint.
- **Selection and orders:** left-click, box drag, shift adds, double-click selects all visible units of that type. Right-click to move, right-click an enemy to attack, `A` + click to attack-move, `G` + click to attack-ground (force fire), `H` to hold position, `S` to stop. Control groups: Cmd/Ctrl+0-9 to assign, 0-9 to select, double-tap to centre the camera on the group. An engineer with a defence hotkey/action armed shows a placement ghost: valid spots in green, invalid in red. With engineers selected, right-clicking a damaged friendly unit or building repairs it, and right-clicking a destroyed bridge segment rebuilds it.
- **Pause and speed:** Space toggles an active pause (you can give orders while paused), and `[`/`]` set game speed from 0.5x to 3x.
- **Mouse and trackpad:** both are supported, selected with `-input mouse|trackpad|auto` and switchable in game with F6. `auto` guesses from scroll events (fractional or horizontal deltas mean a trackpad).
  - **Mouse:** wheel zooms, middle-drag pans, right-click gives orders.
  - **Trackpad:** two-finger scroll pans (paused while left-dragging a selection box), Option+scroll zooms, Option+left-drag pans, and two-finger click or Ctrl+click gives orders. On macOS, a native Cocoa `NSEvent` monitor captures same-frame tap-to-click pulses and Frame-0 drags reliably.
  - `+`/`-` zoom in either mode. GLFW (raylib's backend) doesn't deliver pinch gestures, so pinch-to-zoom isn't required.
- **Movement:** HPA* / A* on the 2-unit passability grid (8 directions, no corner cutting, slope/cliff-margin/wreck/parked-unit-aware costs). Cohesive groups share a path per size class with formation offsets. Units steer toward waypoints through the drive force, keep clearance-aware personal space and gentle convoy spacing in open ground while squeezing through tight passages, yield/pass head-on traffic along passable flanks, and repath if blocked or pushed off course.
- **Rendering:** procedural low-poly GPU meshes with team colours, directional sun lighting, prebaked terrain cliff shadows (`cueTex`), real-time `2048x2048` orthographic directional shadow mapping (`ShadowMap`), and a translucent animated water plane over a real underwater riverbed. Selected units are framed by 2D tactical corner-bracket rectangles, health bars show on damaged/selected units (`Alt` shows all), and flag capture progress shows on flags.
- **Visual effects:** modular 3D tumbling debris & stone shards, water plunge/blast spray plumes and wave rings, muzzle flashes, explosion fireballs and smoke, dust from fast-moving tanks, and camera shake near big blasts.
- Window 1280x720 by default, resizable, with optional fullscreen. The HUD and screens are described in the next section.
## User interface
 
**Principles.** The battlefield comes first, Z-style: only a thin top bar and a small minimap are always on screen. Everything else appears in context, next to what you selected, and goes away when you deselect.
- **Style:** clean and flat, with semi-transparent dark panels, simple monochrome icons and team colours as accents.
- **Font:** one embedded OFL-licensed sans font (e.g. Inter), with its licence file alongside.
- **Scaling:** all sizes are logical pixels multiplied by the UI scale setting and the Retina factor.
- **Toolkit:** a small immediate-mode layer in `client/ui` (panels, labels, buttons, toggles, sliders, lists, tooltips, simple layout helpers) on top of raylib drawing. raygui is acceptable if it can be styled to match.
### In-match HUD
- **Top bar** (thin, full width):
  - stored resources as a bar with the cap, +income and -demand, efficiency %
  - sectors held, e.g. `9/20`
  - match clock, and the next unlock (`Heavy in 0:42`)
  - idle engineer and idle factory counters (click, or `,` and `.`, to cycle through them)
  - a domination countdown for either side, highlighted while it's running
  - a menu button
- **Minimap** (top-right, below the bar; `M` cycles hidden, small, large):
  - terrain levels, water, lava, roads, sector tint and borders, fog
  - units as dots sized by class, buildings as squares, the camera rectangle, alert pings
  - left-click or drag moves the camera; right-click gives the current selection a move order (attack-move with `A`)
- **No unit selection strip or command-button bar:** To keep the HUD minimal and modern, individual selected units and command buttons are not drawn in a bottom HUD strip; orders and stances use direct mouse/hotkey controls (`?` toggles a clean controls reference card; Engineer build actions in Phase 3 use hotkeys or a compact contextual prompt).
- **Factory popup:** opens next to a selected factory or HQ, follows it as the camera moves, and is kept on screen.
  - Unit buttons with icon, cost and build time. Locked units are greyed out with a countdown.
  - The queue (max 5) with a progress bar, a repeat toggle, and the flow this factory is drawing right now.
  - With several factories selected, one combined popup; a click queues at the least busy one.
  - Closes on deselect or Esc.
- **Alert feed** (top-left, the last 4 alerts, each fading after 6 s):
  - Alerts: under attack (throttled per area), sector captured or lost, defence destroyed, bridge destroyed, unit unlocked, domination started (by either side), and optionally "unit ready".
  - Every alert also pings the minimap and has a sound hook (silent until audio is in).
  - `Tab` jumps the camera to the latest alert; pressing it again steps back through older ones.
- **Help:** `?` shows a controls overlay.
### In the world
- **Tactical selection brackets** (2D screen-space corner brackets) in team colour. **Health bars** on damaged or selected units; holding Alt shows all of them.
- **Range and sight circles** for the selected units: weapon range (solid), minimum range (dashed), sight (faint). They also show while placing a defence. A setting chooses always, selected only, or never.
- **Order queue:** Shift-click queues move, attack, attack-move, repair, rebuild and build orders. The selected units' active paths and queued legs are drawn in an unoccluded 2D overlay pass as translucent dashed border-clipped traces over terrain and units, with waypoint and click markers (green for move, red for attack, yellow for engineer jobs).
- **Context cursors:** move, attack (over an enemy), repair (engineer over a damaged friendly), rebuild (over a destroyed bridge segment), capture (over an abandoned vehicle), and invalid.
- **Flags:** a capture ring with progress. Hovering a sector shows its name, income, factory and owner.
- **Tooltips** (after hovering 0.4 s) on every button, unit and building: cost, build time, HP, mass, size class, speed, damage/reload, range, sight, unlock time, and what it's strong and weak against (generated from the counter table in the data files).
- **Pause:** a "PAUSED" label during active pause. Esc opens the pause menu: Resume, Restart, Settings, Quit to setup, Quit.
### Screens
- **Setup** (the first screen):
  - map: generate (preset or custom size, biome, seed, Regenerate), open a sketch, or open a saved map package, always with a preview, difficulty (easy, normal, hard, brutal), seed (random or fixed), starting side, fog on/off
  - a Start button
  - Command-line flags can skip it (`-quickstart` plus the usual flags).
- **Settings:**
  - input mode (auto, mouse, trackpad); edge scrolling on/off and its speed; pan and zoom speed
  - UI scale (75-200%), the range circle and health bar modes, which alerts to show
  - rebindable keys, with conflict detection
  - audio volumes (stored now, used once audio exists), windowed or fullscreen
  - Saved as JSON under `os.UserConfigDir()/rts-demo/settings.json`.
- **Results:** winner and how (HQ or domination), match length, then per-player stats: units built and lost by type, value destroyed, and graphs over time of income, army value and sectors held. Buttons for Restart, New game, and Watch replay (once replays exist).
### Sim support
- Commands get a `Queue` flag. Units keep an order queue in the sim, so queued orders behave the same for the player and the AI, and show up in replays.
- The sim records per-player stats every 5 s (income, army value, sectors held, built/lost/destroyed) for the results screen.
- Alert events are emitted by the sim as a per-player event list for each tick. The client only displays them, and the AI's belief state receives its own events filtered through fog.
## Maps: sketch, refine, generate, import
 
Every map produces one standard **map package**. Hand-made and imported maps go through the **coarse sketch → refiner** pipeline, while procedural match maps synthesize directly at native `1u` resolution through either the default **`geomorph` (FastScape geomorphology)** generator or the frozen **`classic` (Graph-First watershed)** generator (and any map package can still be coarsened back into an editable sketch):

```
direct generator (geomorph | classic) -------------------\
hand-made sketch  ---+--> coarse sketch --> refiner ------+--> map package
imported RTS map  --/        (editable)                   /
```
 
The same inputs, parameters, seed and generator version always produce the same map.
 
### Map package
- `height.png`: 16-bit heightmap
- `surfaces.png`: indexed surface layer
- `map.json`: size, biome, seed, parameters, generator version, source and licence (for imported maps), obstacles, trees, bridges, sectors, flags, HQs, factories, abandoned vehicles
### Coarse sketch format
A plain text file, easy to write by hand and easy for an LLM to produce from a screenshot or a description. One sketch cell covers 8-64 units (set per sketch).
 
```
size 512x384
cell 16
biome temperate
symmetry mirror-x          # optional: author the left half only, it gets mirrored
heights                    # 0-9: terrain level per cell
  0000111122233333...
features                   # one char per cell
  ..~~~..fff..rr..=...
markers                    # cell coordinates
  hq 3,12
  factory 10,4
  flag 14,20
  vehicle light-tank 9,9
```
 
- **Height levels** `0`-`9`: a level is about 6 units (configurable).
- **Feature codes:**
  - terrain: `/` ramp, `~` water, `L` lava, `^` cliff override (force a cliff even between equal levels, e.g. a ridge), `h` hills (rougher terrain inside the level)
  - surfaces: `=` road, `m` mud, `s` sand, `n` snow
  - obstacle zones: `f` forest, `r` rock formations, `b` boulders, `u` ruins, `w` walls, `t` tank traps
  - `B` bridge (over water or lava, `B` for narrow, `D` for wide)
- **Markers:** HQs, factories, flags (if omitted, the refiner places flags and sectors itself), abandoned vehicles, named spots for scenes.
### Refiner (sketch → detailed terrain)
1. **Upsample heights:** each level becomes a target height. Boundaries between levels are warped by noise so cliffs follow natural curves, not the cell grid.
2. **Cliffs and ramps:** adjacent cells at different levels become a cliff, unless one of them is a ramp (`/` or a road `=` crossing between levels); ramps become smooth, drivable slopes oriented between the levels they connect. Cliff steepness gets small variations so it isn't uniform.
3. **Detail:** low-amplitude noise inside each level (bumps, gentle hills, stronger in `h` cells), staying below the step height on flat ground.
4. **Water, lava, rivers:** carved below the surrounding ground, with banks sloping down.
5. **Roads:** marked road cells become smooth curved roads with a flattened bed. A road crossing between height levels acts as a paved ramp; a road crossing water or lava becomes a bridge.
6. **Surfaces:** from sketch hints, then biome rules (sand near water, snow up high, rock on steep slopes).
7. **Obstacles:** zones become actual objects: trees placed by Poisson-disk sampling with clearings and paths, rock formations shaped as convex polygons, boulders below cliffs and around rocks, ruin and wall clusters, tank trap lines along the zone's long axis.
8. **Markers:** HQs, factories and flags are placed on cleared flat ground at their marked cells. Sectors are built by a Voronoi partition from the HQs (the two flagless home sectors) and the flags, with borders nudged toward cliffs and rivers.
9. **Validation:**
   - reachability for every size class
   - equal HQ-to-HQ path lengths per class when symmetric
   - clearance around flags, HQs and factories, none of them in a hazard
   Problems are reported with sketch-cell coordinates, so the sketch is easy to fix.
### Procedural generation (`geomorph` default + `classic` frozen)
Seeded, deterministic, and balanced via real-terrain Dijkstra fairness scoring rather than rigid `rot180` symmetry. Both generators share only `abandoned_earth` surface/obstacle IDs, `GenerateParams`, `*mapfmt.MapPackage`, and `Validate`, and synthesize directly at native `1u` height / `2u` surface resolution across presets (`small` 512×512, `medium` 1024×1024, `large` 1536×1536, `huge` 2048×1536) within `5–15 s` on Apple Silicon:
- **`geomorph` (default, Geography-First FastScape engine):**
  1. **4u tectonics & FastScape erosion:** tectonic uplift belts, cuesta scarps, caprock strata, optional `"estuary"` coastal embayment, Priority-Flood depression routing, implicit $\mathcal{O}(N)$ FastScape stream-power incision + hillslope sediment fill (`Erosion` orthogonal to post-erosion `MountainHeight` relief normalization).
  2. **Emergent dendritic hydrology:** 3-order stream tree ($W \propto A^{0.44}$), floodplain meanders, contour basin lakes with 4 coherent per-lake shore identities (`sandy`, `grassy`, `swampy`, `rocky`), detached C-shaped oxbows, mid-river eyots, occasional large playable bifurcated river-trunk islands, and braided estuary distributaries.
  3. **Geography-first zones & data-driven multi-class geodesic fairness:** balanced river-snapped staggered H/V BSP sectors (`3–25`), Stage-4 `4u` geodesic HQ & optimal factory pairing, Stage-7.5 post-road multi-class geodesic equalization (`tracked`, `wheeled`, `robot` mobility profiles loaded live from `data/files/surfaces.json` + `physics.json`, including hillslope slowdowns, shallow wading fords, intact 3D bridges, and automatic per-class surface impassability), geodesic-guided HQ/factory/flag/abandoned-vehicle placement, and a two-tier parallel candidate tournament (achieving `0.951` mean / `0.965` median fairness across 200 varied seeds with `96.5% >= 0.90`).
  4. **`1u` terrain & physical TWI soils:** Catmull-Rom `4u → 1u` upsampling + analytical `UberFBM2D` crags + fluvial terraces, coupled concave fluvial bank profiles + downslope talus invariant, exact $\text{TWI}$/sediment soil classification, nonlinear `RockAmount` (`0.50` = normal temperate ~3–6% scree/rock; `0.85–1.0` = rugged karst), `Humidity <= 0.10` true arid desert mode, and strict dry/wet separation.
  5. **Economic road/bridge network, city planning & flora:** extensible `N`-class `gmRoadClass` benefit–cost network planner with through-battlefield regional highways, shared bridgeheads, orthogonal town crossroads, `XL`-passable annular ring roundabouts, coplanar 3D destructible segmented bridges (`highway` 20u concrete viaducts & `country` 16u steel-truss bridges, plus collapsed spans + automatic `XL` gravel bypass fords at `WreckAmount = 1.0`), district-archetype city planning (trimmed local town street grids, street-aligned block frontage & sidewalk connectors, chamfered industrial factory yards & civic plazas, explosive `fuel_tank` silos, `radio_mast` landmarks, `cargo_prop` fixtures, and breached perimeter `wall`/`fence` rims), terrain-adaptive secluded enclaves (50% no road / 30% gravel spur / 20% asphalt spur) with aligned courtyards, continuous canopy-cover `forest_floor`, 6-species habitat-matched trees + 3D `reeds` + climate bushes, and 3-point calibrated `WreckAmount` battlegrounds.
- **`classic` (frozen baseline):** retains the original Graph-First watershed pipeline for side-by-side comparison (`mapgen compare` / `./rts -mapgen classic`).
- **Uniform 1:1 Parameters (`GenerateParams` ↔ `-kebab-case` in `cmd/mapgen` ↔ `-map-kebab-case` in `./rts`):** `Generator` (`geomorph`/`classic`; `-mapgen` shortcut in `./rts`), `Preset`, `Width`, `Height`, `Biome` (`abandoned_earth`), `Seed`, `ZoneCount` (3–25), `WaterAmount`, `WaterStyle` (`auto`/`rivers`/`lakes`/`mixed`/`estuary`), `MountainAmount`, `MountainHeight`, `Erosion`, `RockAmount`, `FeatureScale`, `Vegetation`, `CityAmount`, `RoadAmount`, `Humidity`, `WreckAmount`, `EconomyRichness`, `FactoryCount`, `PowerupCount` (~60% paired vehicles + ~40% artifact spots), and `CandidateBudget`. Both generators emit structured `MapgenTelemetry` into `map.json`, startup logs, `.rts-logs/latest.json`, and `mapgen compare`.
 
### Importing existing RTS maps
- **From a heightmap** (Warzone 2100 via its maptools JSON export, BAR/Spring map archives, any grayscale PNG):
  - `--to sketch` quantizes it into levels, ramps and water at the chosen cell size, for redesigning in our style.
  - `--to base` keeps the original heightmap at full detail and only adds our features on top.
- **From screenshots** (e.g. Z, Rusted Warfare): the user, or Claude, draws a sketch from the screenshot; there's no automatic converter.
- Imported maps record their source and licence in `map.json`.
### CLI and game integration
```
mapgen generate -generator geomorph|classic -preset medium -seed 42 [uniform flags...] -out data/files/maps/name/
mapgen compare  -preset medium -seed 42 [uniform flags...] -out compare.png [-out-dir dir/]
mapgen refine   sketch.txt [-seed 7] -out data/files/maps/name/
mapgen import   height.png --to sketch|base [-cell 16] [-water 0.12] -out ...
mapgen coarsen  data/files/maps/name/ -out sketch.txt        # any map back to an editable sketch
mapgen preview  data/files/maps/name/|sketch.txt -out preview.png
./rts -mapgen geomorph -map-preset medium -map-water-style estuary -seed 42
```
- The preview PNG shows height bands, cliffs, water, roads, forests, obstacles, sectors and flags, plus validation problems.
- **In the game,** the setup screen offers: generate (preset or custom size, biome, seed, Regenerate button), open a sketch, or open a saved map package. All of them show a preview first.
- **Sandbox scenes and tests** use small inline sketches (or code helpers), so they stay stable while the procedural generator evolves.
## Screenshot mode (for the agent)
 
`-screenshot out.png` (combined with `-scene`, `-seed`, `-ticks`, an optional `-camera x,y,zoom`, `-ui-scale` and `-screen setup|settings|results|match`) runs the sim to the given tick, renders one frame to an off-screen `RenderTexture2D` (flipping the OpenGL image vertically with `ImageFlipVertical`), saves it as a PNG and exits. Set `FLAG_WINDOW_HIDDEN` before `InitWindow` so automated runs on macOS/desktop acquire an OpenGL 3.3 context without flashing a window or stealing focus. Use it to check rendering and height readability without anyone watching the screen. On a headless Linux machine, run it under Xvfb with Mesa (llvmpipe) to get an OpenGL 3.3 context.
 
F5 toggles a performance overlay: fps, sim tick time, AI time, body count. F9 freezes the current frame, captures a clean PNG screenshot and full replayable JSON snapshot (`.rts-logs/snapshot-YYYYMMDD-HHMMSS-NN.{json,png}` with camera/cursor/selection/nearby-unit context, a short typed feedback comment, and a forward-compatible `clipWindow` seam for future past/future `±N`-second recording). Every match/session retains its own permanent `.rts-logs/session-YYYYMMDD-HHMMSS-NN.json` log alongside the rolling `.rts-logs/latest.json` mirror.
 
## Sandbox mode
 
`-sandbox` starts with the map and no AI or economy. Number keys spawn each unit type (plus `4` for rolling boulders) for either team at the cursor, `X` sets off a blast at the cursor, and `Space`/`P` pauses (`.` steps). Implemented preset scenes (`-scene push|blast|cliff|wrecks|water|suspension|orders|ballistics|path|path_wild|path_city|path_maze|path_huge`) cover physics, vehicle dynamics, weapons/ballistics, and pathfinding gauntlets; later milestones add obstacle scenes (`sizes|bridge|lava|trees|snow|boulders|ruins|traps`) and AI scenes (`micro-even|bad-engage|good-engage|cliffpush|wreck-ramp`). This is the main tool for tuning physics, pathfinding, and AI tactics.
 
## AI
 
The goal is an AI that beats a decent human through decisions, not cheating. It plays by the same rules and income as the player, sees only what its own units see (its fog of war), and acts only through the Command API.
 
### Belief state (no peeking)
- The AI never reads the true world. It reads a **belief state** built from its own visibility grid: enemy units currently visible, plus last-seen positions with a timestamp, faded out over about 30 s, and last-seen buildings.
- Every AI component (analysis, layers, lookahead) works on the belief state only.
- Scouting is a real task: operations keeps at least one scout buggy or light tank scouting the areas least recently seen, with the highest-value ones first.
### Fairness limits
- **Reaction delay:** the AI decides from a world snapshot that is N ticks old (default 8 ticks, about 270 ms).
- **Action cap:** an APM budget enforced as a token bucket on Commands. One Command counts as one action, however many units it covers. Default 150 APM.
- **Difficulty** changes only the reaction delay, the APM cap, whether lookahead is on, and decision noise. It never changes income or build speed.
### Shared analysis (rebuilt every 0.5 s)
- **Threat map:** per-cell enemy DPS that could reach the cell, based on weapon range, line of fire and the high-ground bonus. Also an own-threat map.
- **Sector values:** income + factory + high-ground coverage of neighbours, minus distance from home and current threat.
- **Army estimates:** value and composition per side, and per cluster of units (simple distance-based clustering).
- **Chokepoints and high-ground spots,** precomputed from the terrain at load.
### Layers
1. **Strategy (every 5 s).** Picks a posture: expand, defend, attack, harass or regroup. It also sets:
   - **Production mix**, from a counter table against the enemy's composition. For example: heavies are countered by artillery and flanking mediums; light swarms by mediums and heavies; artillery by buggy and light-tank raiders; defence lines by artillery and heavies.
   - **Sector priorities.**
   - **Timing attacks**, launched when its army-value advantage passes a threshold.
   - **Flow management:** keeps efficiency near 100% and only adds factories or turrets when income allows.
2. **Operations (every 1 s).** Assigns units to squads and squads to tasks: capture, defend, attack, raid, scout, spot for artillery, grab abandoned vehicles, escort artillery, clear wrecks, repair, rebuild or destroy bridges. Squads route around high-threat cells and chokepoints covered by enemy fire, and gather on high ground before engaging. Engineers put defences at contested sectors on high ground overlooking approaches, and repair damaged L/XL units first. The AI destroys bridges to cut enemy routes when it's on the defensive.
3. **Tactics / micro (every 3 ticks, within the APM budget):**
   - Focus fire on targets with the best damage-to-kill ratio (low effective HP, high threat).
   - Pull back units below 30% HP when they're not committed.
   - Kite with buggies and light tanks against slower units.
   - Push enemies into lava and water, not only off cliffs.
   - Keep the front armour toward the main threat, and go for flanks and rear shots when they're safe.
   - Spread out against artillery, and dodge visible incoming shells when there's time.
   - Keep artillery behind the front line, with a screen.
   - Use heavies to shove enemies off nearby cliff edges and to break blocking lines.
   - Push or shoot wrecks that block a planned path.
### Combat lookahead
When squads are about to engage (enemies within weapon range plus a margin), the AI builds a lookahead world from its **belief state** around the fight (terrain, its own units, the enemies it can see or recently saw). It never clones hidden enemy units from the true world. It runs 5 s ahead for each candidate plan: engage, retreat, hold position (or move to high ground), and flank. In every rollout, both sides use the AI's own default micro. Plans are scored on value destroyed minus value lost, plus a territory term, and the best plan wins.
- **Budget in sim units, not wall-clock time:** at most K rollouts per decision and M bodies per region. That way the AI stays deterministic, and replays with the AI reproduce exactly.
- Rollouts may run in parallel goroutines, but their results are always joined before the decision is applied, at a fixed tick.
- Results are cached per squad for 1-2 s.
### Adaptation
- Keep a per-match log of engagements: what each side committed and what each lost.
- When a push fails (value lost much higher than value gained), switch posture and adjust the counter mix.
- Track where the player's army usually is, and send buggy and light-tank raiders to high-value sectors with low threat.
### Tuning
- All weights, thresholds and timings live in `data/files/ai.json`.
- `cmd/tourney` runs N headless AI-vs-AI matches between two parameter sets across many seeds, in parallel (one goroutine per match). It reports win rate with a confidence interval and the average match length.
- Optionally, a simple hill-climbing loop over `ai.json` parameters using tourney results.
- A **basic scripted AI** (fixed mix, grab the nearest flags, attack at army value 2000) stays in the code as a baseline opponent.
### Debug overlays
In the client, F1-F4 toggle overlays: the threat map, squad tasks and targets, current posture and production mix, and lookahead decisions (plans with their scores). F7 shows the AI's vision and belief state (last-seen ghosts). These are essential for tuning.
 
## Phases
 
The sections above describe the **full game**. Build it in phases. Each phase ends with a playable game, and you (the user) play it before the next phase starts. In each phase, build only what that phase lists. Individual phases or milestones may spin off short-term sub-plan files alongside `PLAN.md` (such as `PLAN-M3-FIXES.md`) to scope focused playtest fixes and iterations; stable rule or UX changes from those sub-plans are folded back into `PLAN.md` and `DESIGN-NOTES.md`. The architecture decisions (headless deterministic sim, Commands, data-driven numbers, clonable worlds, the sim/client split) apply from day one, so later phases never force a rewrite.
 
Hour ranges are rough estimates of the user's hands-on time (prompting, reviewing, playtesting).
 
### Phase 1: playable core (~25-40 h)
 
The smallest version that still feels like this game: territory, flow economy and physics on terrain with height.
 
**Phase 1 simplifications to the full spec:**
- **Terrain:** the continuous heightmap and variable map sizes from the start. The sketch format and a first refiner (steps 1-4 and 8-9: levels, warped cliffs, ramps, detail noise, water, markers, sectors, validation). Surfaces: ground, rock and water (with translucent water plane and depth-based wading/flooding). Obstacles: destructible rock formations and dynamic rolling boulders.
- **Maps:** a main playable hand-made sketch of 1024 x 1024 units with about 10 sectors (2 home, 4 with factories, 4 plain), mirrored, plus small 128 x 128 / 256 x 256 maps kept only for automated tests and sandbox scenes.
- **Units:** light, medium, heavy tank and artillery (`artillery` pulled forward in Milestone 4), all unlocked from the start. Gun turret only for defences.
- **Turrets:** no engineers yet. A "Build turret" button on the top bar puts a placement ghost in any owned sector (outside the flag no-build radius and away from nearby enemies). The turret builds in place from 10% HP up to full HP as flow is invested, firing only once complete, with the same limit of 3 friendly defences per sector.
- **Targeting:** nearest visible enemy in range with a clear line of fire. No overkill avoidance, no stances.
- **Group movement:** a shared path per size-class cohort with formation offsets, clearance-aware personal-space and convoy spacing, waiting, head-on yielding, and repathing when blocked.
- **No fog of war.** Win by destroying the HQ only.
- **UI:** top bar (resources, income/demand, efficiency, sectors, clock), no bottom unit selection strip (`?` toggles controls help), factory popup, a simple minimap (terrain, sector tint, unit dots, camera rectangle, click to move the camera), win/lose text with a restart key. Mouse and trackpad input from the start.
- **Basic controls:** move, attack, attack-move, stop, hold position, Shift-queued orders, control groups, active pause, game speed.
**Milestones:**
1. **Foundations *(done)*:** `vec`, `mapfmt`, the sketch format and the first refiner, `mapgen refine` and `mapgen preview`, terrain rendering with all the height cues (chunked mesh), top-down camera, picking, mouse and trackpad input.
2. **Physics core and sandbox *(done)*:** the backend spike in `cmd/physbench` (stop for the user's choice), the `phys.Physics` interface, the vertical layer, modular meshes & suspension for the three tanks, real-time `ShadowMap`, destructible rocks/boulders, translucent water & wading/flooding, sandbox spawning and blasts, drive and turning, gravity, slopes, ledges and falling, landing damage, body collisions with mass, render interpolation, screenshot mode.
3. **Orders and movement *(done)*:** minimal `client/ui` toolkit, trackpad-friendly selection (native macOS `NSEvent` tap/drag capture + 2D corner brackets) and `?` help overlay, the basic controls, per-unit acceleration/braking/turn rates, clearance map and connected components per size class, hierarchical pathfinding (HPA*) with a budgeted A* queue behind `path.Pathfinder` (to keep 1024x1024–2048x2048 maps within the 5 ms tick budget), unoccluded dashed 2D path overlays, group movement with clearance-aware personal space & convoy spacing steered through physics, rectangular `PartBuilding` obstacles, repathing, and 5 automated pathfinding gauntlet tests (`-scene path`, `path_wild`, `path_city`, `path_maze`, `path_huge`).
4. **Weapons *(done)*:** isolated `sim/combat` package, independent turret aiming with hold-before-recenter, long-range high-velocity ballistic projectiles (`130–155 u/s`) with dispersion, moving penalty, and static bracketing/zeroing-in, physical chassis + suspension + per-barrel recoil, strictly-parallel and staggered dual-cannon salvos, line of fire against terrain/rocks/buildings/wrecks, high-ground range bonus, blasts with knockback and friendly fire, nearest-target auto-targeting, `CmdAttackGround` (`G` + click), `-scene ballistics`, and combat visual effects (muzzle flashes, speed-scaled tracers, impact fireballs and smoke).
5. **Sectors, economy, factories, turrets *(done)*:** isolated `sim/capture` and `sim/econ` packages, flags and capture (4u radius, 3s capture, contested pause, leave reset, direct flip), flow economy (`300/1000`, `+8/s` home / `+4/s` sector, proportional slowdown in ascending ID order), HQs & indestructible sector factories with queues (max 5), repeat toggle & rally points, contextual factory popup, thin top bar HUD with embedded OFL Chakra Petch font, Phase 1 `Build Turret` (`B`) placement ghost with `gun_turret` 3D mesh (10%→100% flow construction, 1.5× exposed damage + 2.5s build stall on hit, max 3/sector), HQ destruction win overlay, terrain-draped border-post striped sector boundaries (no terrain tinting), and default `1024×1024` `phase1_huge` match map.
6. **Basic AI and a full match *(done)*:** swappable `ai.Player` interface (`ai/player.go`, including `ScriptPlayer`), deterministic scripted baseline AI (`ai/basic`, data-driven via `data/files/ai.json`: fixed Phase 1 mix, nearest-flag expansion prioritizing factories, perimeter turrets, proportional HQ/factory defense, coordinated `attackArmyValue` waves), interactive top-right Phase 1 minimap (`client/minimap.go`: terrain/cliffs/water, dynamic sector tint & striped borders, flags, structures, class-sized unit dots, pitch-aware camera rect, left-drag pan, right-click move/rally, `M` size cycle), `-headless` / `-ai-vs-ai` / `-no-ai` CLI flags, per-tick deterministic pointer caches in `sim` (`BenchmarkWorldStep_150Units50Wrecks` ~3.1 ms/tick), and full AI/script determinism tests. **Then stop, and play it for a while.**
### Phase 2: terrain variety, maps and units (~30-50 h)
- **Maps:** the full refiner (roads, all surfaces, all obstacle zones, bridges), dual procedural generators (`geomorph` FastScape default + `classic` frozen, `mapgen generate`, `mapgen compare`, uniform `-map-*` / `-mapgen` CLI flags, structured telemetry, presets up to 2048x1536), importers (`mapgen import --to sketch|base`), `mapgen coarsen`, and a full-size default map of 1536 x 1536 or 2048 x 1536 with about 20 sectors. *(Geoformation/hydrology, `scree`/`forest_floor`/`gravel_road`, 6-species flora + 3D `reeds`, core 3D destructible bridges, and `geomorph` city/street planning are shipped; 3D bridge visual/structural detailing polish remains optional. Per-map scenario `rules` — asymmetric spawns, abandoned vehicles, win conditions, economy/roster overrides — already shipped.)*
- **Surfaces:** roads, gravel roads, scree, forest floor, marsh, swamp, mud (legacy sketches), sand, snow (low friction), rubble, lava, biomes.
- **Obstacles:** 6-species trees (blocking, cover, crushing, falling, vision), bushes (temperate & arid), 3D waterside reeds, ruins and buildings, walls and fences, tank traps *(destructible rocks, rolling boulders, and glacis boulder sweeping already shipped)*.
- **Destructible bridges:** 3D segmented concrete highway viaducts & steel-truss country bridges with continuous water underneath, strict no-underpass sealing, force-fire destruction, collapse physics, and dynamic `NavGrid`/HPA\* updates *(core shipped as WIP; bridge placement/approach/visual polish next; engineer rebuilding comes in Phase 3)*.
- **New units and defences:** *(Scout buggy with anti-soft MG bullets, bipedal robots & Robot Factory, compact Battle/Assault tank rebalance, Artillery/LRA/MLRS, Howitzer & Gun turrets, Basic Engineer for unit/facility repair & rebuild, redesigned `+33%` 1-building Facilities — Vehicle/Robot Factories, Local Power Supplies, open-terrain Standalone Radars, Twin-Lane Repair Facilities — multi-facility sectors, and multi-building Standalone Power Plants with explicit map-defined `PowerOutput` and repairable collapsed rubble shells already shipped)*.
- **Combat rules:** escalation unlocks *(50/50 hull+turret directional armor with configurable arcs, per-map abandoned vehicles, and escalation gating hooks already shipped)*.
- **Smart units:** group speed matching, chokepoint queueing, size-aware split routing *(target scoring with overkill avoidance, Fire/Move stances & leashes, Patrol, defensive front-facing & 360° combat maneuvering, and lateral/high-ground LOF repositioning already shipped; friendly-fire hold intentionally omitted)*.
- **Domination win** *(rule logic in `sim/rules.go` and HUD domination countdown banner both shipped)*.
### Phase 3: fog of war and engineers (~10-20 h)
- **Engineers:** defence building (replacing the phase 1 top-bar placement), repairs, bridge rebuilding.
- **Fog of war:** visibility grids, line of sight over the occluder raster (terrain, obstacles, tree canopy), spotting rules for artillery, `-reveal`.
- **Feedback:** alerts and pings, sight circles *(weapon range rings & Shift order queueing already shipped)*.
### Phase 4: UI polish and screens (~8-15 h) *(shipped, excluding Fog-of-War settings deferred to Phase 3)*
- Full Start Screen (with Quick Start + remembered Map Size/Difficulty), Custom Match & Map Generator Setup (all `GenerateParams` sliders + built-in/saved maps + live async 2D preview + AI difficulty & Blue/Red/AI-vs-AI side), Pause Menu, Persistent 4-tab Settings (Controls, Display & HUD, rebindable Keybindings with conflict Swap/Replace, Audio), and End-of-Match Results & Analytics (Summary/Unit Breakdown, 5s Timeline Graphs, Inspect Battlefield, Restart, and deterministic Watch Replay).
- In-match HUD polish: `75%–200%` UI scaling (supersampled TrueType atlas + responsive 2-row compact top bar), clickable fading alert feed + expanding minimap pings + `Tab` jump-to-alert, native-cursor vector action badges, fixed bottom-right Sector & Terrain corner readout, `0.4 s` UI-only factory card & top-bar hover tooltips, macOS-native `sendEvent:` tap-to-click / text-editing reliability across every screen and modal, and full standardization of all HUD chrome, debug/telemetry panels, menus, and world-projected bars/pills onto `client/ui` (enforced by AST guardrail `client/ui_arch_test.go`).
### Phase 5: strong AI (~25-60 h)
1. **Part 1:** belief state, fairness limits, shared analysis, the strategy, operations and tactics layers, AI sandbox scenes *(AI registry `-ai` and raylib-free `F1–F4`/`F7` debug overlay contract already shipped)*.
2. **Part 2:** `World.Clone`/`NewRegionWorld`, combat lookahead, adaptation, tuning *(parallel headless `cmd/tourney` already shipped)*.
### Stretch
Terrain craters from big blasts (heightmap deformation in the sim), command-log replay file and viewer, sound effects, then air units and tactical rockets (*real-time shadow mapping was completed in Phase 1 Milestone 2*).
 
Commit at the end of every milestone, with `go vet` and `go test ./...` passing and the game runnable.
 
## Acceptance
 
### Phase 1
- A full match against the basic AI on the phase 1 map lasts roughly 8-15 minutes, and either side can win.
- `go run ./cmd/rts -headless -ai-vs-ai -seed 1 -ticks 54000` runs AI against AI with no window (`-ticks` is a max-tick timeout; the match must finish with a winner before hitting 54000) and prints the winner, the final tick and a state hash.
- **Determinism:** two headless runs with the same seed and command script give identical state hashes every 100 ticks.
- A test fails if `sim` imports raylib.
- **Economy tests:** with demand above income, every consumer progresses at the same ratio. Total spent never exceeds what was available. Storage never goes above the cap.
- **Physics scenes behave as expected:**
  - `push`: a heavy tank drives through a cluster of light tanks and shoves them aside.
  - `cliff`: a light tank pushed or driven off a cliff falls and takes damage.
  - `blast`: a big blast (sandbox `X`) throws light tanks into the air and barely moves a heavy tank.
  - `ballistics`: shots at a target behind a hill hit the hill, and a unit on high ground outranges the same unit below it.
  - `wrecks`: wrecks block a narrow ramp until they are pushed aside or destroyed. A heavy tank pushes a light-tank wreck out of the way, and a light tank routes around it.
- **Height readability:** in a screenshot of the default map at default zoom, a person can tell every plateau, cliff and ramp apart without the debug overlays. An airborne tank is clearly distinguishable from a grounded one.
- 150 units plus 50 wrecks run at 60 fps on an Apple Silicon MacBook, with a sim tick under 5 ms.
- **Refiner tests:**
  - The same sketch and seed always give an identical heightmap hash.
  - Two adjacent levels without a ramp give a cliff-class slope along the whole border; with a ramp, there's a drivable path between them.
  - Water cells end up below the surrounding ground.
  - Cliff borders aren't axis-aligned staircases (check the traced cliff polylines for non-grid angles).
  - Validation reports an unreachable flag with its sketch-cell coordinates.
- **Variable sizes:** a 128 x 128 test/sandbox map and a generated-from-sketch 2048 x 2048 map both load, render at 60 fps at default zoom, and run a sandbox scene.
- `go build ./cmd/rts` produces a working binary on macOS with only Go and the Xcode Command Line Tools installed.
### Phase 2
- A full match on the full-size map finishes with a winner in roughly 15-25 minutes, well before the `-ticks 72000` max-tick timeout for the headless run.
- **Physics scenes:**
  - `sizes`: a mixed group ordered across the map uses a narrow bridge for its S/M units while the XL unit takes the wide one. Everyone arrives, and no unit gets stuck.
  - `bridge`: a bridge segment shot out from under units drops them into the river, and paths update.
  - `lava`: a light tank blasted into lava is destroyed and leaves no wreck.
  - `trees`: an XL unit crossing a forest knocks trees over and opens a lane, and vision through that lane opens up. A light tank can't follow until the lane exists. A low direct-fire shell hits a trunk, and an artillery shell passes through the canopy.
  - `boulders`: a heavy tank pushes a boulder off a cliff, and it lands on (and damages) units below.
  - `ruins`: a destroyed ruin turns into rubble, stops blocking vision, and paths through it update.
  - `traps`: tank traps block every vehicle, while shells and vision pass over them.
  - `snow`: the same blast pushes a unit noticeably further on snow than on grass.
- **Smart unit tests:** a group of 5 tanks against 3 targets spreads its fire instead of all overkilling one target. Artillery holds fire when its impact would hit friendly units. A unit with no line of fire repositions within its leash.
- **Generator tests:** 50 seeds for each preset produce maps that pass validation (reachability for every class, symmetric HQ-to-HQ path lengths). Each map generates in under 10 s, and the same seed gives an identical map hash.
- **Import tests:** synthetic heightmaps convert to sketches as expected: a stepped pyramid gives levels with cliffs, a smooth cone gives ramps, a basin below the threshold gives water. `--to base` keeps the original heights.
- **Round trip:** `coarsen` then `refine` on a generated map gives the same levels, water and markers.
- **Rules tests:** domination triggers after 60 s of holding every sector except the enemy home and resets when a sector is lost; locked units can't be queued before their unlock time; a rear hit deals 1.5x the damage of a front hit; an abandoned vehicle flips to the first player to touch it.
- 300 units plus 100 wrecks on the full-size map run at 60 fps, with a sim tick under 6 ms.
### Phase 3
- `bridge` scene: an engineer rebuilds the destroyed segment, and units can cross again.
- **Repair tests:** repair draws flow at the documented rate, stops at full HP, and slows down proportionally when there's a shortage.
- **Order queue test:** a Shift-queued chain of move, attack-move and repair orders executes in order, both for the player and in a replay.
- Fog: units behind a hill or deep in a forest are not visible. High ground sees further. Artillery can't fire on targets nobody sees.
### Phase 4
- Every screen and the in-match HUD are usable at UI scale 100% and 200%, in a 1280x720 window and on a Retina display (checked with screenshot mode).
- The factory popup and tooltips never go off screen. No contextual panel covers the top bar or the minimap.
- Settings survive a restart. Rebinding a key to one that's already in use shows a conflict instead of silently overwriting it.
### Phase 5
- **Determinism** still holds for AI-vs-AI runs with lookahead on, and a recorded match replays to the same final hash.
- The strong AI beats the basic AI in at least 90% of 100 seeded tourney matches.
- `micro-even`: equal armies, strong-AI micro beats plain attack-move micro in at least 80% of runs.
- `bad-engage`: facing an enemy on high ground with turret support, the AI retreats or repositions instead of attacking. `good-engage`: with a clear advantage, it engages.
- `cliffpush`: a heavy tank pushes an enemy off a cliff edge when the opportunity is there.
- `wreck-ramp`: the AI clears or routes around wrecks blocking a ramp.
- The AI never goes over its APM cap.
- **No peeking:** in a scene with an enemy group hidden behind a hill, the AI's command stream is identical, tick for tick, to the same scene without that group, until the group is spotted.
- **AI performance:** on an Apple Silicon MacBook, AI work averages under 2 ms per tick, and any single lookahead decision takes under 10 ms.
## Out of scope
 
Networking, research, base-building beyond defences, naval units, infantry, unique unit abilities, a main menu beyond the setup screen, save/load, campaign, an in-game map editor (a possible later phase; sketches plus `mapgen preview` cover authoring for now).
 
**Planned for later; keep the design open for them:**
- **Air units:** add an `Air` movement class that flies at an altitude layer, ignores terrain clearance and collides only with other air bodies. Keep movement classes an enum, not a bool.
- **Tactical rockets:** add a guided-missile projectile kind (steering toward a target or ground point, with limited turn rate and fuel). Keep projectile kinds extensible.
- Anti-air defences, to go with air units.
## Working rules for the agent
 
- Build only the current phase. Don't build features from later phases early, but don't make choices that block them either: follow the architecture decisions.
- Build the milestones in order. Keep the game runnable after each one.
- **Stop after each milestone for review.** Summarise what was built, show the relevant sandbox scenes or screenshots (screenshot mode), list what you simplified (also recorded in `DESIGN-NOTES.md`), and wait before starting the next milestone.
- Keep this plan in the repo as `PLAN.md` (with optional short-term sub-plan files like `PLAN-M3-FIXES.md` during focused milestone iterations). When a decision changes, update `PLAN.md` in the same commit.
- All balance and physics numbers come from the data files, never hardcoded in logic.
- Never commit maps based on third-party content without recording the source and licence in `map.json`.
- Tune physics and AI tactics in the sandbox scenes, and AI strategy with `cmd/tourney`, not by playing matches.
- When a rule is ambiguous, pick the simpler version, write it down in `DESIGN-NOTES.md`, and move on.
- Don't optimise early. The physics backend provides the broadphase. A spatial hash grid for neighbour queries outside physics (targeting, AI analysis) is the only other required optimisation.
 
