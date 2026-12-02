# Design Notes

## Phase 1 — Milestone 1: Foundations

### Implemented
- **`vec`**: Pure stdlib `float64` `Vec2` and `Vec3` helpers (`Clamp`, `Lerp`, `Smoothstep`, rotations, projections).
- **`data`**: Plain-struct JSON definitions embedded from `data/files/` (`physics.json`, `surfaces.json`, `obstacles.json`, `units.json`, `weapons.json`, `economy.json`, `ai.json`) plus built-in Phase 1 maps (`phase1_main`, `phase1_tiny`). Validated once on load; zero game logic inside `data`.
- **`mapfmt`**: Coarse text sketch parser/writer with symmetry expansion (`none`, `mirror-x`, `mirror-y`, `rot180`) and 3-file map package reader/writer (`height.png` 16-bit grayscale, `surfaces.png` 8-bit indexed at 2-unit cells, `map.json` with RLE-encoded 2-unit sector grid).
- **`mapgen` & `cmd/mapgen`**: Deterministic seeded refiner (Phase 1 steps 1–4 and 8–9 plus Phase 1 rock formations):
  - Symmetric domain-warped level upsampling (so mirrored maps remain geometrically symmetric and cliff borders follow organic non-staircase curves).
  - Narrow separable blur across non-ramp level boundaries to guarantee continuous cliff-class slopes (`> maxSlope`).
  - Oriented smooth ramps (`/` and roads `=` crossing height levels) with harmonic interior relaxation so ramps connect plateaus cleanly without seams and with XL-safe clearance (`halfWidth = 0.54 * cellSize`).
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
  - Chunked 3D terrain mesh (`64x64` units per chunk, 2 LODs: 1u and 2u, 2D frustum culling).
  - GLSL `#version 330` core terrain shader combining height bands, screen-space `fwidth` minor/major contour lines, NW directional hillshading, precomputed cast-shadow texture, cliff crest outlines + base ambient occlusion, biome surface grain, stylized water depth/shoreline foam, and Z-style sector tints/borders.
  - Flat-shaded tapered low-poly 3D rock formations with directional blob shadows, plus 3D HQ, factory, and sector-flag markers.
  - Top-down orthographic north-up camera (default 90° pitch, configurable via `-pitch`), WASD/arrows, edge scrolling, cursor-anchored zoom, Retina HiDPI framebuffer picking (`FLAG_WINDOW_HIGHDPI`, unprojection at 90°, terrain raymarch for tilted pitches).
  - Mouse and trackpad input (`-input auto|mouse|trackpad`, `F6` toggle, auto-detect on fractional/horizontal scroll deltas), `F5` performance/picking overlay, and `-screenshot out.png` using `FLAG_WINDOW_HIDDEN` + `RenderTexture2D` + `ImageFlipVertical`.

### Simplifications & Engineering Decisions
- **Non-indexed GPU terrain chunks:** `buildChunkMesh` uploads non-indexed triangle VBOs with `runtime.Pinner` scoped strictly to `rl.UploadMesh`, then immediately nils Go-owned pointers on `rl.Mesh`. This avoids Go 1.24+ cgo pointer-check panics in `rl.DrawMesh`/`rl.UnloadMesh` and prevents C `free()` from touching Go heap slices.
- **Secondary shader texture binding:** The precomputed shadow/cliff-AO/water cue texture is bound via `material.GetMap(rl.MapSpecular).Texture` (`uniform sampler2D texture1`) rather than `rl.SetMaterialTexture` (which triggers Go's strict cgo pointer check on nested struct pointers in `raylib-go v0.63.0`).
- **Sector grid storage:** Stored inside `map.json` as compact run-length encoding (`sectorGridRle`) rather than adding a fourth file to the map package, keeping the exact 3-file package spec while ensuring identical sector boundaries across `mapgen` and `sim/terrain`.
- **Phase 1 maps & scale:** Updated `PLAN.md` to support up to `2048x2048` (keeping `128–256` maps for tests/sandbox and `1024–2048` for playable matches, with HPA* pulled into Milestone 3). Refined `phase1_main`, `phase1_tiny`, and `phase1_huge` with rolling hills/dells, natural stone clusters, harmonic elliptic ramps (isotropic Red-Black SOR + rim feathering centred on exact cliff boundaries), continuous per-pixel slope-rock blending, and thin vector sector-border polylines (`client/render/sectors.go`).
