# Parallel Agent Workstreams Guide (`STREAM-GUIDE.md`)

This repository is structured so multiple agents can work concurrently on separate git branches/worktrees and merge into `master` without colliding on shared files or breaking unrelated test suites.

Before editing code, identify which workstream your task belongs to, stay within its **Owned Paths**, respect its **Seam Contracts**, and run its **Verification Gate** before committing.

---

## Global Invariants (Every Stream Must Obey)

1. **Headless & Deterministic `sim`:** `sim` and `sim/*` never import `raylib`, `client`, `ai`, or `telemetry`, never iterate Go maps in simulation logic, never read wall-clock time for gameplay decisions, and never spawn goroutines inside a simulation tick.
2. **Enforced Architecture Boundaries:** `go test ./sim -run TestArchitectureImports` automatically enforces cross-stream import rules. Never weaken `sim/arch_test.go` without explicit user approval.
3. **Commands & `sim.View` Seam:** Both human UI and AI controllers read world state strictly via `sim.View` and mutate the world strictly via `sim.Command`.
4. **Git Worktree Workflow:** Use a dedicated branch/worktree per active stream (e.g. `git worktree add ../project-aa-models -b stream/models`), run `go vet ./...` and your stream's verification commands, and avoid drive-by formatting or edits in another stream's files.

---

## The 9 Workstreams

### 1. Model Design (Units, HQs, Factories, Defences, Flags, Obstacles)
- **Owned Paths:** `client/render/models/*.go`
- **Off-Limits:** `sim/*`, `data/*`, `client/app.go`, `client/render/terrain.go`
- **How It Works:**
  - Create or edit a self-contained Go file in `client/render/models/<key>.go` that calls `models.Register(models.Spec{...})` from `init()`.
  - Models include vehicles, turrets (`gun_turret`, `howitzer_turret`), structures (`hq` with `Radar` + `BayDoor`, `factory` with `BayDoor` + `BayExitOffset`), `sector_flag`, obstacles (`rock`, `building`, future `tree`, `bridge`, `wall`, `fence`, `tank_trap`), and `scrap_debris`.
  - Include an `Icon: models.Icon2DSpec{...}` so the 2D HUD automatically renders the matching unit card icon with zero `client/ui` edits.
  - Collision radius/height remain authoritative in `data/files/units.json` & `obstacles.json` so model changes are 100% visual and never alter `sim.StateHash()`.
- **Verification Gate:**
  ```sh
  go test ./client/render/models/...
  go build -o ./rts ./cmd/rts && ./rts -model-sheet /tmp/models.png
  # Filter to a single asset while iterating:
  ./rts -model-sheet /tmp/hq.png -model-filter hq
  ```

### 2. Map Design (Layouts, Asymmetric Scenarios, Spawns & Per-Map Win Rules)
- **Owned Paths:** `data/files/maps/<map_name>/`, `data/files/maps/sketches/*.txt`, `mapfmt/rules.go`, `mapfmt/sketch.go`, `mapfmt/package.go`
- **Off-Limits:** `data/data.go` (maps are auto-discovered via `//go:embed files`), `client/*`
- **How It Works:**
  - Drop a new map package folder under `data/files/maps/<name>/` (`height.png`, `surfaces.png`, `map.json`) or a sketch under `data/files/maps/sketches/<name>.txt`; `data.ListEmbeddedMaps()` and `-map <name>` pick it up automatically.
  - Use the optional `"rules"` block in `map.json` (or `rules` JSON section in a `.txt` sketch) to configure:
    - Asymmetric or custom `startUnits` (`usePos: true` world coords or HQ-relative `along`/`side`) and `noDefaultSquad`,
    - Neutral claimable `abandonedVehicles` (or `vehicle <type> col,row` sketch markers),
    - `winConditions`: `hq_destroy`, `domination`, `sector_hold`, `survive`, `eliminate_all`,
    - Per-map economy & roster overrides (`startStored`, `storageCap`, `homeSectorIncome`, `sectorIncome`, `allowedUnits`, `disabledUnits`, `enableEscalation`, `unlockOverrides`).
- **Verification Gate:**
  ```sh
  go test ./mapfmt/... ./data/... ./sim -run TestMapRules
  ./rts -static -map <map_name> -screenshot /tmp/map_preview.png -no-log
  ./rts -headless -ai-vs-ai -map <map_name> -ticks 36000 -no-log
  ```

### 3. Terrain Design (Biomes, Surfaces, Refiner & Terrain/Water/Cliff Shaders)
- **Owned Paths:** `mapgen/*`, `data/files/surfaces.json`, `data/surfaces.go`, `client/render/terrain.go`, `client/render/water.go`, `client/render/sectors.go`
- **Off-Limits:** `client/render/models/*`, `sim/econ/*`, `client/hud.go`
- **How It Works:**
  - `TerrainRenderer` renders only terrain heightmap chunks, prebaked cliff/AO/shadow cues, water/lava planes, and draped sector border strips (never buildings or flags).
- **Verification Gate:**
  ```sh
  go test ./mapgen/... ./data/... ./sim/terrain/...
  ./rts -static -map phase1_huge -screenshot /tmp/terrain.png -no-log
  ```

