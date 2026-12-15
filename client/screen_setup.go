package client

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
)

type setupScreenAction int

const (
	setupActionNone setupScreenAction = iota
	setupActionBack
	setupActionStartMatch
)

type asyncPreviewResult struct {
	reqID int
	res   MapPreviewResult
}

type setupScreenState struct {
	initialized bool

	sourceTab int // 0=Procedural, 1=Built-in Maps, 2=Saved / Path

	// Procedural mapgen parameters (all exposed up front inside left auto-measured ScrollBox)
	params      mapgen.GenerateParams
	seedInput   textInputState
	seedFocused bool

	// Built-in map selection
	builtinMaps []string
	builtinIdx  int

	// Saved map / sketch path input
	pathInput   textInputState
	pathFocused bool

	// Match rules
	difficulty string // easy | normal | hard | brutal | custom
	mastery    string // novice | standard | veteran
	aggression string // coward | calm | aggressive
	playerSide int    // 0=Blue, 1=Red, -1=AI vs AI

	// Live async 2D preview state
	previewTex      rl.Texture2D
	hasPreviewTex   bool
	previewPkg      *mapfmt.MapPackage
	previewMapName  string
	previewFairness string
	previewIssues   []mapgen.ValidationIssue
	previewErr      string
	previewLoading  bool
	previewReqID    int
	previewAnimT    float64
	previewCh       chan asyncPreviewResult
}

func (st *setupScreenState) setFocus(seed, path bool) {
	st.seedFocused = seed
	st.pathFocused = path
	setNativeModalActive(seed || path)
	if seed {
		st.seedInput.ResetTimers()
	}
	if path {
		st.pathInput.ResetTimers()
	}
}

func (st *setupScreenState) init(cfg AppConfig, settings Settings) {
	if st.initialized {
		return
	}
	st.initialized = true
	st.builtinMaps = append([]string(nil), cfg.BuiltinMaps...)
	if len(st.builtinMaps) == 0 {
		st.builtinMaps = []string{"phase2_main", "phase2_flagship", "phase1_huge", "phase1_main", "phase1_tiny"}
	}
	seed := cfg.Seed
	if seed <= 0 {
		seed = randomPositiveSeed()
	}
	if cfg.InitialParams.Preset != "" {
		st.params = cfg.InitialParams
		if st.params.Seed <= 0 {
			st.params.Seed = seed
		}
	} else {
		preset := settings.QuickStartPreset
		if preset == "" {
			preset = "medium"
		}
		st.params = mapgen.DefaultGenerateParams(preset, "abandoned_earth", seed)
	}
	st.params.Biome = "abandoned_earth"
	st.params.CandidateBudget = 1
	st.seedInput = newTextInputState(16)
	st.seedInput.SetText(fmt.Sprintf("%d", st.params.Seed))
	st.pathInput = newTextInputState(260)

	st.difficulty = settings.QuickStartDifficulty
	if st.difficulty == "" {
		st.difficulty = "normal"
	}
	st.mastery = "standard"
	st.aggression = "calm"
	st.playerSide = 0
}

func (st *setupScreenState) unload() {
	if st.hasPreviewTex {
		rl.UnloadTexture(st.previewTex)
		st.hasPreviewTex = false
	}
	st.setFocus(false, false)
}