### 4. Pathfinding & Navigation (Route Search, Clearance Grid, Formations & Local Steering)
- **Owned Paths:** `sim/path/*`, `sim/nav/*`, `sim/terrain/nav.go`, `sim/terrain/nav_test.go`, `sim/locomotion.go`, `sim/path_gauntlet_test.go`
- **Off-Limits:** `sim/combat/*`, `sim/econ/*`, `client/*`
- **How It Works:**
  - `sim/path` implements `path.Pathfinder` (`HPAStar` + budgeted A* + isolated-pocket escape).
  - `sim/nav` owns group formation slot math, route-hysteresis filtering, cliff/water heading guards, stuck clearance neighbor search, and local traffic/boulder/wreck/convoy steering.
  - `sim/locomotion.go` bridges `sim/nav` & `sim/path` to physics drive commands, reverse-and-bypass unwedge recovery, and waypoint following.
- **Verification Gate:**
  ```sh
  go test ./sim/path/... ./sim/nav/... ./sim/terrain/...
  go test ./sim -run "TestPathGauntlet|TestTwoMediumTanks|TestRepathStability|TestWorldGroupFormation"
  ```

### 5. AI (Controllers, Strategy/Tactics, Debug Overlays & Tournament Evaluation)
- **Owned Paths:** `ai/*`, `ai/<impl>/*`, `data/files/ai.json`, `data/ai.go`, `cmd/tourney/*`
- **Off-Limits:** `client/*`, `sim/*`
- **How It Works:**
  - New AI packages self-register via `ai.Register("<name>", factory)` in `init()` and are selectable with `-ai <name>` or `cmd/tourney -p0 <spec> -p1 <spec>`.
  - Implement `ai.DebugProvider` (`BuildDebugOverlay`) using raylib-free primitives (`DebugHeatCell`, `DebugCircle`, `DebugLine`, `DebugLabel`, `HUDLines`) to populate `F1–F4` and `F7` overlays in the client without editing `client/`.
  - Use `-frozen-balance` in `cmd/tourney` to measure AI improvements independently of concurrent Balance tweaks.
- **Verification Gate:**
  ```sh
  go test ./ai/...
  go run ./cmd/tourney -frozen-balance -games 8 -p0 basic:veteran/aggressive -p1 basic:standard/calm
  ```

### 6. Balance & Economy (Flow Mechanics, Production/Escalation Rules & Unit/Weapon Tuning)
- **Owned Paths:** `sim/econ/*`, `data/files/{units,weapons,economy,obstacles}.json`, `data/{units,weapons,economy,obstacles}.go`
- **Off-Limits:** `data/fixture/*.json` (frozen baseline fixture reserved for Engine mechanical tests!), `client/*`
- **How It Works:**
  - `sim/econ` owns flow ledger math, proportional shortage slowdown, roster/escalation/cap rules (`CanProduceUnit`), least-busy factory selection, and construction damage/stall formulas.
  - Engine unit tests use `data.LoadFrozenFixture()`, so tuning live JSON values in `data/files/*.json` will not trip physics/pathfinding regression tests.
- **Verification Gate:**
  ```sh
  go test ./data/... ./sim/econ/...
  go run ./cmd/tourney -games 8 -p0 basic:veteran/aggressive -p1 basic:veteran/aggressive
  ```

### 7. UI (Toolkit, HUD, Minimap, Overlays & Screens)
- **Owned Paths:** `client/ui/*`, `client/hud.go`, `client/minimap.go`, `client/help_overlay.go`, `client/tactical_overlays.go`, `client/inspector_dock.go`, `client/selection.go`, `client/input.go` (and future `client/screens/*`)
- **Off-Limits:** `sim/*`, `client/render/models/*`
- **Verification Gate:**
  ```sh
  go test ./client/...
  ./rts -screenshot /tmp/ui_check.png -ticks 30 -no-log
  ```

### 8. Telemetry & Logging (Session Dumps, Anomaly Detectors, Replays & `F5` Overlay)
- **Owned Paths:** `telemetry/*`, `client/telemetry_hud.go`, `sim/events.go`
- **Off-Limits:** Gameplay decision paths in `sim/*` (telemetry must never alter `sim.StateHash()`)
- **Verification Gate:**
  ```sh
  go test ./telemetry/...
  ```

### 9. Engine Core (World Pipeline, Hybrid Physics, Combat, Behavior FSM, Factory Rollout & 3D Scene Pipeline)
- **Owned Paths:** `sim/world.go`, `sim/phys/*`, `sim/combat/*`, `sim/combat.go`, `sim/behavior.go`, `sim/behavior_fsm.go`, `sim/behavior_maneuver.go`, `sim/orders.go`, `sim/capture/*`, `sim/structures.go`, `sim/breakup.go`, `sim/suspension.go`, `sim/sandbox*.go` (kept inside `sim` so proving grounds never pollute `World`'s exported API), `client/app.go`, `client/render/{shaders,shadow,effects,units}.go`, `cmd/rts/*`, `cmd/physbench/*`
- **How It Works:**
  - Owns tick orchestration, physics & vertical layer, ballistics, breakup, and physical/visual factory bay rollout choreography (`-scene factory`).
- **Verification Gate:**
  ```sh
  go test ./sim/... ./cmd/...
  ./rts -scene factory -ticks 45 -screenshot /tmp/factory_rollout.png -no-log
  ```