func (st *setupScreenState) buildLaunchRequest() MatchLaunchRequest {
	req := MatchLaunchRequest{
		PlayerSide: st.playerSide,
		Difficulty: st.difficulty,
		Mastery:    st.mastery,
		Aggression: st.aggression,
		Seed:       st.params.Seed,
	}
	switch st.sourceTab {
	case 0:
		req.Source = MapSourceProcedural
		req.Params = st.params
		req.Params.Biome = "abandoned_earth"
		req.Params.CandidateBudget = 1
		if st.previewPkg != nil && !st.previewLoading && st.previewErr == "" {
			req.PrebuiltPkg = st.previewPkg
		}
	case 1:
		req.Source = MapSourceBuiltin
		if st.builtinIdx >= 0 && st.builtinIdx < len(st.builtinMaps) {
			req.MapName = st.builtinMaps[st.builtinIdx]
		} else {
			req.MapName = "phase2_main"
		}
		if st.previewPkg != nil && !st.previewLoading && st.previewErr == "" {
			req.PrebuiltPkg = st.previewPkg
		}
	case 2:
		req.Source = MapSourcePath
		req.MapName = strings.TrimSpace(st.pathInput.Buf.String())
		if st.previewPkg != nil && !st.previewLoading && st.previewErr == "" {
			req.PrebuiltPkg = st.previewPkg
		}
	}
	return req
}

func (st *setupScreenState) triggerPreview(loadFn func(MatchLaunchRequest) MapPreviewResult) {
	if loadFn == nil {
		return
	}
	if st.sourceTab == 0 {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(st.seedInput.Buf.String()), 10, 64); err == nil && parsed > 0 {
			st.params.Seed = parsed
		}
	}
	req := st.buildLaunchRequest()
	req.PrebuiltPkg = nil
	if req.Source == MapSourcePath && req.MapName == "" {
		st.previewErr = "Enter a map folder or sketch .txt path"
		st.previewLoading = false
		return
	}
	st.previewReqID++
	reqID := st.previewReqID
	st.previewLoading = true
	st.previewErr = ""
	st.previewAnimT = 0
	ch := make(chan asyncPreviewResult, 1)
	st.previewCh = ch
	go func() {
		res := loadFn(req)
		ch <- asyncPreviewResult{reqID: reqID, res: res}
	}()
}

func (st *setupScreenState) pollPreview() {
	if !st.previewLoading || st.previewCh == nil {
		return
	}
	select {
	case msg := <-st.previewCh:
		if msg.reqID != st.previewReqID {
			return
		}
		st.previewLoading = false
		st.previewCh = nil
		if msg.res.Err != nil {
			st.previewErr = msg.res.Err.Error()
			st.previewPkg = nil
			return
		}
		st.previewErr = ""
		st.previewPkg = msg.res.Pkg
		st.previewMapName = msg.res.MapName
		st.previewFairness = msg.res.Fairness
		st.previewIssues = msg.res.Issues
		if msg.res.Image != nil {
			img := rl.NewImageFromImage(msg.res.Image)
			if st.hasPreviewTex {
				rl.UnloadTexture(st.previewTex)
			}
			st.previewTex = rl.LoadTextureFromImage(img)
			rl.UnloadImage(img)
			st.hasPreviewTex = true
		}
	default:
	}
}

// draw renders the full Custom Match & Map Generator Setup screen using declarative layout containers.
func (st *setupScreenState) draw(
	ctx *ui.Context,
	cfg AppConfig,
	settings Settings,
	dt float64,
) (setupScreenAction, MatchLaunchRequest) {
	st.init(cfg, settings)
	st.previewAnimT += dt
	st.pollPreview()

	if !st.hasPreviewTex && !st.previewLoading && st.previewErr == "" && cfg.LoadPreviewFn != nil {
		st.triggerPreview(cfg.LoadPreviewFn)
	}

	if st.seedFocused {
		if submitted, canceled, _ := st.seedInput.StepInput(dt); submitted {
			st.setFocus(false, false)
			st.triggerPreview(cfg.LoadPreviewFn)
		} else if canceled {
			st.setFocus(false, false)
		}
	} else if st.pathFocused {
		if submitted, canceled, _ := st.pathInput.StepInput(dt); submitted {
			st.setFocus(false, false)
			st.triggerPreview(cfg.LoadPreviewFn)
		} else if canceled {
			st.setFocus(false, false)
		}
	} else if rl.IsKeyPressed(rl.KeyEscape) {
		return setupActionBack, MatchLaunchRequest{}
	}

	accent := ctx.Style.Accent
	ctx.Backdrop(210)

	outer := ui.R(ctx.S(14), ctx.S(14), ctx.ScreenW-ctx.S(28), ctx.ScreenH-ctx.S(28))
	ctx.Panel(outer)
	root := ctx.VBox(outer.Inset(ctx.S(14)), 8)

	// Header bar: [Back]  CUSTOM MATCH SETUP             [Start Match]
	action := setupActionNone
	startReady := !st.previewLoading && (st.sourceTab != 2 || strings.TrimSpace(st.pathInput.Buf.String()) != "")
	hdr := ctx.HBox(root.CutTop(28), 10)
	if ctx.Button(hdr.CutLeft(76), "Back", false, accent) {
		st.setFocus(false, false)
		return setupActionBack, MatchLaunchRequest{}
	}
	if ctx.Button(hdr.CutRight(136), "Start Match", startReady, accent) && startReady {
		st.setFocus(false, false)
		return setupActionStartMatch, st.buildLaunchRequest()
	}
	titleR := hdr.Remaining()
	ctx.BoldLabel(titleR.X, titleR.Y+ctx.S(4), "CUSTOM MATCH SETUP", 16, ctx.Style.TextPrimary)
	root.Divider()

	// Responsive 2-column split (54% / 46%, tightening to 50% / 50% on compact viewports)
	wLeft, wRight := float32(0.54), float32(0.46)
	if root.LogicalWidth() < 760 {
		wLeft, wRight = 0.50, 0.50
	}
	cols := ctx.SplitCols(root.Remaining(), 14, wLeft, wRight)
	leftCol := ctx.VBox(cols[0], 8)
	needPreviewRefresh := false

	// ── LEFT COLUMN: Map Source Tabs + Auto-Measured ScrollBox ───────────────────
	if newTab, ch := ctx.Segmented(leftCol.CutTop(28), []string{"Procedural", "Built-in Maps", "Saved / Path"}, st.sourceTab, accent); ch {
		st.sourceTab = newTab
		st.setFocus(false, false)
		ctx.ResetScroll("setup.left.")
		st.triggerPreview(cfg.LoadPreviewFn)
	}

	switch st.sourceTab {
	case 0: // Procedural: ALL GenerateParams exposed declaratively
		ctx.ScrollBox("setup.left.proc", leftCol.Remaining(), 8, func(col *ui.VBox) {
			st.params.Biome = "abandoned_earth"

			genIdx := 0
			if st.params.Generator == "classic" {
				genIdx = 1
			}
			col.FormRow("Generator", 26, func(r ui.Rect) {
				if ni, ch := ctx.Segmented(r, []string{"Geomorph", "Classic"}, genIdx, accent); ch {
					if ni == 1 {
						st.params.Generator = "classic"
					} else {
						st.params.Generator = "geomorph"
					}
					needPreviewRefresh = true
				}
			})

			presets := []string{"small", "medium", "large", "huge"}
			pIdx := indexOfString(presets, st.params.Preset, 1)
			col.FormRow("Map Size", 26, func(r ui.Rect) {
				if ni, ch := ctx.Segmented(r, []string{"Small", "Medium", "Large", "Huge"}, pIdx, accent); ch {
					st.params.Preset = presets[ni]
					needPreviewRefresh = true
				}
			})

			col.FormRow("Seed", 26, func(r ui.Rect) {
				hb := ctx.HBox(r, 6)
				regenR := hb.CutRight(74)
				randR := hb.CutRight(74)
				seedR := hb.Remaining()
				if ctx.TextInput(seedR, &st.seedInput.Buf, "42", st.seedFocused, &st.seedInput.ScrollX, st.seedInput.BlinkTime) {
					st.setFocus(true, false)
				} else if ctx.MousePressed && !seedR.Contains(ctx.MouseX, ctx.MouseY) && st.seedFocused {
					st.setFocus(false, false)
				}
				if ctx.Button(randR, "Random", false, accent) {
					st.params.Seed = randomPositiveSeed()
					st.seedInput.SetText(fmt.Sprintf("%d", st.params.Seed))
					st.setFocus(false, false)
					needPreviewRefresh = true
				}
				if ctx.Button(regenR, "Refresh", false, accent) {
					st.setFocus(false, false)
					needPreviewRefresh = true
				}
			})

			wStyles := []string{"auto", "rivers", "lakes", "mixed", "estuary"}
			wIdx := indexOfString(wStyles, st.params.WaterStyle, 0)
			col.FormRowTip("Water Style", 26, ui.TooltipSpec{
				ID:    "setup_water_style",
				Title: "Water Style",
				Lines: []string{
					"Auto: random per seed (42% Rivers, 22% Lakes, 22% Mixed, 14% Estuary)",
					"Set Water Amount to 0.00 for a completely dry map",
				},
				Accent: accent,
			}, func(r ui.Rect) {
				if ni, ch := ctx.Segmented(r, []string{"Auto", "Rivers", "Lakes", "Mixed", "Estuary"}, wIdx, accent); ch {
					st.params.WaterStyle = wStyles[ni]
					needPreviewRefresh = true
				}
			})

			col.Divider()

			// All 12 continuous 0.00..1.00 GenerateParams sliders
			_, relF := col.Sliders(accent,
				ui.SliderSpec{ID: "mg_water", Label: "Water Amount", Value: &st.params.WaterAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_mtn_amt", Label: "Mountain Amount", Value: &st.params.MountainAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_mtn_h", Label: "Mountain Height", Value: &st.params.MountainHeight, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_erosion", Label: "Erosion", Value: &st.params.Erosion, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_rock", Label: "Rock Amount", Value: &st.params.RockAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_scale", Label: "Feature Scale", Value: &st.params.FeatureScale, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_veg", Label: "Vegetation", Value: &st.params.Vegetation, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_city", Label: "City Amount", Value: &st.params.CityAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_road", Label: "Road Amount", Value: &st.params.RoadAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_humid", Label: "Humidity", Value: &st.params.Humidity, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_wreck", Label: "Wreck Amount", Value: &st.params.WreckAmount, Min: 0, Max: 1, Step: 0.05, RowH: 34},
				ui.SliderSpec{ID: "mg_econ", Label: "Economy Richness", Value: &st.params.EconomyRichness, Min: 0, Max: 1, Step: 0.05, RowH: 34},
			)
			_, relI := col.IntSliders(accent,
				ui.IntSliderSpec{ID: "mg_zones", Label: "Zones", Value: &st.params.ZoneCount, Min: 3, Max: 25, AutoVal: 0, AutoLabel: "Auto", RowH: 34},
				ui.IntSliderSpec{ID: "mg_facs", Label: "Neutral Factories", Value: &st.params.FactoryCount, Min: 1, Max: 12, AutoVal: 0, AutoLabel: "Auto", RowH: 34},
				ui.IntSliderSpec{ID: "mg_pwrups", Label: "Powerups", Value: &st.params.PowerupCount, Min: 0, Max: 28, AutoVal: -1, AutoLabel: "Auto", RowH: 34},
			)
			if relF || relI {
				needPreviewRefresh = true
			}

			col.Space(4)
			btnHB := ctx.HBox(col.CutTop(28), 8)
			if ctx.Button(btnHB.CutLeft(134), "Reset Defaults", false, ctx.Style.Warning) {
				seed := st.params.Seed
				st.params = mapgen.DefaultGenerateParams(st.params.Preset, "abandoned_earth", seed)
				st.params.CandidateBudget = 1
				needPreviewRefresh = true
			}
		})

	case 1: // Built-in Maps list
		ctx.ScrollBox("setup.left.builtin", leftCol.Remaining(), 6, func(col *ui.VBox) {
			for i, name := range st.builtinMaps {
				r := col.CutTop(38)
				selected := i == st.builtinIdx
				clicked, _ := ctx.Card(r, accent, selected)
				if ctx.RectVisible(r) {
					lblCol := ctx.Style.TextPrimary
					if selected {
						lblCol = accent
					}
					ctx.BoldLabel(r.X+ctx.S(12), r.Y+ctx.S(10), name, 13, lblCol)
				}
				if clicked && i != st.builtinIdx {
					st.builtinIdx = i
					needPreviewRefresh = true
				}
			}
		})

	case 2: // Saved Map / Sketch Path
		ctx.ScrollBox("setup.left.path", leftCol.Remaining(), 10, func(col *ui.VBox) {
			lr := col.CutTop(18)
			ctx.BoldLabel(lr.X, lr.Y, "Map Package Directory or Sketch (.txt)", 13, ctx.Style.TextPrimary)
			pathR := col.CutTop(30)
			if ctx.TextInput(pathR, &st.pathInput.Buf, "e.g. ./my_map or maps/river.txt", st.pathFocused, &st.pathInput.ScrollX, st.pathInput.BlinkTime) {
				st.setFocus(false, true)
			} else if ctx.MousePressed && !pathR.Contains(ctx.MouseX, ctx.MouseY) && st.pathFocused {
				st.setFocus(false, false)
			}
			hb := ctx.HBox(col.CutTop(30), 8)
			if ctx.Button(hb.CutLeft(136), "Load Preview", true, accent) {
				st.setFocus(false, false)
				needPreviewRefresh = true
			}
			hr := col.CutTop(16)
			ctx.Label(hr.X, hr.Y, "Supports map packages (map.json + heightmap.png) and ASCII sketch files.", 11, ctx.Style.TextMuted)
		})
	}

	if needPreviewRefresh && cfg.LoadPreviewFn != nil {
		st.triggerPreview(cfg.LoadPreviewFn)
	}

	// ── RIGHT COLUMN: Live 2D Preview + Map Stats + Match Rules ──────────────────
	ctx.ScrollBox("setup.right", cols[1], 8, func(col *ui.VBox) {
		prevSize := float32(math.Min(float64(col.Width()), float64(ctx.S(256))))
		prevRow := col.CutTopPx(prevSize)
		prevBox := ui.R(prevRow.X+(prevRow.W-prevSize)*0.5, prevRow.Y, prevSize, prevSize)
		if ctx.RectVisible(prevBox) {
			rl.DrawRectangle(int32(prevBox.X), int32(prevBox.Y), int32(prevBox.W), int32(prevBox.H), rl.NewColor(10, 14, 20, 235))
			if st.hasPreviewTex {
				tw := float32(st.previewTex.Width)
				th := float32(st.previewTex.Height)
				scaleFit := float32(math.Min(float64((prevBox.W-4)/tw), float64((prevBox.H-4)/th)))
				dw, dh := tw*scaleFit, th*scaleFit
				dst := rl.NewRectangle(prevBox.X+(prevBox.W-dw)*0.5, prevBox.Y+(prevBox.H-dh)*0.5, dw, dh)
				rl.DrawTexturePro(st.previewTex, rl.NewRectangle(0, 0, tw, th), dst, rl.NewVector2(0, 0), 0, rl.White)
			}
			if st.previewLoading {
				rl.DrawRectangle(int32(prevBox.X), int32(prevBox.Y), int32(prevBox.W), int32(prevBox.H), rl.NewColor(8, 12, 18, 165))
				dots := int(st.previewAnimT*3.0) % 4
				ctx.CenteredBoldLabel(prevBox, "Generating preview"+"..."[:dots], 13, accent)
			} else if st.previewErr != "" {
				ctx.CenteredLabel(prevBox, st.previewErr, 12, ctx.Style.Danger)
			} else if !st.hasPreviewTex {
				ctx.CenteredLabel(prevBox, "No preview loaded", 12, ctx.Style.TextMuted)
			}
			rl.DrawRectangleLines(int32(prevBox.X), int32(prevBox.Y), int32(prevBox.W), int32(prevBox.H), ctx.Style.PanelBorder)
		}

		if st.previewPkg != nil {
			m := st.previewPkg.Meta
			sr := col.CutTop(16)
			if ctx.RectVisible(sr) {
				ctx.BoldLabel(sr.X, sr.Y, fmt.Sprintf("%dx%d  •  %d sectors  •  %d fac  •  %d bridges",
					m.Width, m.Height, len(m.Sectors), len(m.Factories), len(m.Bridges)), 12, ctx.Style.TextPrimary)
			}
			sub := fmt.Sprintf("Biome: %s", m.Biome)
			if st.previewFairness != "" {
				sub += "  •  Fairness: " + st.previewFairness
			}
			if len(st.previewIssues) > 0 {
				sub += fmt.Sprintf("  •  %d warnings", len(st.previewIssues))
			}
			mr := col.CutTop(14)
			if ctx.RectVisible(mr) {
				ctx.Label(mr.X, mr.Y, sub, 11, ctx.Style.TextMuted)
			}
		}

		col.Divider()
		hdrR := col.CutTop(16)
		if ctx.RectVisible(hdrR) {
			ctx.BoldLabel(hdrR.X, hdrR.Y, "MATCH RULES", 12, accent)
		}

		diffs := []string{"easy", "normal", "hard", "brutal", "custom"}
		dIdx := indexOfString(diffs, st.difficulty, 1)
		lblR := col.CutTop(14)
		if ctx.RectVisible(lblR) {
			ctx.Label(lblR.X, lblR.Y, "AI Difficulty", 12, ctx.Style.TextMuted)
		}
		if ni, ch := ctx.Segmented(col.CutTop(26), []string{"Easy", "Normal", "Hard", "Brutal", "Custom"}, dIdx, accent); ch {
			st.difficulty = diffs[ni]
		}

		if st.difficulty == "custom" {
			mOpts := []string{"novice", "standard", "veteran"}
			lr1 := col.CutTop(13)
			if ctx.RectVisible(lr1) {
				ctx.Label(lr1.X, lr1.Y, "AI Mastery", 11, ctx.Style.TextMuted)
			}
			if ni, ch := ctx.Segmented(col.CutTop(24), []string{"Novice", "Standard", "Veteran"}, indexOfString(mOpts, st.mastery, 1), accent); ch {
				st.mastery = mOpts[ni]
			}
			aOpts := []string{"coward", "calm", "aggressive"}
			lr2 := col.CutTop(13)
			if ctx.RectVisible(lr2) {
				ctx.Label(lr2.X, lr2.Y, "AI Aggression", 11, ctx.Style.TextMuted)
			}
			if ni, ch := ctx.Segmented(col.CutTop(24), []string{"Coward", "Calm", "Aggressive"}, indexOfString(aOpts, st.aggression, 1), accent); ch {
				st.aggression = aOpts[ni]
			}
		}

		sideIdx := 0
		if st.playerSide == 1 {
			sideIdx = 1
		} else if st.playerSide < 0 {
			sideIdx = 2
		}
		slR := col.CutTop(14)
		if ctx.RectVisible(slR) {
			ctx.Label(slR.X, slR.Y, "Starting Side", 12, ctx.Style.TextMuted)
		}
		if ni, ch := ctx.Segmented(col.CutTop(26), []string{"Blue", "Red", "AI vs AI"}, sideIdx, accent); ch {
			switch ni {
			case 0:
				st.playerSide = 0
			case 1:
				st.playerSide = 1
			default:
				st.playerSide = -1
			}
		}

		col.Space(6)
		col.ActionStack(38, ui.ActionSpec{
			Label:    "Start Match",
			Primary:  true,
			Accent:   accent,
			Disabled: !startReady,
			OnClick: func() {
				st.setFocus(false, false)
				action = setupActionStartMatch
			},
		})
	})

	if action == setupActionStartMatch {
		return setupActionStartMatch, st.buildLaunchRequest()
	}
	return setupActionNone, MatchLaunchRequest{}
}
